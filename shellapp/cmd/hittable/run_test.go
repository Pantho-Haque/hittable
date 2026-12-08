package main

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// runProject builds a hittable/ folder against a fake API and chdirs into it.
func runProject(t *testing.T) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/users":
			io.WriteString(w, `[{"id":1,"name":"Ada"}]`)
		case "/big":
			io.WriteString(w, strings.Repeat("x", 5000))
		case "/secret":
			io.WriteString(w, `{"echo":"`+r.Header.Get("X-Key")+`"}`)
		default:
			w.WriteHeader(http.StatusNotFound)
			io.WriteString(w, `{"error":"no such route"}`)
		}
	}))
	t.Cleanup(srv.Close)
	root := t.TempDir()
	t.Chdir(root)
	files := map[string]string{
		"hittable/env.json":            `{"BASE":"` + srv.URL + `"}`,
		"hittable/env.local.json":      `{"KEY":"top-secret-key"}`,
		"hittable/users/a-list.hit":    `{"method":"GET","url":"<<BASE>>/users","headers":{},"params":{},"body":"","response":null}`,
		"hittable/users/b-missing.hit": `{"method":"GET","url":"<<BASE>>/nope","headers":{},"params":{},"body":"","response":null}`,
		"hittable/big.hit":             `{"method":"GET","url":"<<BASE>>/big","headers":{},"params":{},"body":"","response":null}`,
		"hittable/secret.hit":          `{"method":"GET","url":"<<BASE>>/secret","headers":{"X-Key":"<<KEY>>"},"params":{},"body":"","response":null}`,
	}
	for rel, c := range files {
		p := filepath.Join(root, filepath.FromSlash(rel))
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(c), 0o644)
	}
}

func exitOf(err error) int {
	var code exitCode
	if errors.As(err, &code) {
		return int(code)
	}
	if err != nil {
		return -1
	}
	return 0
}

func TestRunHuman(t *testing.T) {
	runProject(t)
	out, err := run(t, "run", "hittable/users/a-list.hit")
	if exitOf(err) != 0 {
		t.Fatalf("exit %v\n%s", err, out)
	}
	for _, want := range []string{"GET    hittable/users/a-list.hit  ✓ 200 OK", `"name": "Ada"`, "1 request · 1 passed · 0 failed"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}

	// A folder runs in path order; one 404 makes the exit status 1.
	out, err = run(t, "run", "hittable/users/")
	if exitOf(err) != 1 {
		t.Errorf("want exit 1, got %v", err)
	}
	if a, b := strings.Index(out, "a-list.hit"), strings.Index(out, "b-missing.hit  ✗ 404 Not Found"); a < 0 || b < a {
		t.Errorf("order or 404 line wrong:\n%s", out)
	}

	// --bail stops after the first failure and reports the rest as skipped.
	out, err = run(t, "run", "--bail", "hittable/users/b-missing.hit", "hittable/users/a-list.hit")
	if exitOf(err) != 1 || strings.Contains(out, "a-list.hit") || !strings.Contains(out, "1 skipped") {
		t.Errorf("bail:\n%s", out)
	}

	// Bodies are cut at --max-body; 0 shows all.
	out, _ = run(t, "run", "--max-body", "100", "hittable/big.hit")
	if !strings.Contains(out, "more (--max-body 0 shows all)") || strings.Contains(out, strings.Repeat("x", 101)) {
		t.Errorf("max-body:\n%s", out)
	}
	out, _ = run(t, "run", "--max-body", "0", "hittable/big.hit")
	if !strings.Contains(out, strings.Repeat("x", 5000)) {
		t.Error("--max-body 0 should print the whole body")
	}

	// env.local.json values never reach the output.
	out, _ = run(t, "run", "--headers", "hittable/secret.hit")
	if strings.Contains(out, "top-secret-key") || !strings.Contains(out, "«KEY»") || !strings.Contains(out, "Content-Type:") {
		t.Errorf("secret leaked or headers missing:\n%s", out)
	}
}

func TestRunJSON(t *testing.T) {
	runProject(t)
	out, err := run(t, "run", "--json", "hittable/users/", "hittable/secret.hit")
	if exitOf(err) != 1 {
		t.Errorf("want exit 1, got %v", err)
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) != 4 {
		t.Fatalf("want 3 results + summary, got:\n%s", out)
	}
	var first struct {
		Type   string `json:"type"`
		Path   string `json:"path"`
		OK     bool   `json:"ok"`
		Status int    `json:"status"`
		Body   []struct {
			Name string `json:"name"`
		} `json:"body"`
	}
	if err := json.Unmarshal([]byte(lines[0]), &first); err != nil {
		t.Fatal(err)
	}
	if first.Type != "result" || first.Path != "hittable/users/a-list.hit" || !first.OK || first.Status != 200 || len(first.Body) != 1 || first.Body[0].Name != "Ada" {
		t.Errorf("first line: %s", lines[0])
	}
	if strings.Contains(lines[2], "top-secret-key") {
		t.Errorf("secret in JSON: %s", lines[2])
	}
	var sum map[string]any
	json.Unmarshal([]byte(lines[3]), &sum)
	if sum["type"] != "summary" || sum["total"] != 3.0 || sum["passed"] != 2.0 || sum["failed"] != 1.0 {
		t.Errorf("summary: %s", lines[3])
	}
}

func TestRunUsageErrors(t *testing.T) {
	runProject(t)
	for _, args := range [][]string{
		{"run", "hittable/nothing-here.hit"},
		{"run", "--var", "NOEQUALS", "hittable/big.hit"},
	} {
		if _, err := run(t, args...); exitOf(err) != 2 {
			t.Errorf("%v: want exit 2, got %v", args, err)
		}
	}
	if _, err := run(t, "run"); err == nil {
		t.Error("run with no arguments: want error")
	}
	out, _ := run(t, "run", "--help")
	for _, want := range []string{"--json", "--var", "--max-body", "--headers", "--save", "--yes", "--bail", "Exit status"} {
		if !strings.Contains(out, want) {
			t.Errorf("run help missing %q", want)
		}
	}
}

// Log in, then the next file in the same run uses the captured token; the
// output names the variable and hides its value.
func TestRunCaptureOutput(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/login" {
			io.WriteString(w, `{"token":"tok-cli-999"}`)
			return
		}
		if r.Header.Get("Authorization") != "Bearer tok-cli-999" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		io.WriteString(w, `{"me":true}`)
	}))
	defer srv.Close()
	root := t.TempDir()
	t.Chdir(root)
	for rel, c := range map[string]string{
		"hittable/env.json":       `{"BASE":"` + srv.URL + `"}`,
		"hittable/auth/login.hit": `{"method":"POST","url":"<<BASE>>/login","capture":{"TOKEN":"$.token","NOPE":"$.x"}}`,
		"hittable/users/me.hit":   `{"method":"GET","url":"<<BASE>>/me","headers":{"Authorization":"Bearer <<TOKEN>>"}}`,
	} {
		p := filepath.Join(root, filepath.FromSlash(rel))
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(c), 0o644)
	}

	out, err := run(t, "run", "hittable/auth/login.hit", "hittable/users/")
	if exitOf(err) != 0 {
		t.Fatalf("exit %v\n%s", err, out)
	}
	for _, want := range []string{"captured TOKEN → env.local.json", "! capture NOPE: $.x matched nothing", `"token": "«TOKEN»"`, "2 requests · 2 passed"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out, "tok-cli-999") {
		t.Errorf("captured value printed:\n%s", out)
	}

	out, _ = run(t, "run", "--json", "hittable/auth/login.hit")
	var line struct {
		Captured        []string `json:"captured"`
		CaptureWarnings []string `json:"captureWarnings"`
	}
	json.Unmarshal([]byte(strings.SplitN(out, "\n", 2)[0]), &line)
	if len(line.Captured) != 1 || line.Captured[0] != "TOKEN" || len(line.CaptureWarnings) != 1 {
		t.Errorf("json: %s", out)
	}
}
