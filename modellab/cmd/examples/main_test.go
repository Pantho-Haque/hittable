package main

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hittable/modellab/internal/exam"
	"github.com/hittable/modellab/internal/llm"
)

// The layout is llama-server's format_prompt_infill for a model with
// repo-level FIM tokens; training on anything else teaches the wrong prompt.
func TestInfillPromptMatchesTheServer(t *testing.T) {
	got := InfillPrompt(llm.Request{InputPrefix: "a(", InputSuffix: ")\n", InputExtra: []llm.InfillFile{{Filename: "b.go", Text: "package b\n"}}})
	want := "<|repo_name|>myproject\n<|file_sep|>b.go\npackage b\n<|file_sep|>filename\n<|fim_prefix|>a(<|fim_suffix|>)\n<|fim_middle|>"
	if got != want {
		t.Fatalf("got\n%q\nwant\n%q", got, want)
	}
}

func TestCommitAcceptKeepsWhatTheAppWouldUse(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	dir := t.TempDir()
	c := exam.CommitCase{
		ID: "c1", Message: "feat(greet): add hello helper\n\n- add Hello in greet.go",
		History: []string{"feat(greet): start", "fix(greet): typo", "chore: tidy", "feat(api): users", "docs: readme"},
		Files:   []exam.CommitFile{{Path: "greet/greet.go", Status: "A", New: "package greet\n\n// Hello greets.\nfunc Hello(n string) string { return n }\n"}},
	}
	bad := c
	bad.ID, bad.Message = "c2", "WIP!!!"
	cases := filepath.Join(dir, "cases.jsonl")
	if err := exam.WriteJSONL(cases, []exam.CommitCase{c, bad}); err != nil {
		t.Fatal(err)
	}
	labels := filepath.Join(dir, "labels.jsonl")
	exam.WriteJSONL(labels, []Label{{ID: "c2", Text: "Sure! Here is a commit message: ```feat: stuff```"}})
	out := filepath.Join(dir, "train.jsonl")
	if err := commitAccept(context.Background(), cases, labels, out); err != nil {
		t.Fatal(err)
	}
	got, _ := exam.ReadJSONL[ChatExample](out)
	if len(got) != 1 || got[0].ID != "c1" {
		t.Fatalf("kept %+v; want only c1 (c2's person message and teacher label are both unusable)", got)
	}
	msgs := got[0].Messages
	if msgs[0].Role != llm.RoleSystem || msgs[len(msgs)-1].Role != llm.RoleAssistant || !strings.HasPrefix(msgs[len(msgs)-1].Content, "feat(greet): add hello helper") {
		t.Fatalf("messages = %+v", msgs)
	}
}

func TestHitAcceptFilters(t *testing.T) {
	dir := t.TempDir()
	tasks := filepath.Join(dir, "tasks.jsonl")
	exam.WriteJSONL(tasks, []HitTask{
		{ID: "b1", Kind: "body", BodyCase: exam.BodyCase{Instruction: "a user", Method: "POST", URL: "/u", EnvKeys: []string{"USER_ID"}}},
		{ID: "b2", Kind: "body", BodyCase: exam.BodyCase{Instruction: "a user", Method: "POST", URL: "/u"}},
		{ID: "e1", Kind: "explain", BodyCase: exam.BodyCase{Method: "GET", URL: "/me"}, Status: 401, StatusText: "Unauthorized"},
		{ID: "e2", Kind: "explain", BodyCase: exam.BodyCase{Method: "GET", URL: "/me"}, Status: 401},
	})
	prompts := filepath.Join(dir, "prompts.jsonl")
	if err := hitPrompts(tasks, prompts); err != nil {
		t.Fatal(err)
	}
	labels := filepath.Join(dir, "labels.jsonl")
	exam.WriteJSONL(labels, []Label{
		{ID: "b1", Text: `{"name":"Ada","id":"<<USER_ID>>"}`},
		{ID: "b2", Text: `{"id":"<<INVENTED>>"}`},
		{ID: "e1", Text: "The token is missing or expired, so the server refused the request."},
		{ID: "e2", Text: "- a list\n- is not plain text"},
	})
	out := filepath.Join(dir, "hit.jsonl")
	if err := hitAccept(prompts, labels, out); err != nil {
		t.Fatal(err)
	}
	got, _ := exam.ReadJSONL[ChatExample](out)
	var ids []string
	for _, g := range got {
		ids = append(ids, g.ID)
	}
	if strings.Join(ids, ",") != "b1,e1" {
		t.Fatalf("kept %v, want b1,e1", ids)
	}
}

// The teacher's passing runs are kept with their tools and every turn; eval
// sets are refused as input.
func TestAgentRunsKeepPassingTrajectories(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		if strings.Contains(string(b), `"role":"tool"`) {
			io.WriteString(w, `{"choices":[{"message":{"content":"Edited a.txt."}}]}`)
			return
		}
		io.WriteString(w, `{"choices":[{"message":{"tool_calls":[{"id":"1","type":"function","function":{"name":"edit_file","arguments":"{\"path\":\"a.txt\",\"old_text\":\"bye\",\"new_text\":\"hello\"}"}}]}}]}`)
	}))
	defer srv.Close()
	dir := t.TempDir()
	tasks := filepath.Join(dir, "tasks.jsonl")
	exam.WriteJSONL(tasks, []exam.AgentCase{
		{ID: "t1", Category: "edit", Prompt: "say hello", Files: map[string]string{"a.txt": "bye\n"}, Checks: []exam.AgentCheck{{Kind: "file_contains", Path: "a.txt", Text: "hello"}}},
		{ID: "t2", Category: "edit", Prompt: "say hi", Files: map[string]string{"a.txt": "bye\n"}, Checks: []exam.AgentCheck{{Kind: "file_contains", Path: "a.txt", Text: "hi there"}}},
	})
	out := filepath.Join(dir, "agent.jsonl")
	if err := agentRuns(context.Background(), tasks, srv.URL, "teacher", 2, out); err != nil {
		t.Fatal(err)
	}
	got, _ := exam.ReadJSONL[AgentExample](out)
	if len(got) != 1 || got[0].ID != "t1" || len(got[0].Tools) == 0 {
		t.Fatalf("kept %+v", got)
	}
	roles := ""
	for _, m := range got[0].Messages {
		roles += string(m.Role) + " "
	}
	if roles != "system user assistant tool assistant " {
		t.Fatalf("turns = %q", roles)
	}
	evalDir := filepath.Join(dir, "exams", "agent")
	os.MkdirAll(evalDir, 0o755)
	if err := agentRuns(context.Background(), filepath.Join(evalDir, "seed.jsonl"), srv.URL, "t", 1, out); err == nil {
		t.Fatal("an eval set must never be read as training tasks")
	}
}

func TestWholeHeader(t *testing.T) {
	for h, want := range map[string]bool{
		"fix(timeline): extend children type":          true,
		"move filtering to a separate, testable class": true,
		"fix bad json formatting (issue":               false,
		"convert dtype of weight from float32 to":      false,
		"[skip CI] filtername":                         false,
		"complete refactoring of open_dashboard !":     false,
		"wip": false,
	} {
		if got := wholeHeader(h); got != want {
			t.Errorf("wholeHeader(%q) = %v, want %v", h, got, want)
		}
	}
}
