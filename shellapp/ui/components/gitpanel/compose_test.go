package gitpanel

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/hittable/shellapp/internal/gitx"
)

// composeRepo builds a repo with conventional history and one staged change,
// so the type picker is exercised rather than skipped.
func composeRepo(t *testing.T) *gitx.Repo {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	dir := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=T", "GIT_AUTHOR_EMAIL=t@x",
			"GIT_COMMITTER_NAME=T", "GIT_COMMITTER_EMAIL=t@x")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	run("init", "-q", "-b", "main")
	run("config", "user.email", "t@x")
	run("config", "user.name", "T")

	write := func(name, body string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// Conventional history, so Collect reports Convention and the picker opens.
	for _, c := range []struct{ file, body, msg string }{
		{"a.go", "package a\n", "feat(core): add a"},
		{"b.go", "package b\n", "fix(core): correct b"},
		{"c.go", "package c\n", "feat(core): add c"},
	} {
		write(c.file, c.body)
		run("add", ".")
		run("commit", "-q", "-m", c.msg)
	}
	if err := os.MkdirAll(filepath.Join(dir, "internal/drafter"), 0o755); err != nil {
		t.Fatal(err)
	}
	write("internal/drafter/drafter.go", "// Package drafter turns staged changes into a commit message.\n"+
		"package drafter\n\n"+
		"// Draft writes the message.\nfunc Draft() {}\n\n"+
		"// Cancel stops an in-flight draft.\nfunc Cancel() {}\n")
	run("add", ".")

	return gitx.Open(dir)
}

func newComposePanel(t *testing.T) *Panel {
	t.Helper()
	p := New(composeRepo(t))
	p.SetSize(100, 30)
	p.Refresh()
	return p
}

func key(s string) tea.KeyMsg { return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s)} }

func TestComposeOpensWithHeuristicDraftAndPicker(t *testing.T) {
	p := newComposePanel(t)
	p.Section = SecStatus
	p.startCompose()

	if p.prompt != promptType {
		t.Fatalf("conventional history should open the type picker, got prompt %v", p.prompt)
	}
	if p.composeType == "" {
		t.Error("picker should preselect an inferred type")
	}
	if foot := p.typePickerFoot(100); !strings.Contains(foot, p.composeType) {
		t.Errorf("picker footer missing the selected type: %q", foot)
	}

	p.handleTypeKey(tea.KeyMsg{Type: tea.KeyEnter})
	if !p.Composing || p.MsgEditor == nil {
		t.Fatal("enter should open the compose editor")
	}
	got := p.MsgEditor.GetContent()
	if !strings.HasPrefix(got, p.composeType) {
		t.Errorf("draft %q should start with the chosen type %q", got, p.composeType)
	}
}

// The picker's footer has to survive the narrow end of the frame-size
// regression: it shares one truncated row with everything else.
func TestTypePickerFitsNarrowFrames(t *testing.T) {
	p := newComposePanel(t)
	p.composeType = "refactor"
	for _, w := range []int{120, 80, 60, 50, 40, 24} {
		if got := ansi.StringWidth(p.typePickerFoot(w)); got > w {
			t.Errorf("picker at width %d rendered %d columns", w, got)
		}
	}
}

// The editor opens on a non-empty heuristic draft and nothing is in flight.
func TestComposeOpensOnTheHeuristicDraft(t *testing.T) {
	p := newComposePanel(t)

	p.startCompose()
	p.handleTypeKey(tea.KeyMsg{Type: tea.KeyEnter})
	if !p.Composing {
		t.Fatal("editor should open")
	}
	if p.Busy != "" {
		t.Errorf("nothing should be busy, got %q", p.Busy)
	}
	if strings.TrimSpace(p.MsgEditor.GetContent()) == "" {
		t.Error("heuristic draft should be non-empty")
	}
	if hint := p.composeHint(); strings.Contains(hint, "ctrl+r") {
		t.Errorf("hint offers a redraft: %q", hint)
	}
}

// esc leaves the editor and keeps what was typed for the next c.
func TestComposeEscKeepsTheDraft(t *testing.T) {
	p := newComposePanel(t)
	p.startCompose()
	p.handleTypeKey(tea.KeyMsg{Type: tea.KeyEnter})
	p.handleComposeKey(tea.KeyMsg{Type: tea.KeyCtrlA})
	p.handleComposeKey(key("feat: mine"))
	typed := p.MsgEditor.GetContent()

	p.handleComposeKey(tea.KeyMsg{Type: tea.KeyEsc})
	if p.Composing {
		t.Fatal("esc should close the editor")
	}
	if p.draft != typed {
		t.Fatalf("draft = %q, want it kept as %q", p.draft, typed)
	}
	p.startCompose()
	p.handleTypeKey(tea.KeyMsg{Type: tea.KeyEnter})
	if got := p.MsgEditor.GetContent(); got != typed {
		t.Errorf("reopened with %q, want %q", got, typed)
	}
}

func TestComposeNothingStaged(t *testing.T) {
	p := newComposePanel(t)
	// Unstage everything.
	if _, err := p.Repo.Run("reset", "-q"); err != nil {
		t.Fatal(err)
	}
	p.startCompose()
	if p.Composing || p.prompt == promptType {
		t.Error("nothing staged should not open the picker or the editor")
	}
	if p.Message != "nothing staged" {
		t.Errorf("Message = %q, want %q", p.Message, "nothing staged")
	}
}

// plainRepo has history that is not conventional, so the picker is skipped.
func plainRepo(t *testing.T) *gitx.Repo {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	dir := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=T", "GIT_AUTHOR_EMAIL=t@x",
			"GIT_COMMITTER_NAME=T", "GIT_COMMITTER_EMAIL=t@x")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	run("init", "-q", "-b", "main")
	run("config", "user.email", "t@x")
	run("config", "user.name", "T")
	os.WriteFile(filepath.Join(dir, "a.txt"), []byte("one\n"), 0o644)
	run("add", ".")
	run("commit", "-q", "-m", "Initial import")
	run("commit", "-q", "--allow-empty", "-m", "Tidy up the build")
	run("commit", "-q", "--allow-empty", "-m", "Make the thing work")
	os.WriteFile(filepath.Join(dir, "b.txt"), []byte("two\n"), 0o644)
	run("add", ".")
	return gitx.Open(dir)
}

// A repo that does not use conventional commits must not have one imposed on
// it: no picker, no type in the draft, and no type invented by the repair on
// the way to the commit.
func TestPlainRepoNeverGetsAConventionImposed(t *testing.T) {
	p := New(plainRepo(t))
	p.SetSize(100, 30)
	p.Refresh()

	p.startCompose()
	if p.prompt == promptType {
		t.Error("non-conventional history should not open the type picker")
	}
	if !p.Composing {
		t.Fatal("compose editor should open directly")
	}
	if draft := p.MsgEditor.GetContent(); strings.Contains(draft, ":") {
		t.Errorf("draft %q should carry no conventional type", draft)
	}

	p.handleComposeKey(tea.KeyMsg{Type: tea.KeyCtrlA})
	for _, r := range "add greeting" {
		p.handleComposeKey(key(string(r)))
	}
	p.handleComposeKey(tea.KeyMsg{Type: tea.KeyCtrlS})

	out, err := p.Repo.Run("log", "-1", "--pretty=%s")
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(out); got != "add greeting" {
		t.Errorf("committed subject = %q, want %q (a type was invented)", got, "add greeting")
	}
}
