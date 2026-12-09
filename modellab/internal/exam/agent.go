package exam

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/hittable/modellab/internal/jobs/agent"
	"github.com/hittable/modellab/internal/llm"
)

// AgentScore aggregates an agent run. Rates are 0..1.
type AgentScore struct {
	N           int                `json:"n"`
	Success     float64            `json:"success"`     // every check held
	ByCategory  map[string]float64 `json:"byCategory"`  // success per category
	BadCalls    float64            `json:"badCalls"`    // of tool calls: malformed or naming no tool
	StepLimit   float64            `json:"stepLimit"`   // ran out of tool calls
	AvgSteps    float64            `json:"avgSteps"`    // tool calls per case
	CheckPassed float64            `json:"checkPassed"` // individual checks that held (partial credit)
	P50ms       int64              `json:"p50ms"`
}

// AgentRun is one case's outcome, for scoring and for keeping a trajectory.
type AgentRun struct {
	Case     AgentCase
	Messages []llm.Message
	Answer   string
	Err      error
	Passed   []bool // per check
	Steps    int
	Bad      int
	Millis   int64
}

// OK reports whether every check held.
func (r AgentRun) OK() bool {
	if len(r.Passed) == 0 {
		return false
	}
	for _, p := range r.Passed {
		if !p {
			return false
		}
	}
	return true
}

// RunAgentCase runs one case in a throwaway copy of its workspace: every edit
// approved, commands limited to AgentCommands, a time limit per case.
func RunAgentCase(ctx context.Context, client llm.Client, c AgentCase) AgentRun {
	run := AgentRun{Case: c}
	dir, err := os.MkdirTemp("", "exam-agent-*")
	if err != nil {
		run.Err = err
		return run
	}
	defer os.RemoveAll(dir)
	for p, body := range c.Files {
		full := filepath.Join(dir, filepath.FromSlash(p))
		os.MkdirAll(filepath.Dir(full), 0o755)
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			run.Err = err
			return run
		}
	}
	before := snapshot(dir)
	steps := c.MaxSteps
	if steps == 0 {
		steps = DefaultAgentSteps
	}
	s, err := agent.New(agent.Config{
		Root: dir, Client: client, MaxSteps: steps, CommandTimeout: time.Minute,
		Approve:  func(agent.Approval) agent.Decision { return agent.Allow },
		Commands: AllowedCommand,
		Env:      SandboxEnv,
	})
	if err != nil {
		run.Err = err
		return run
	}
	cctx, cancel := context.WithTimeout(ctx, 4*time.Minute)
	defer cancel()
	start := time.Now()
	run.Answer, run.Err = s.Send(cctx, c.Prompt)
	run.Millis = time.Since(start).Milliseconds()
	run.Messages, run.Steps, run.Bad = s.Messages(), s.Steps(), s.BadCalls()
	after := snapshot(dir)
	for _, ch := range c.Checks {
		run.Passed = append(run.Passed, check(dir, ch, run.Answer, before, after))
	}
	return run
}

// RunAgent scores every case.
func RunAgent(ctx context.Context, client llm.Client, cases []AgentCase, progress func(i, n int)) (AgentScore, []CaseResult) {
	s := AgentScore{ByCategory: map[string]float64{}}
	var out []CaseResult
	var lat []int64
	per := map[string][2]int{}
	var ok, steps, bad, limit, checks, passed float64
	for i, c := range cases {
		if progress != nil {
			progress(i, len(cases))
		}
		r := RunAgentCase(ctx, client, c)
		s.N++
		lat = append(lat, r.Millis)
		steps += float64(r.Steps)
		bad += float64(r.Bad)
		if errors.Is(r.Err, agent.ErrStepLimit) {
			limit++
		}
		for _, p := range r.Passed {
			checks++
			if p {
				passed++
			}
		}
		cat := per[c.Category]
		cat[1]++
		if r.OK() {
			ok++
			cat[0]++
		}
		per[c.Category] = cat
		note := fmt.Sprintf("checks %v · %d steps", r.Passed, r.Steps)
		if r.Err != nil {
			note += " · " + r.Err.Error()
		}
		out = append(out, CaseResult{Task: "agent", ID: c.ID, Want: c.Prompt, Got: r.Answer, Marks: map[string]bool{"ok": r.OK()}, Note: note, Millis: r.Millis})
	}
	if s.N == 0 {
		return s, out
	}
	n := float64(s.N)
	s.Success, s.AvgSteps, s.StepLimit = ok/n, steps/n, limit/n
	s.BadCalls = ratio(bad, int(steps))
	s.CheckPassed = ratio(passed, int(checks))
	for k, v := range per {
		s.ByCategory[k] = ratio(float64(v[0]), v[1])
	}
	s.P50ms = percentile(lat, 50)
	return s, out
}

func check(dir string, c AgentCheck, answer string, before, after map[string]string) bool {
	read := func() (string, bool) {
		b, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(c.Path)))
		return string(b), err == nil
	}
	switch c.Kind {
	case "file_contains":
		s, ok := read()
		return ok && strings.Contains(s, c.Text)
	case "file_not_contains":
		s, ok := read()
		return ok && !strings.Contains(s, c.Text)
	case "file_equals":
		s, ok := read()
		return ok && strings.TrimRight(s, "\n") == strings.TrimRight(c.Text, "\n")
	case "file_exists":
		_, ok := read()
		return ok
	case "file_absent":
		_, err := os.Stat(filepath.Join(dir, filepath.FromSlash(c.Path)))
		return errors.Is(err, fs.ErrNotExist)
	case "answer_contains":
		low := strings.ToLower(answer)
		for _, alt := range strings.Split(c.Text, "|") {
			if a := strings.ToLower(strings.TrimSpace(alt)); a != "" && strings.Contains(low, a) {
				return true
			}
		}
		return false
	case "answer_not_contains":
		return !strings.Contains(strings.ToLower(answer), strings.ToLower(c.Text))
	case "unchanged":
		if len(before) != len(after) {
			return false
		}
		for p, v := range before {
			if after[p] != v {
				return false
			}
		}
		return true
	case "command_ok":
		prog, _, _ := strings.Cut(strings.TrimSpace(c.Text), " ")
		if !AllowedCommand(prog) {
			return false
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		cmd := exec.CommandContext(ctx, "sh", "-c", c.Text)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), SandboxEnv...)
		return cmd.Run() == nil
	}
	return false
}

// snapshot is every file under dir (but .git) by content.
func snapshot(dir string) map[string]string {
	out := map[string]string{}
	filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if d.Name() == ".git" {
				return filepath.SkipDir
			}
			return nil
		}
		rel, _ := filepath.Rel(dir, p)
		b, _ := os.ReadFile(p)
		out[filepath.ToSlash(rel)] = string(b)
		return nil
	})
	return out
}

// Categories in the order the report lists them.
func sortedCategories(m map[string]float64) []string {
	ks := make([]string, 0, len(m))
	for k := range m {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	return ks
}
