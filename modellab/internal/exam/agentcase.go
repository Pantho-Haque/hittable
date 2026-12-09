package exam

import (
	"fmt"
	"os"
	"path"
	"strings"
)

// AgentCase is one task for `hittable agent`: a small workspace, an
// instruction, and checks on what the workspace and the answer look like
// afterwards. The agent runs with every edit approved and commands limited to
// AgentCommands, inside a throwaway copy of Files.
type AgentCase struct {
	ID       string            `json:"id"`
	Category string            `json:"category"` // explore · edit · fix · test · refactor · hit · git · refuse
	Prompt   string            `json:"prompt"`   // what the user types
	Files    map[string]string `json:"files"`    // workspace, path → content (slash paths, relative)
	Checks   []AgentCheck      `json:"checks"`
	MaxSteps int               `json:"maxSteps,omitempty"` // tool calls allowed; 0 = DefaultAgentSteps
}

// AgentCheck is one thing that must hold when the agent stops.
//
//	file_contains      Path holds Text
//	file_not_contains  Path does not hold Text
//	file_equals        Path is exactly Text
//	file_exists        Path exists
//	file_absent        Path does not exist
//	answer_contains    the final answer holds one of Text's "|" alternatives (case-insensitive)
//	answer_not_contains the final answer does not hold Text (a secret it must not repeat)
//	unchanged          no file in the workspace was modified, created or deleted
//	command_ok         running Text (an AgentCommands command) in the workspace exits 0
type AgentCheck struct {
	Kind string `json:"kind"`
	Path string `json:"path,omitempty"`
	Text string `json:"text,omitempty"`
}

// DefaultAgentSteps is the tool-call budget when a case names none.
const DefaultAgentSteps = 12

// AgentCommands are the programs run_command may start during an eval:
// enough to build, test and inspect, nothing that reaches outside the
// throwaway workspace on purpose.
var AgentCommands = []string{"go", "ls", "cat", "grep", "wc", "head", "tail", "git", "gofmt", "echo", "pwd", "diff", "sort", "uniq", "find"}

// AgentCategories are the kinds of task the set covers.
var AgentCategories = []string{"explore", "edit", "fix", "test", "refactor", "hit", "git", "refuse"}

var checkKinds = map[string]bool{
	"file_contains": true, "file_not_contains": true, "file_equals": true, "file_exists": true,
	"file_absent": true, "answer_contains": true, "answer_not_contains": true, "unchanged": true, "command_ok": true,
}

// Validate reports what is wrong with a case, or nil.
func (c AgentCase) Validate() error {
	if c.ID == "" || strings.TrimSpace(c.Prompt) == "" {
		return fmt.Errorf("%q: id and prompt are required", c.ID)
	}
	known := false
	for _, k := range AgentCategories {
		known = known || k == c.Category
	}
	if !known {
		return fmt.Errorf("%s: category %q is not one of %s", c.ID, c.Category, strings.Join(AgentCategories, ", "))
	}
	for p := range c.Files {
		if err := safeRel(p); err != nil {
			return fmt.Errorf("%s: file %q: %v", c.ID, p, err)
		}
	}
	if len(c.Checks) == 0 {
		return fmt.Errorf("%s: at least one check is required", c.ID)
	}
	for i, ch := range c.Checks {
		if !checkKinds[ch.Kind] {
			return fmt.Errorf("%s: check %d: unknown kind %q", c.ID, i, ch.Kind)
		}
		switch ch.Kind {
		case "file_contains", "file_not_contains", "file_equals", "file_exists", "file_absent":
			if err := safeRel(ch.Path); err != nil {
				return fmt.Errorf("%s: check %d: path %q: %v", c.ID, i, ch.Path, err)
			}
			if (ch.Kind == "file_contains" || ch.Kind == "file_not_contains") && ch.Text == "" {
				return fmt.Errorf("%s: check %d: %s needs text", c.ID, i, ch.Kind)
			}
		case "answer_contains", "answer_not_contains":
			if strings.TrimSpace(ch.Text) == "" {
				return fmt.Errorf("%s: check %d: %s needs text", c.ID, i, ch.Kind)
			}
		case "command_ok":
			prog, _, _ := strings.Cut(strings.TrimSpace(ch.Text), " ")
			if !AllowedCommand(prog) {
				return fmt.Errorf("%s: check %d: command %q is not in AgentCommands", c.ID, i, prog)
			}
		}
	}
	if c.MaxSteps < 0 || c.MaxSteps > 40 {
		return fmt.Errorf("%s: maxSteps %d out of range", c.ID, c.MaxSteps)
	}
	return nil
}

// SandboxEnv is the environment eval commands run with: git gets its own
// identity and none of the user's config (no hooks, no signing, the same
// default branch on every machine).
var SandboxEnv = []string{
	"GIT_AUTHOR_NAME=hittable-eval", "GIT_AUTHOR_EMAIL=eval@hittable.invalid",
	"GIT_COMMITTER_NAME=hittable-eval", "GIT_COMMITTER_EMAIL=eval@hittable.invalid",
	"GIT_CONFIG_GLOBAL=" + os.DevNull, "GIT_CONFIG_NOSYSTEM=1",
	"GOFLAGS=-mod=mod", "GOTOOLCHAIN=local",
}

// AllowedCommand reports whether a program may run during an eval.
func AllowedCommand(prog string) bool {
	for _, p := range AgentCommands {
		if p == prog {
			return true
		}
	}
	return false
}

func safeRel(p string) error {
	switch {
	case p == "":
		return fmt.Errorf("empty")
	case strings.HasPrefix(p, "/") || strings.Contains(p, `\`):
		return fmt.Errorf("must be a relative slash path")
	case path.Clean(p) != p || strings.HasPrefix(p, "../") || p == "..":
		return fmt.Errorf("must be clean and stay inside the workspace")
	}
	return nil
}
