package hitrun

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/hittable/shellapp/internal/hitfile"
)

func write(t *testing.T, root, rel, content string) string {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestCollect(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)
	write(t, root, "hittable/users/b.hit", `{}`)
	write(t, root, "hittable/users/a.hit", `{}`)
	write(t, root, "hittable/users/nested/c.hit", `{}`)
	write(t, root, "hittable/users/notes.md", `x`)
	write(t, root, "hittable/users/.hidden/d.hit", `{}`)
	write(t, root, "hittable/auth/login.hit", `{}`)

	got, err := Collect([]string{"hittable/auth/login.hit", "hittable/users"})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"hittable/auth/login.hit",
		filepath.FromSlash("hittable/users/a.hit"),
		filepath.FromSlash("hittable/users/b.hit"),
		filepath.FromSlash("hittable/users/nested/c.hit"),
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("folder: got %v, want %v", got, want)
	}

	// A file listed twice runs once, at its first position.
	got, _ = Collect([]string{"hittable/users/b.hit", "hittable/users/"})
	if len(got) != 3 || filepath.Base(got[0]) != "b.hit" {
		t.Errorf("dedupe: %v", got)
	}

	// A quoted pattern is expanded here.
	got, err = Collect([]string{"hittable/users/*.hit"})
	if err != nil || len(got) != 2 {
		t.Errorf("glob: %v %v", got, err)
	}

	os.MkdirAll(filepath.Join(root, "empty"), 0o755)
	for _, bad := range [][]string{
		{"hittable/users/notes.md"}, // not a .hit
		{"hittable/missing.hit"},    // missing
		{"hittable/none/*.hit"},     // pattern with no match
		{"empty"},                   // folder with no .hit files
	} {
		if _, err := Collect(bad); err == nil {
			t.Errorf("%v: want error", bad)
		}
	}
}

func TestRun(t *testing.T) {
	var gotAuth, gotQuery string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth, gotQuery = r.Header.Get("Authorization"), r.URL.RawQuery
		if r.URL.Path == "/fail" {
			w.WriteHeader(http.StatusUnprocessableEntity)
			io.WriteString(w, `{"error":"email is required"}`)
			return
		}
		// Echo the secret back, as a login or debug endpoint might.
		io.WriteString(w, `{"token":"`+strings.TrimPrefix(gotAuth, "Bearer ")+`"}`)
	}))
	defer srv.Close()

	root := t.TempDir()
	write(t, root, "hittable/env.json", `{"BASE":"`+srv.URL+`","TOKEN":"public-token"}`)
	write(t, root, "hittable/env.local.json", `{"TOKEN":"s3cret-value"}`)
	ok := write(t, root, "hittable/users/me.hit", `{"method":"get","url":"<<BASE>>/me","headers":{"Authorization":"Bearer <<TOKEN>>"},"params":{"k":"<<TOKEN>>","x":"<<NOPE>>"},"body":"","response":null}`)
	fail := write(t, root, "hittable/users/fail.hit", `{"method":"POST","url":"<<BASE>>/fail","headers":{},"params":{},"body":"{}","response":null}`)

	r := Run(context.Background(), ok, Options{})
	if !r.Passed() || r.Method != "GET" {
		t.Fatalf("run: %+v", r)
	}
	if gotAuth != "Bearer s3cret-value" {
		t.Errorf("env.local.json should win over env.json: sent %q", gotAuth)
	}
	if strings.Contains(r.URL, "s3cret") || !strings.Contains(r.URL, "«TOKEN»") {
		t.Errorf("URL not redacted: %s", r.URL)
	}
	if got := r.Redact(`{"token":"s3cret-value"}`); got != `{"token":"«TOKEN»"}` {
		t.Errorf("redact: %s", got)
	}
	if !reflect.DeepEqual(r.UnknownVars, []string{"NOPE"}) {
		t.Errorf("unknown vars: %v", r.UnknownVars)
	}

	// --var overrides both env files.
	Run(context.Background(), ok, Options{Vars: map[string]string{"TOKEN": "from-flag"}})
	if gotAuth != "Bearer from-flag" || !strings.Contains(gotQuery, "k=from-flag") {
		t.Errorf("--var: auth %q query %q", gotAuth, gotQuery)
	}

	// A 4xx is a response that did not pass, not an error.
	r = Run(context.Background(), fail, Options{})
	if r.Passed() || r.Err != nil || r.Response == nil || r.Response.Status != 422 {
		t.Errorf("4xx: %+v", r)
	}

	// The file is untouched unless Save is set; with it the response lands in the file.
	before, _ := os.ReadFile(fail)
	if !strings.Contains(string(before), `"response":null`) {
		t.Fatalf("file changed without Save: %s", before)
	}
	Run(context.Background(), fail, Options{Save: true})
	saved, _ := os.ReadFile(fail)
	h, err := hitfile.Parse(saved)
	if err != nil || h.Response == nil || h.Response.Status != 422 || h.Body != "{}" {
		t.Errorf("save: %s", saved)
	}
}

func TestRunProductionGuard(t *testing.T) {
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits++ }))
	defer srv.Close()
	root := t.TempDir()
	write(t, root, "hittable/env.json", `{"HITTABLE_PRODUCTION":"true"}`)
	post := write(t, root, "hittable/a.hit", `{"method":"DELETE","url":"`+srv.URL+`"}`)
	get := write(t, root, "hittable/b.hit", `{"method":"GET","url":"`+srv.URL+`"}`)

	if r := Run(context.Background(), post, Options{}); r.Err == nil || !strings.Contains(r.Err.Error(), "--yes") || hits != 0 {
		t.Errorf("unsafe method sent to production: %+v hits=%d", r, hits)
	}
	if r := Run(context.Background(), get, Options{}); !r.Passed() {
		t.Errorf("GET should go out: %+v", r)
	}
	if r := Run(context.Background(), post, Options{AllowProduction: true}); !r.Passed() || hits != 2 {
		t.Errorf("--yes: %+v hits=%d", r, hits)
	}
}

func TestRunBadFiles(t *testing.T) {
	root := t.TempDir()
	for name, content := range map[string]string{"broken.hit": `{not json`, "nourl.hit": `{"method":"GET","url":"  "}`} {
		p := write(t, root, name, content)
		if r := Run(context.Background(), p, Options{}); r.Err == nil || r.Response != nil {
			t.Errorf("%s: want error, got %+v", name, r)
		}
	}
	// A network failure is an error, not a panic.
	p := write(t, root, "down.hit", `{"method":"GET","url":"http://127.0.0.1:1/x"}`)
	if r := Run(context.Background(), p, Options{}); r.Err == nil {
		t.Error("closed port: want error")
	}
}

func TestRunCapture(t *testing.T) {
	loginOK := true
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/login":
			if !loginOK {
				w.WriteHeader(http.StatusUnauthorized)
				io.WriteString(w, `{"data":{"accessToken":"WRONG"}}`)
				return
			}
			http.SetCookie(w, &http.Cookie{Name: "sid", Value: "cookie-value-1"})
			w.Header().Set("X-Request-Id", "req-1234")
			io.WriteString(w, `{"data":{"accessToken":"tok-abcdef"}}`)
		case "/me":
			if r.Header.Get("Authorization") != "Bearer tok-abcdef" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			io.WriteString(w, `{"name":"Ada"}`)
		}
	}))
	defer srv.Close()

	root := t.TempDir()
	write(t, root, "hittable/env.json", `{"BASE":"`+srv.URL+`"}`)
	login := write(t, root, "hittable/auth/login.hit", `{"method":"POST","url":"<<BASE>>/login","capture":{"TOKEN":"$.data.accessToken","SID":"cookie:sid","RID":"header:X-Request-Id","NOPE":"$.missing"}}`)
	me := write(t, root, "hittable/users/me.hit", `{"method":"GET","url":"<<BASE>>/me","headers":{"Authorization":"Bearer <<TOKEN>>"}}`)

	if r := Run(context.Background(), me, Options{}); r.Passed() {
		t.Fatal("/me passed before login")
	}
	r := Run(context.Background(), login, Options{})
	if !reflect.DeepEqual(r.Captured, []string{"RID", "SID", "TOKEN"}) || len(r.CaptureWarnings) != 1 || !strings.HasPrefix(r.CaptureWarnings[0], "NOPE: ") {
		t.Fatalf("captured %v warnings %v", r.Captured, r.CaptureWarnings)
	}
	// The response that carried the token prints it redacted.
	if got := r.Redact(`{"accessToken":"tok-abcdef"}`); got != `{"accessToken":"«TOKEN»"}` {
		t.Errorf("token not redacted after capture: %s", got)
	}
	local, _ := os.ReadFile(filepath.Join(root, "hittable", "env.local.json"))
	if !strings.Contains(string(local), `"TOKEN": "tok-abcdef"`) || !strings.Contains(string(local), `"SID": "cookie-value-1"`) {
		t.Errorf("env.local.json = %s", local)
	}
	if gi, _ := os.ReadFile(filepath.Join(root, "hittable", ".gitignore")); !strings.Contains(string(gi), "env.local.json") {
		t.Errorf(".gitignore = %q", gi)
	}
	// The next request uses the captured token.
	if r := Run(context.Background(), me, Options{}); !r.Passed() {
		t.Fatalf("/me after login: %+v", r.Response)
	}
	// The .hit file itself is not touched by capture.
	if b, _ := os.ReadFile(login); strings.Contains(string(b), "tok-abcdef") {
		t.Error("token written into the .hit file")
	}
	// A failed login keeps the working token.
	loginOK = false
	if r := Run(context.Background(), login, Options{}); len(r.Captured) != 0 {
		t.Errorf("captured from a 401: %v", r.Captured)
	}
	if r := Run(context.Background(), me, Options{}); !r.Passed() {
		t.Error("token was replaced by a failed login")
	}
}

func TestRunCaptureWithoutEnv(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, `{"t":"value"}`) }))
	defer srv.Close()
	p := write(t, t.TempDir(), "loose.hit", `{"method":"GET","url":"`+srv.URL+`","capture":{"T":"$.t"}}`)
	r := Run(context.Background(), p, Options{})
	if len(r.Captured) != 0 || len(r.CaptureWarnings) != 1 || !strings.Contains(r.CaptureWarnings[0], "no hittable/env.json") {
		t.Errorf("captured %v warnings %v", r.Captured, r.CaptureWarnings)
	}
}
