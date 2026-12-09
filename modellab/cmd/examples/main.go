// Command examples writes the fine-tuning dataset in exactly the format the app
// prompts with: commit examples through commitmsg.BuildRequest, .hit
// examples through reqassist, fill-in-the-middle examples in llama-server's
// own /infill layout. Labels — a person's message or the teacher model's —
// are kept only when the app's own checks would accept them.
//
// Run from the modellab folder; ./lab runs it for you (see README.md).
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/hittable/modellab/internal/exam"
	"github.com/hittable/modellab/internal/gitx"
	"github.com/hittable/modellab/internal/jobs/agent"
	"github.com/hittable/modellab/internal/jobs/codecomplete"
	"github.com/hittable/modellab/internal/jobs/commitmsg"
	"github.com/hittable/modellab/internal/jobs/reqassist"
	"github.com/hittable/modellab/internal/labhome"
	"github.com/hittable/modellab/internal/llm"
)

const usage = `examples — build the fine-tuning dataset

  examples commits --rows 20000 --n 30000 [--out F]         CommitChronicle *train* split, permissive repos,
                                                            minus every repo in the eval set
  examples commit-prompts --cases F --out F                  the app's exact prompt for each case (for the teacher)
  examples commit-labels --cases F --endpoint URL --out F    self-distilled labels without a teacher: the model's
                                                            own grounded bullets under the person's subject
  examples commit-accept --cases F [--labels F] --out F      keep labels the app would use as written;
                                                            a person's message counts as a label too
  examples hit-prompts --tasks F --out F                     reqassist prompts for body / explain tasks
  examples hit-accept --prompts F --labels F --out F         keep valid bodies and well-shaped explanations
  examples fim --src DIR --n N --seed S --out F              cursors in a source tree, in llama-server's /infill layout
  examples agent --tasks F --endpoint URL --model M --out F   the teacher runs each task in the real agent harness;
                                                            only runs whose checks all pass are kept
`

func main() {
	if len(os.Args) < 2 {
		fmt.Print(usage)
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	fs := flag.NewFlagSet(os.Args[1], flag.ExitOnError)
	rows := fs.Int("rows", 20000, "dataset rows to read")
	n := fs.Int("n", 30000, "cases to keep")
	perRepo := fs.Int("per-repo", 40, "at most this many cases per repository")
	cases := fs.String("cases", "", "commit cases (.jsonl)")
	labels := fs.String("labels", "", "teacher labels: {id, text} per line")
	tasks := fs.String("tasks", "", ".hit tasks (.jsonl)")
	prompts := fs.String("prompts", "", "prompts written by hit-prompts")
	src := fs.String("src", "", "source tree")
	seed := fs.Int64("seed", 1, "random seed")
	out := fs.String("out", "", "output .jsonl")
	endpoint := fs.String("endpoint", os.Getenv("TEACHER_ENDPOINT"), "teacher's OpenAI-compatible base URL")
	model := fs.String("model", os.Getenv("TEACHER_MODEL"), "teacher model name")
	workers := fs.Int("workers", 8, "tasks run at once")
	fs.Parse(os.Args[2:])

	var err error
	switch os.Args[1] {
	case "commits":
		err = commits(ctx, *rows, *n, *perRepo, *out)
	case "commit-prompts":
		err = commitPrompts(*cases, *out)
	case "commit-labels":
		err = commitLabels(ctx, *cases, *endpoint, *model, *workers, *out)
	case "commit-accept":
		err = commitAccept(ctx, *cases, *labels, *out)
	case "hit-prompts":
		err = hitPrompts(*tasks, *out)
	case "hit-accept":
		err = hitAccept(*prompts, *labels, *out)
	case "fim":
		err = fim(*src, *n, *seed, *out)
	case "agent":
		err = agentRuns(ctx, *tasks, *endpoint, *model, *workers, *out)
	default:
		fmt.Print(usage)
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "examples:", err)
		os.Exit(1)
	}
}

// ChatExample is one supervised example: the prompt turns and the answer.
type ChatExample struct {
	Task     string        `json:"task"`
	ID       string        `json:"id"`
	Messages []llm.Message `json:"messages"` // ends with the assistant answer
}

// FIMExample is a raw completion example: prompt is the exact token text
// llama-server builds for /infill, completion the text to generate.
type FIMExample struct {
	Task       string `json:"task"`
	ID         string `json:"id"`
	Prompt     string `json:"prompt"`
	Completion string `json:"completion"`
}

// Prompt is a prompt waiting for a teacher's answer.
type Prompt struct {
	ID        string        `json:"id"`
	Task      string        `json:"task"`
	Messages  []llm.Message `json:"messages"`
	Reference string        `json:"reference,omitempty"` // the person's message, as a hint for the teacher
	EnvKeys   []string      `json:"envKeys,omitempty"`
}

// Label is a teacher's answer to a Prompt.
type Label struct {
	ID   string `json:"id"`
	Text string `json:"text"`
}

func need(v, name string) error {
	if v == "" {
		return fmt.Errorf("--%s is required", name)
	}
	return nil
}

func commits(ctx context.Context, rows, n, perRepo int, out string) error {
	if err := need(out, "out"); err != nil {
		return err
	}
	evalRepos := map[string]bool{}
	if ev, err := exam.ReadJSONL[exam.CommitCase](filepath.Join(labhome.Dir(), "exams", "commit", "chronicle.jsonl")); err == nil {
		for _, c := range ev {
			evalRepos[c.Repo] = true
		}
	}
	cs, err := exam.BuildChronicle(ctx, "train", 0, rows, n*2, perRepo)
	if err != nil {
		return err
	}
	var keep []exam.CommitCase
	for _, c := range cs {
		if !evalRepos[c.Repo] && len(keep) < n {
			keep = append(keep, c)
		}
	}
	fmt.Printf("%d cases (%d dropped: repository is in the eval set)\n", len(keep), len(cs)-len(keep))
	return exam.WriteJSONL(out, keep)
}

// commitDigest replays a case and returns its digest and the options the
// Git panel would use, with the type a person picked (the picker starts on
// a guess; the person corrects it).
func commitDigest(c exam.CommitCase) (*commitmsg.Digest, commitmsg.Options, func(), error) {
	dir, err := exam.Replay(c)
	if err != nil {
		return nil, commitmsg.Options{}, nil, err
	}
	cleanup := func() { os.RemoveAll(dir) }
	d, err := commitmsg.Collect(gitx.Open(dir))
	if err != nil || len(d.Files) == 0 {
		cleanup()
		return nil, commitmsg.Options{}, nil, fmt.Errorf("nothing staged")
	}
	opts := commitmsg.Options{Rules: commitmsg.PlainRules()}
	if d.Convention {
		opts.Rules = commitmsg.DefaultRules()
		opts.Type = commitmsg.InferType(d)
		if t, _, _ := exam.SplitHeader(c.Message); t != "" {
			opts.Type = t
		}
	}
	return d, opts, cleanup, nil
}

func commitPrompts(casesPath, out string) error {
	if err := need(casesPath, "cases"); err != nil {
		return err
	}
	if err := need(out, "out"); err != nil {
		return err
	}
	cs, err := exam.ReadJSONL[exam.CommitCase](casesPath)
	if err != nil {
		return err
	}
	var ps []Prompt
	for i, c := range cs {
		progress(i, len(cs))
		d, opts, done, err := commitDigest(c)
		if err != nil {
			continue
		}
		req := commitmsg.BuildRequest(d, opts)
		ps = append(ps, Prompt{ID: c.ID, Task: "commit", Messages: withSystem(req), Reference: c.Message})
		done()
	}
	fmt.Fprintln(os.Stderr)
	fmt.Printf("%d prompts\n", len(ps))
	return exam.WriteJSONL(out, ps)
}

// commitAccept keeps a label only when commitmsg.Draft, fed that exact text,
// uses it as written: the same parsing, grounding and bullet checks users
// get. With no teacher label, the person's own message is tried.
func commitAccept(ctx context.Context, casesPath, labelsPath, out string) error {
	if err := need(casesPath, "cases"); err != nil {
		return err
	}
	if err := need(out, "out"); err != nil {
		return err
	}
	cs, err := exam.ReadJSONL[exam.CommitCase](casesPath)
	if err != nil {
		return err
	}
	teacher := map[string]string{}
	if labelsPath != "" {
		ls, err := exam.ReadJSONL[Label](labelsPath)
		if err != nil {
			return err
		}
		for _, l := range ls {
			teacher[l.ID] = l.Text
		}
	}
	var keep []ChatExample
	fromTeacher, fromPerson := 0, 0
	for i, c := range cs {
		progress(i, len(cs))
		d, opts, done, err := commitDigest(c)
		if err != nil {
			continue
		}
		req := commitmsg.BuildRequest(d, opts)
		for _, cand := range []struct {
			text    string
			teacher bool
		}{{teacher[c.ID], true}, {c.Message, false}} {
			if first, _, _ := strings.Cut(strings.TrimSpace(cand.text), "\n"); first == "" || !wholeHeader(first) {
				continue
			}
			msg, _ := commitmsg.Draft(ctx, llm.NewFake(cand.text), d, opts)
			if msg.Source != commitmsg.SourceModel {
				continue
			}
			keep = append(keep, ChatExample{Task: "commit", ID: c.ID,
				Messages: append(withSystem(req), llm.Message{Role: llm.RoleAssistant, Content: strings.TrimSpace(cand.text)})})
			if cand.teacher {
				fromTeacher++
			} else {
				fromPerson++
			}
			break
		}
		done()
	}
	fmt.Fprintln(os.Stderr)
	fmt.Printf("%d examples kept of %d cases (%d teacher, %d a person's message)\n", len(keep), len(cs), fromTeacher, fromPerson)
	return exam.WriteJSONL(out, keep)
}

// HitTask is one synthetic .hit task: a body to write or a response to explain.
type HitTask struct {
	ID   string `json:"id"`
	Kind string `json:"kind"` // "body" or "explain"
	exam.BodyCase
	Status     int    `json:"status,omitempty"`
	StatusText string `json:"statusText,omitempty"`
	Body       string `json:"body,omitempty"`
}

func hitPrompts(tasksPath, out string) error {
	if err := need(tasksPath, "tasks"); err != nil {
		return err
	}
	if err := need(out, "out"); err != nil {
		return err
	}
	ts, err := exam.ReadJSONL[HitTask](tasksPath)
	if err != nil {
		return err
	}
	var ps []Prompt
	for _, t := range ts {
		var req llm.Request
		switch t.Kind {
		case "body":
			req = reqassist.BodyRequest(reqassist.BodyInput{Instruction: t.Instruction, Method: t.Method, URL: t.URL,
				ContentType: t.ContentType, Headers: t.Headers, EnvKeys: t.EnvKeys})
		case "explain":
			req = reqassist.ExplainRequest(reqassist.ExplainInput{Method: t.Method, URL: t.URL, Status: t.Status,
				StatusText: t.StatusText, Headers: t.Headers, Body: t.Body})
		default:
			continue
		}
		ps = append(ps, Prompt{ID: t.ID, Task: t.Kind, Messages: withSystem(req), EnvKeys: t.EnvKeys})
	}
	fmt.Printf("%d prompts\n", len(ps))
	return exam.WriteJSONL(out, ps)
}

var placeholder = regexp.MustCompile(`<<([A-Za-z0-9_.-]+)>>`)

func hitAccept(promptsPath, labelsPath, out string) error {
	if err := need(promptsPath, "prompts"); err != nil {
		return err
	}
	if err := need(labelsPath, "labels"); err != nil {
		return err
	}
	if err := need(out, "out"); err != nil {
		return err
	}
	ps, err := exam.ReadJSONL[Prompt](promptsPath)
	if err != nil {
		return err
	}
	ls, err := exam.ReadJSONL[Label](labelsPath)
	if err != nil {
		return err
	}
	byID := map[string]string{}
	for _, l := range ls {
		byID[l.ID] = l.Text
	}
	var keep []ChatExample
	for _, p := range ps {
		text, ok := byID[p.ID]
		if !ok {
			continue
		}
		switch p.Task {
		case "body":
			body, err := reqassist.ParseBody(text)
			if err != nil || !reqassist.BodyComplete(text) { // never train on a rescued, cut-off body
				continue
			}
			listed := map[string]bool{}
			for _, k := range p.EnvKeys {
				listed[k] = true
			}
			honest := true
			for _, m := range placeholder.FindAllStringSubmatch(body, -1) {
				honest = honest && listed[m[1]]
			}
			if !honest {
				continue
			}
			text = body
		case "explain":
			text = strings.TrimSpace(text)
			if len(text) < 20 || len(text) > 700 || strings.Contains(text, "```") || strings.Contains(text, "\n- ") {
				continue
			}
		}
		keep = append(keep, ChatExample{Task: p.Task, ID: p.ID, Messages: append(p.Messages, llm.Message{Role: llm.RoleAssistant, Content: text})})
	}
	fmt.Printf("%d of %d labels kept\n", len(keep), len(ps))
	return exam.WriteJSONL(out, keep)
}

func fim(src string, n int, seed int64, out string) error {
	if err := need(src, "src"); err != nil {
		return err
	}
	if err := need(out, "out"); err != nil {
		return err
	}
	cs, err := exam.BuildFIM(src, n, seed)
	if err != nil {
		return err
	}
	exs := make([]FIMExample, 0, len(cs))
	for _, c := range cs {
		req := codecomplete.Request(codecomplete.Context{Path: c.Path, Prefix: c.Prefix, Suffix: c.Suffix})
		exs = append(exs, FIMExample{Task: "fim", ID: c.ID, Prompt: InfillPrompt(req), Completion: c.Target})
	}
	fmt.Printf("%d examples from %s\n", len(exs), src)
	return exam.WriteJSONL(out, exs)
}

// InfillPrompt is the text llama-server builds for /infill on a model with
// repo-level FIM tokens (Qwen): format_prompt_infill in
// tools/server/server-common.cpp at the pinned tag.
func InfillPrompt(r llm.Request) string {
	var b strings.Builder
	b.WriteString("<|repo_name|>myproject\n")
	for _, f := range r.InputExtra {
		name := f.Filename
		if name == "" {
			name = "tmp"
		}
		b.WriteString("<|file_sep|>" + name + "\n" + f.Text)
	}
	b.WriteString("<|file_sep|>filename\n")
	b.WriteString("<|fim_prefix|>" + r.InputPrefix + "<|fim_suffix|>" + r.InputSuffix + "<|fim_middle|>")
	return b.String()
}

// withSystem puts Request.System in front as a message, as the chat route does.
func withSystem(r llm.Request) []llm.Message {
	if r.System == "" {
		return append([]llm.Message(nil), r.Messages...)
	}
	return append([]llm.Message{{Role: llm.RoleSystem, Content: r.System}}, r.Messages...)
}

func progress(i, n int) {
	if i%25 == 0 || i == n-1 {
		fmt.Fprintf(os.Stderr, "\r%d/%d   ", i+1, n)
	}
}

// AgentExample is one accepted trajectory: every turn, tool calls and their
// results included, with the tools the model was offered.
type AgentExample struct {
	Task     string        `json:"task"`
	ID       string        `json:"id"`
	Tools    []llm.Tool    `json:"tools"`
	Messages []llm.Message `json:"messages"`
}

// agentRuns has the teacher do each task in the harness and keeps the runs
// that pass. The eval sets are refused outright: they are written by Claude
// for evaluation only, and must never become training data.
func agentRuns(ctx context.Context, tasksPath, endpoint, model string, workers int, out string) error {
	for _, v := range [][2]string{{tasksPath, "tasks"}, {endpoint, "endpoint"}, {out, "out"}} {
		if err := need(v[0], v[1]); err != nil {
			return err
		}
	}
	if abs, _ := filepath.Abs(tasksPath); strings.Contains(filepath.ToSlash(abs), "/exams/") {
		return fmt.Errorf("%s is an eval set: eval cases are never training data", tasksPath)
	}
	tasks, err := exam.ReadJSONL[exam.AgentCase](tasksPath)
	if err != nil {
		return err
	}
	evalIDs := map[string]bool{}
	if ev, _, err := exam.ReadSets[exam.AgentCase](filepath.Join(labhome.Dir(), "exams", "agent")); err == nil {
		for _, c := range ev {
			evalIDs[c.ID] = true
			evalIDs[c.Prompt] = true
		}
	}
	ep := strings.TrimSuffix(strings.TrimRight(endpoint, "/"), "/v1")
	client := llm.New(llm.Config{Endpoint: func(context.Context) (string, error) { return ep, nil }, Timeout: 5 * time.Minute, Model: model, MaxInFlight: workers})

	var todo []exam.AgentCase
	for _, c := range tasks {
		if c.Validate() == nil && !evalIDs[c.ID] && !evalIDs[c.Prompt] {
			todo = append(todo, c) // skips malformed tasks and any copy of an eval case
		}
	}
	type result struct {
		ex AgentExample
		ok bool
	}
	jobs := make(chan exam.AgentCase)
	results := make(chan result)
	for w := 0; w < max(1, workers); w++ {
		go func() {
			for c := range jobs {
				r := exam.RunAgentCase(ctx, client, c)
				results <- result{AgentExample{Task: "agent", ID: c.ID, Tools: agent.Tools, Messages: r.Messages}, r.OK() && r.Err == nil}
			}
		}()
	}
	go func() {
		for _, c := range todo {
			jobs <- c
		}
		close(jobs)
	}()
	var keep []AgentExample
	for i := range todo {
		if r := <-results; r.ok {
			keep = append(keep, r.ex)
		}
		progress(i, len(todo))
	}
	valid := len(todo)
	fmt.Fprintln(os.Stderr)
	fmt.Printf("%d trajectories kept of %d valid tasks\n", len(keep), valid)
	return exam.WriteJSONL(out, keep)
}

// commitLabels writes a label per case from the model being trained: its
// draft's bullets, which the app has already checked against the change,
// under the person's own subject (repaired to the rules). commit-accept then
// keeps only the labels the app uses as written. Rejection sampling on the
// model's own output: no teacher, no text from anyone but the model and the
// commit's author.
func commitLabels(ctx context.Context, casesPath, endpoint, model string, workers int, out string) error {
	for _, v := range [][2]string{{casesPath, "cases"}, {endpoint, "endpoint"}, {out, "out"}} {
		if err := need(v[0], v[1]); err != nil {
			return err
		}
	}
	cs, err := exam.ReadJSONL[exam.CommitCase](casesPath)
	if err != nil {
		return err
	}
	ep := strings.TrimSuffix(strings.TrimRight(endpoint, "/"), "/v1")
	client := llm.New(llm.Config{Endpoint: func(context.Context) (string, error) { return ep, nil }, Timeout: 2 * time.Minute, Model: model, MaxInFlight: workers})
	jobs := make(chan exam.CommitCase)
	results := make(chan *Label)
	for w := 0; w < max(1, workers); w++ {
		go func() {
			for c := range jobs {
				results <- commitLabel(ctx, client, c)
			}
		}()
	}
	go func() {
		for _, c := range cs {
			jobs <- c
		}
		close(jobs)
	}()
	var ls []Label
	for i := range cs {
		if l := <-results; l != nil {
			ls = append(ls, *l)
		}
		progress(i, len(cs))
	}
	fmt.Fprintln(os.Stderr)
	fmt.Printf("%d labels from %d cases\n", len(ls), len(cs))
	return exam.WriteJSONL(out, ls)
}

func commitLabel(ctx context.Context, client llm.Client, c exam.CommitCase) *Label {
	d, opts, done, err := commitDigest(c)
	if err != nil {
		return nil
	}
	defer done()
	msg, err := commitmsg.Draft(ctx, client, d, opts)
	if err != nil || msg.Source == commitmsg.SourceHeuristic || strings.TrimSpace(msg.Body) == "" {
		return nil
	}
	header := msg.Header()
	if first, _, _ := strings.Cut(strings.TrimSpace(c.Message), "\n"); first != "" && wholeHeader(first) {
		if fixed, ok := commitmsg.Repair(first, opts.Rules, opts.Type); ok {
			header = fixed // the author's intent, in the house style
		}
	}
	return &Label{ID: c.ID, Text: header + "\n\n" + strings.TrimSpace(msg.Body)}
}

// cutWords end a first line that was wrapped mid-sentence ("… to avoid").
var cutWords = map[string]bool{"to": true, "from": true, "the": true, "a": true, "an": true, "and": true, "or": true,
	"of": true, "for": true, "with": true, "in": true, "on": true, "by": true, "at": true, "as": true, "into": true,
	"that": true, "which": true, "when": true, "if": true, "but": true, "issue": true, "via": true}

// wholeHeader rejects a first line that is not a whole subject: wrapped
// mid-sentence, an open parenthesis, or a bot tag like "[skip ci]".
func wholeHeader(h string) bool {
	h = strings.TrimSpace(h)
	words := strings.Fields(strings.ToLower(h))
	switch {
	case len(words) < 2, strings.ContainsAny(h, "[]"), strings.Count(h, "(") != strings.Count(h, ")"),
		strings.ContainsAny(h[len(h)-1:], ",;:-!(/&"), cutWords[words[len(words)-1]]:
		return false
	}
	return true
}
