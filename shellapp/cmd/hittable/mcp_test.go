package main

import (
	"bufio"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hittable/shellapp/internal/hitmcp"
)

func TestMCPHelpListsEveryTool(t *testing.T) {
	out, err := run(t, "mcp", "-h")
	if err != nil {
		t.Fatal(err)
	}
	for _, tl := range hitmcp.Tools {
		if !strings.Contains(out, tl.Name) {
			t.Errorf("hittable mcp -h does not list %s", tl.Name)
		}
	}
	for _, want := range []string{"--allow-production", "claude mcp add hittable -- hittable mcp", ".mcpb"} {
		if !strings.Contains(out, want) {
			t.Errorf("hittable mcp -h lacks %q", want)
		}
	}
	if root, _ := run(t, "-h"); !strings.Contains(root, "hittable mcp") {
		t.Error("hittable -h does not mention hittable mcp")
	}
}

// The real binary over real stdio: every byte on stdout is JSON-RPC, and a
// run_request reaches the API.
func TestMCPStdio(t *testing.T) {
	bin := buildBinary(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"pong":true}`)
	}))
	defer srv.Close()
	root := t.TempDir()
	for p, c := range map[string]string{
		"hittable/env.json": `{"BASE":"` + srv.URL + `"}`,
		"hittable/ping.hit": `{"method":"GET","url":"<<BASE>>/ping"}`,
	} {
		os.MkdirAll(filepath.Join(root, filepath.Dir(p)), 0o755)
		os.WriteFile(filepath.Join(root, p), []byte(c), 0o644)
	}

	cmd := exec.Command(bin, "mcp")
	cmd.Dir = filepath.Join(root, "hittable") // started inside the project
	cmd.Env = append(os.Environ(), "HITTABLE_HOME="+t.TempDir())
	stdin, _ := cmd.StdinPipe()
	stdout, _ := cmd.StdoutPipe()
	var stderr strings.Builder
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	lines := bufio.NewScanner(stdout)
	lines.Buffer(nil, 1<<20)
	read := func() map[string]any {
		t.Helper()
		if !lines.Scan() {
			t.Fatalf("no reply; stderr: %s", stderr.String())
		}
		var m map[string]any
		if err := json.Unmarshal(lines.Bytes(), &m); err != nil || m["jsonrpc"] != "2.0" {
			t.Fatalf("stdout carried a non JSON-RPC line: %q", lines.Text())
		}
		return m
	}
	send := func(s string) { io.WriteString(stdin, s+"\n") }

	send(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"t","version":"1"}}}`)
	init := read()["result"].(map[string]any)
	if !strings.Contains(init["instructions"].(string), "run_request") {
		t.Errorf("instructions: %v", init["instructions"])
	}
	send(`{"jsonrpc":"2.0","method":"notifications/initialized"}`)
	send(`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`)
	if n := len(read()["result"].(map[string]any)["tools"].([]any)); n != len(hitmcp.Tools) {
		t.Errorf("tools/list returned %d tools", n)
	}
	send(`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"run_request","arguments":{"path":"hittable/ping.hit"}}}`)
	res := read()["result"].(map[string]any)
	sc, _ := json.Marshal(res["structuredContent"])
	if !strings.Contains(string(sc), `"pong":true`) || !strings.Contains(string(sc), `"passed":1`) {
		t.Errorf("run_request: %s", sc)
	}
	stdin.Close()
	for lines.Scan() {
		t.Errorf("stdout after the last reply: %q", lines.Text())
	}
	if err := cmd.Wait(); err != nil {
		t.Errorf("exit: %v; stderr: %s", err, stderr.String())
	}
}
