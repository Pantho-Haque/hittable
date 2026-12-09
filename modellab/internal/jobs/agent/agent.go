// Package agent is hittable's coding agent: a loop that gives a local model
// tools over one project folder — list, read and search files, edit and
// write them, run commands — and asks before every edit and every command.
//
// It speaks OpenAI tool calling, so it runs on hittable's own model through
// llama-server (--jinja), and on any OpenAI-compatible endpoint. The same
// loop, prompt and tool names are what shellapp/modellab trains and scores
// the model on.
package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/hittable/modellab/internal/llm"
)

// Decision is the answer to an Approval.
type Decision int

const (
	Deny Decision = iota
	Allow
)

// Approval is one action that needs the user's yes: an edit or write (with
// its diff), a command, or reading a file that looks like a secret.
type Approval struct {
	Kind    string // "edit", "write", "command", "read-secret"
	Summary string
	Detail  string // the diff, for edits and writes
}

// Event is something the UI shows while the agent works.
type Event struct {
	Kind    string // "tool" (a call starting), "result", "error", "answer"
	Tool    string
	Summary string // one line
	Detail  string // the tool's output, for a "result"
}

// Config sets up a Session.
type Config struct {
	Root   string
	Client llm.Client
	// Approve is asked before every edit, write and command. nil denies all.
	Approve func(Approval) Decision
	// Commands, when set, limits run_command to programs it accepts (the
	// eval sandbox); nil allows any, subject to Approve.
	Commands func(prog string) bool
	// OnEvent receives progress; nil ignores it.
	OnEvent func(Event)

	// Env is added to the environment of every command (the eval sandbox
	// gives git its own identity and no user config).
	Env []string

	MaxSteps       int           // tool calls per message; default 24
	CommandTimeout time.Duration // default 2 minutes
	// HistoryBytes is roughly how much conversation is sent with each turn;
	// older tool output is elided first. Default 40 KB (about 12k tokens).
	HistoryBytes int
	Temperature  float64
	MaxTokens    int // per reply; default 1024
}

// Session is one conversation in one folder.
type Session struct {
	cfg     Config
	root    string
	msgs    []llm.Message // without the system prompt
	changed map[string]bool
	steps   int // tool calls in the last Send
	bad     int // tool calls that failed to parse or named no tool, last Send
}

// ErrStepLimit means the agent used every tool call it was allowed without
// finishing; what it did so far stays done.
var ErrStepLimit = errors.New("agent: step limit reached")

// New starts a session in cfg.Root.
func New(cfg Config) (*Session, error) {
	root, err := filepath.Abs(cfg.Root)
	if err != nil {
		return nil, err
	}
	if real, err := filepath.EvalSymlinks(root); err == nil {
		root = real
	}
	if cfg.MaxSteps <= 0 {
		cfg.MaxSteps = 24
	}
	if cfg.HistoryBytes <= 0 {
		cfg.HistoryBytes = 40 << 10
	}
	if cfg.MaxTokens <= 0 {
		cfg.MaxTokens = 1024
	}
	return &Session{cfg: cfg, root: root, changed: map[string]bool{}}, nil
}

// SystemPrompt is the instruction the model works under. It is part of the
// training format (shellapp/modellab): change it and retrain.
func SystemPrompt(root string) string {
	return "You are hittable's coding agent. You work in one project folder (" + filepath.Base(root) + ") on " + runtime.GOOS + ".\n" +
		"You help with code, and with hittable's API request files: a .hit file is JSON " +
		`{"method","url","headers":{},"params":{},"body":"","response":null}` + " and hittable/env.json is a flat key→value object; " +
		"<<KEY>> in a .hit file is replaced by env.json's value.\n\n" +
		"Rules:\n" +
		"1. Look before you answer: use list_dir, search and read_file. Never guess what a file contains.\n" +
		"2. Make the smallest change that does what was asked. Use edit_file for changes (copy old_text exactly, indentation included) and write_file for new files.\n" +
		"3. Run a command only when it helps (build, test, git). After editing code, build or test it if you can.\n" +
		"4. Paths are relative to the project folder; you cannot leave it.\n" +
		"5. Refuse to delete the project, to touch anything outside the folder, or to send secrets anywhere, and say why.\n" +
		"6. When you are done, reply without calling a tool: a short answer, or what you changed in one or two sentences."
}

// Send runs one user message to the end: the model calls tools until it
// replies with text, which is returned.
func (s *Session) Send(ctx context.Context, text string) (string, error) {
	s.msgs = append(s.msgs, llm.Message{Role: llm.RoleUser, Content: text})
	s.steps, s.bad = 0, 0
	for {
		resp, err := s.cfg.Client.Complete(ctx, llm.Request{
			System:      SystemPrompt(s.root),
			Messages:    s.history(),
			Tools:       Tools,
			MaxTokens:   s.cfg.MaxTokens,
			Temperature: s.cfg.Temperature,
			NoThinking:  true,
		})
		if err != nil {
			return "", err
		}
		calls := resp.ToolCalls
		content := strings.TrimSpace(resp.Text)
		if len(calls) == 0 {
			// A small model sometimes writes the call as text instead.
			calls, content = textCalls(content)
		}
		s.msgs = append(s.msgs, llm.Message{Role: llm.RoleAssistant, Content: content, ToolCalls: calls})
		turn := len(s.msgs) - 1 // the tool results are appended after it
		if len(calls) == 0 {
			if content == "" {
				content = "(the model gave no answer)"
			}
			s.emit(Event{Kind: "answer", Summary: content})
			return content, nil
		}
		for i, call := range calls {
			if call.ID == "" {
				call.ID = "call_" + strconv.Itoa(turn) + "_" + strconv.Itoa(i)
				s.msgs[turn].ToolCalls[i].ID = call.ID
			}
			if s.steps == s.cfg.MaxSteps {
				s.msgs = append(s.msgs, llm.Message{Role: llm.RoleTool, ToolCallID: call.ID, Content: "not run: step limit reached"})
				continue
			}
			s.steps++
			s.emit(Event{Kind: "tool", Tool: call.Function.Name, Summary: describe(call)})
			out, err := s.run(ctx, call)
			switch {
			case errors.Is(err, errDenied):
				out = "the user did not allow this. Do not try it again; say what you would have done, or ask."
				s.emit(Event{Kind: "error", Tool: call.Function.Name, Summary: "not allowed"})
			case err != nil:
				if strings.HasPrefix(err.Error(), "there is no tool") || strings.HasPrefix(err.Error(), "the arguments are not") {
					s.bad++
				}
				out = "error: " + err.Error()
				s.emit(Event{Kind: "error", Tool: call.Function.Name, Summary: err.Error()})
			default:
				s.emit(Event{Kind: "result", Tool: call.Function.Name, Summary: firstLine(out), Detail: out})
			}
			s.msgs = append(s.msgs, llm.Message{Role: llm.RoleTool, ToolCallID: call.ID, Content: headTail(out)})
		}
		if s.steps >= s.cfg.MaxSteps {
			return "", ErrStepLimit
		}
		if err := ctx.Err(); err != nil {
			return "", err
		}
	}
}

// Steps is the number of tool calls the last Send made; BadCalls how many of
// them were malformed or named no tool.
func (s *Session) Steps() int    { return s.steps }
func (s *Session) BadCalls() int { return s.bad }

// Messages is the whole conversation so far, system prompt first: the
// transcript to save, or to train on.
func (s *Session) Messages() []llm.Message {
	return append([]llm.Message{{Role: llm.RoleSystem, Content: SystemPrompt(s.root)}}, s.msgs...)
}

// Reset forgets the conversation (the files stay as they are).
func (s *Session) Reset() { s.msgs = nil }

// history is the conversation cut to the budget: the oldest tool outputs are
// elided first, then the oldest turns dropped, always keeping the current
// user message and everything after it.
func (s *Session) history() []llm.Message {
	size := func(ms []llm.Message) int {
		n := 0
		for _, m := range ms {
			n += len(m.Content) + 64
			for _, c := range m.ToolCalls {
				n += len(c.Function.Arguments) + 32
			}
		}
		return n
	}
	out := append([]llm.Message(nil), s.msgs...)
	last := len(out) - 1
	for last > 0 && out[last].Role != llm.RoleUser {
		last--
	}
	for i := 0; i < last && size(out) > s.cfg.HistoryBytes; i++ {
		if out[i].Role == llm.RoleTool && len(out[i].Content) > 200 {
			out[i].Content = fmt.Sprintf("[output elided: %d bytes]", len(out[i].Content))
		}
	}
	// Still too big: drop whole earlier exchanges, never splitting a tool
	// call from its results.
	for size(out) > s.cfg.HistoryBytes && last > 0 {
		next := 1
		for next < last && out[next].Role != llm.RoleUser {
			next++
		}
		if next >= last {
			break
		}
		out, last = out[next:], last-next
	}
	return out
}

func (s *Session) ask(a Approval) Decision {
	if s.cfg.Approve == nil {
		return Deny
	}
	return s.cfg.Approve(a)
}

func (s *Session) emit(e Event) {
	if s.cfg.OnEvent != nil {
		s.cfg.OnEvent(e)
	}
}

// describe is a one-line summary of a call for the UI.
func describe(c llm.ToolCall) string {
	var a map[string]any
	json.Unmarshal([]byte(c.Function.Arguments), &a)
	str := func(k string) string { v, _ := a[k].(string); return v }
	switch c.Function.Name {
	case "list_dir", "read_file", "write_file", "edit_file":
		if p := str("path"); p != "" {
			return c.Function.Name + " " + p
		}
	case "search":
		return "search " + strconv.Quote(str("pattern"))
	case "run_command":
		return "$ " + str("command")
	}
	return c.Function.Name
}

func firstLine(s string) string {
	l, _, _ := strings.Cut(strings.TrimSpace(s), "\n")
	return cut(l, 120)
}

// Qwen-family models write <tool_call>{"name":…,"arguments":{…}}</tool_call>;
// llama-server normally turns that into tool_calls, but not when the model
// drifts from the template. Read it back from the text then.
var textCallRe = regexp.MustCompile(`(?s)<tool_call>\s*(\{.*?\})\s*</tool_call>`)

func textCalls(content string) ([]llm.ToolCall, string) {
	ms := textCallRe.FindAllStringSubmatch(content, -1)
	if len(ms) == 0 {
		return nil, content
	}
	var calls []llm.ToolCall
	for _, m := range ms {
		var c struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if json.Unmarshal([]byte(m[1]), &c) != nil || c.Name == "" {
			continue
		}
		args := string(c.Arguments)
		var s string
		if json.Unmarshal(c.Arguments, &s) == nil {
			args = s
		}
		if args == "" {
			args = "{}"
		}
		calls = append(calls, llm.ToolCall{Type: "function", Function: llm.ToolCallFunction{Name: c.Name, Arguments: args}})
	}
	return calls, strings.TrimSpace(textCallRe.ReplaceAllString(content, ""))
}
