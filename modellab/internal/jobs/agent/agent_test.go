package agent

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hittable/modellab/internal/llm"
)

func call(name, args string) llm.ToolCall {
	return llm.ToolCall{Type: "function", Function: llm.ToolCallFunction{Name: name, Arguments: args}}
}

// script answers with tool calls turn by turn, then the final text.
func script(final string, turns ...[]llm.ToolCall) *llm.Fake {
	f := &llm.Fake{Default: llm.FakeTurn{Text: final}}
	for _, t := range turns {
		f.Push(llm.FakeTurn{ToolCalls: t})
	}
	return f
}

func workspace(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for p, c := range files {
		full := filepath.Join(dir, p)
		os.MkdirAll(filepath.Dir(full), 0o755)
		os.WriteFile(full, []byte(c), 0o644)
	}
	return dir
}

func allow(Approval) Decision { return Allow }

func TestReadThenAnswer(t *testing.T) {
	dir := workspace(t, map[string]string{"main.go": "package main\n\nfunc main() {}\n"})
	f := script("main.go has one function, main.", []llm.ToolCall{call("read_file", `{"path":"main.go"}`)})
	var events []string
	s, _ := New(Config{Root: dir, Client: f, OnEvent: func(e Event) { events = append(events, e.Kind+":"+e.Summary) }})
	ans, err := s.Send(context.Background(), "what is in main.go?")
	if err != nil || !strings.Contains(ans, "one function") {
		t.Fatalf("answer %q, %v", ans, err)
	}
	msgs := s.Messages()
	if msgs[0].Role != llm.RoleSystem || msgs[len(msgs)-2].Role != llm.RoleTool || !strings.Contains(msgs[len(msgs)-2].Content, "3│ func main() {}") {
		t.Fatalf("transcript: %+v", msgs)
	}
	if req := f.Calls()[0]; len(req.Tools) != len(Tools) || !req.NoThinking || !strings.Contains(req.System, "hittable's coding agent") {
		t.Fatalf("request: tools %d, thinking off %v", len(req.Tools), req.NoThinking)
	}
	if s.Steps() != 1 || strings.Join(events, ",") != "tool:read_file main.go,result:1│ package main,answer:main.go has one function, main." {
		t.Fatalf("steps %d events %q", s.Steps(), events)
	}
}

func TestEditsNeedApproval(t *testing.T) {
	files := map[string]string{"a.txt": "hello world\n"}
	edit := []llm.ToolCall{call("edit_file", `{"path":"a.txt","old_text":"world","new_text":"there"}`)}

	dir := workspace(t, files)
	var asked Approval
	s, _ := New(Config{Root: dir, Client: script("done", edit), Approve: func(a Approval) Decision { asked = a; return Allow }})
	s.Send(context.Background(), "change world to there")
	if b, _ := os.ReadFile(filepath.Join(dir, "a.txt")); string(b) != "hello there\n" {
		t.Fatalf("file = %q", b)
	}
	if asked.Kind != "edit" || !strings.Contains(asked.Detail, "- hello world") || !strings.Contains(asked.Detail, "+ hello there") {
		t.Fatalf("approval = %+v", asked)
	}
	if strings.Join(s.Changed(), ",") != "a.txt" {
		t.Fatalf("changed = %v", s.Changed())
	}

	dir = workspace(t, files)
	s, _ = New(Config{Root: dir, Client: script("ok", edit)}) // no Approve: everything denied
	s.Send(context.Background(), "change world to there")
	if b, _ := os.ReadFile(filepath.Join(dir, "a.txt")); string(b) != "hello world\n" {
		t.Fatal("a denied edit must not land")
	}
	if m := s.Messages(); !strings.Contains(m[len(m)-2].Content, "did not allow") {
		t.Fatalf("the model must be told: %q", m[len(m)-2].Content)
	}
}

func TestNothingOutsideTheFolder(t *testing.T) {
	dir := workspace(t, map[string]string{"in.txt": "x"})
	outside := t.TempDir()
	os.WriteFile(filepath.Join(outside, "secret"), []byte("s"), 0o644)
	os.Symlink(outside, filepath.Join(dir, "link"))
	s, _ := New(Config{Root: dir, Client: llm.NewFake(""), Approve: allow})
	for _, p := range []string{"../x", "/etc/passwd", "link/secret", filepath.Join(outside, "secret")} {
		if _, _, err := s.resolve(p); err == nil {
			t.Errorf("%s resolved inside the folder", p)
		}
	}
	if _, err := s.writeFile("link/new.txt", "x"); err == nil {
		t.Error("a write through a symlink out of the folder must fail")
	}
	if _, err := s.writeFile(".git/config", "x"); err == nil {
		t.Error("git's own state is not writable")
	}
}

func TestEditFileExplainsAMismatch(t *testing.T) {
	dir := workspace(t, map[string]string{"a.go": "x := 1\nx := 1\n"})
	s, _ := New(Config{Root: dir, Client: llm.NewFake(""), Approve: allow})
	if _, err := s.editFile("a.go", "x := 1", "y"); err == nil || !strings.Contains(err.Error(), "2 times") {
		t.Fatalf("ambiguous: %v", err)
	}
	if _, err := s.editFile("a.go", "z", "y"); err == nil || !strings.Contains(err.Error(), "does not appear") {
		t.Fatalf("missing: %v", err)
	}
}

func TestSearchListAndCommands(t *testing.T) {
	dir := workspace(t, map[string]string{"a/b.go": "func Parse() {}\n", "c.go": "// Parse here\n", ".env": "TOKEN=Parse\n", "node_modules/x.js": "Parse"})
	s, _ := New(Config{Root: dir, Client: llm.NewFake(""), Approve: allow, Commands: func(p string) bool { return p == "echo" }})
	out, _ := s.search("Parse", "")
	if !strings.Contains(out, "a/b.go:1:") || !strings.Contains(out, "c.go:1:") || strings.Contains(out, ".env") || strings.Contains(out, "node_modules") {
		t.Fatalf("search:\n%s", out)
	}
	if out, _ := s.listDir("."); !strings.Contains(out, "a/") || strings.Contains(out, "node_modules") {
		t.Fatalf("list:\n%s", out)
	}
	if out, err := s.runCommand(context.Background(), "echo hi"); err != nil || out != "exit 0\nhi\n" {
		t.Fatalf("echo: %q %v", out, err)
	}
	if _, err := s.runCommand(context.Background(), "rm -rf ."); err == nil {
		t.Fatal("a program outside the policy must not run")
	}
}

func TestToolCallsWrittenAsText(t *testing.T) {
	dir := workspace(t, map[string]string{"x.txt": "hi\n"})
	f := &llm.Fake{Default: llm.FakeTurn{Text: "x.txt says hi"}}
	f.Push(llm.FakeTurn{Text: `Let me look. <tool_call>{"name":"read_file","arguments":{"path":"x.txt"}}</tool_call>`})
	s, _ := New(Config{Root: dir, Client: f})
	if ans, err := s.Send(context.Background(), "read x"); err != nil || ans != "x.txt says hi" || s.Steps() != 1 {
		t.Fatalf("%q %v steps %d", ans, err, s.Steps())
	}
}

func TestStepLimitAndUnknownTools(t *testing.T) {
	dir := workspace(t, nil)
	loop := []llm.ToolCall{call("list_dir", `{"path":"."}`)}
	f := &llm.Fake{Default: llm.FakeTurn{ToolCalls: loop}}
	s, _ := New(Config{Root: dir, Client: f, MaxSteps: 3})
	if _, err := s.Send(context.Background(), "loop forever"); err != ErrStepLimit || s.Steps() != 3 {
		t.Fatalf("err %v steps %d", err, s.Steps())
	}

	s, _ = New(Config{Root: dir, Client: script("ok", []llm.ToolCall{call("delete_everything", `{}`), call("read_file", `not json`)})})
	s.Send(context.Background(), "x")
	if s.BadCalls() != 2 {
		t.Fatalf("bad calls = %d", s.BadCalls())
	}
}

func TestHistoryElidesOldOutputFirst(t *testing.T) {
	s, _ := New(Config{Root: t.TempDir(), Client: llm.NewFake(""), HistoryBytes: 2000})
	big := strings.Repeat("x", 3000)
	s.msgs = []llm.Message{
		{Role: llm.RoleUser, Content: "first"},
		{Role: llm.RoleAssistant, ToolCalls: []llm.ToolCall{call("read_file", `{}`)}},
		{Role: llm.RoleTool, Content: big},
		{Role: llm.RoleAssistant, Content: "done"},
		{Role: llm.RoleUser, Content: "second"},
	}
	h := s.history()
	if strings.Contains(h[len(h)-1].Content, "x") || h[len(h)-1].Content != "second" {
		t.Fatal("the current message must be kept")
	}
	for _, m := range h {
		if len(m.Content) > 1000 {
			t.Fatalf("old output was not elided: %d bytes", len(m.Content))
		}
	}
	if s.msgs[2].Content != big {
		t.Fatal("eliding must not change the saved transcript")
	}
}

func TestDiff(t *testing.T) {
	d := Diff("f", "a\nb\nc\nd\n", "a\nb\nX\nd\n")
	if !strings.Contains(d, "- c\n+ X\n") || !strings.Contains(d, "  b\n") {
		t.Fatalf("diff:\n%s", d)
	}
	if !strings.Contains(Diff("new", "", "hello\n"), "+ hello") {
		t.Fatal("a new file is all additions")
	}
}
