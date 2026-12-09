package main

import (
	"go/parser"
	"go/token"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPinReadsTheHubAndRewritesTheConstants(t *testing.T) {
	sha := strings.Repeat("ab", 32)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/revision/main"):
			w.Write([]byte(`{"sha":"c0ffee1234","private":false,"gated":false}`))
		case strings.HasSuffix(r.URL.Path, "/tree/c0ffee1234"):
			w.Write([]byte(`[{"path":"README.md"},{"path":"hittable-0.8b-q4_k_m.gguf","lfs":{"oid":"` + sha + `","size":532000000}}]`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	API = srv.URL + "/api/models/"

	p, err := lookup("Pantho-Haque/hittable-0.8b-GGUF", "main", "hittable-0.8b-q4_k_m.gguf")
	if err != nil {
		t.Fatal(err)
	}
	if p.Revision != "c0ffee1234" || p.SHA256 != sha || p.Bytes != 532000000 {
		t.Fatalf("pin = %+v", p)
	}

	src, err := os.ReadFile("../../internal/runner/artifacts.go")
	if err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(t.TempDir(), "artifacts.go")
	os.WriteFile(dst, src, 0o644)
	if err := writeArtifacts(dst, p, 1150000000); err != nil {
		t.Fatal(err)
	}
	out, _ := os.ReadFile(dst)
	for _, want := range []string{`ModelRevision = "c0ffee1234"`, `ModelDownloadBytes = 532000000`, `ModelSHA256        = "` + sha + `"`, `ModelRAMBytes = 1150000000`} {
		if !strings.Contains(string(out), want) {
			t.Errorf("missing %q", want)
		}
	}
	if strings.Count(string(out), `\`) != strings.Count(string(src), `\`) {
		t.Error("the rewrite changed backslashes elsewhere in the file")
	}
	if _, err := parser.ParseFile(token.NewFileSet(), dst, out, 0); err != nil {
		t.Fatalf("the rewritten file does not parse: %v", err)
	}
}

func TestPinRefusesAPrivateRepo(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"sha":"x","private":true}`))
	}))
	defer srv.Close()
	API = srv.URL + "/api/models/"
	if _, err := lookup("a/b", "main", "f.gguf"); err == nil || !strings.Contains(err.Error(), "private") {
		t.Fatalf("err = %v", err)
	}
}
