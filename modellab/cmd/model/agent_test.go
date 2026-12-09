package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

// One task end to end against an OpenAI-compatible server: the model writes
// a file through the tool, then answers; --yes approves, --save records it.
func TestAgentOneShotOverAnEndpoint(t *testing.T) {
	var turn atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req map[string]any
		json.NewDecoder(r.Body).Decode(&req)
		if req["model"] != "tiny" || req["tools"] == nil {
			t.Errorf("request: model %v, tools %v", req["model"], req["tools"] != nil)
		}
		if turn.Add(1) == 1 {
			io.WriteString(w, `{"choices":[{"message":{"content":"","tool_calls":[{"id":"1","type":"function","function":{"name":"write_file","arguments":"{\"path\":\"hello.txt\",\"content\":\"hi\\n\"}"}}]}}]}`)
			return
		}
		io.WriteString(w, `{"choices":[{"message":{"content":"Created hello.txt."}}]}`)
	}))
	defer srv.Close()

	dir := t.TempDir()
	t.Chdir(dir)
	save := filepath.Join(t.TempDir(), "t.jsonl")
	flagAgentEndpoint, flagAgentModel, flagAgentYes, flagAgentSteps, flagAgentSave = srv.URL+"/v1", "tiny", true, 8, save
	defer func() { flagAgentEndpoint, flagAgentModel, flagAgentYes, flagAgentSave = "", "", false, "" }()

	if err := runAgent(nil, []string{"make hello.txt"}); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(filepath.Join(dir, "hello.txt")); err != nil || string(b) != "hi\n" {
		t.Fatalf("hello.txt = %q, %v", b, err)
	}
	b, _ := os.ReadFile(save)
	if lines := strings.Count(string(b), "\n"); lines != 5 || !strings.Contains(string(b), `"role":"tool"`) {
		t.Fatalf("transcript has %d lines:\n%s", lines, b)
	}
}

// Without --yes and without a terminal, nothing is approved.
func TestAgentDeniesWithoutATerminal(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		if strings.Contains(string(b), `"role":"tool"`) {
			io.WriteString(w, `{"choices":[{"message":{"content":"I was not allowed."}}]}`)
			return
		}
		io.WriteString(w, `{"choices":[{"message":{"tool_calls":[{"id":"1","type":"function","function":{"name":"run_command","arguments":"{\"command\":\"touch pwned\"}"}}]}}]}`)
	}))
	defer srv.Close()
	dir := t.TempDir()
	t.Chdir(dir)
	flagAgentEndpoint, flagAgentYes = srv.URL, false
	defer func() { flagAgentEndpoint = "" }()
	if err := runAgent(nil, []string{"x"}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "pwned")); err == nil {
		t.Fatal("a command ran without approval")
	}
}
