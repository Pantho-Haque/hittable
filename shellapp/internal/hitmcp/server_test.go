package hitmcp

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const secret = "s3cr3t-token-value"

// api is a backend: /login returns a token, /me needs it, /echo echoes the
// request body, /big returns 50 KB.
func api(t *testing.T) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/login":
			io.WriteString(w, `{"token":"`+secret+`"}`)
		case "/me":
			if r.Header.Get("Authorization") != "Bearer "+secret {
				w.WriteHeader(401)
				io.WriteString(w, `{"error":"no token"}`)
				return
			}
			io.WriteString(w, `{"name":"Ada","token":"`+secret+`"}`)
		case "/echo":
			b, _ := io.ReadAll(r.Body)
			w.Write(b)
		case "/big":
			io.WriteString(w, `"`+strings.Repeat("x", 50000)+`"`)
		default:
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// project makes a project with hittable/env.json pointing at srv.
func project(t *testing.T, srv *httptest.Server) string {
	root := t.TempDir()
	write(t, filepath.Join(root, "hittable", "env.json"), `{"BASE_URL": "`+srv.URL+`"}`)
	return root
}

type session struct {
	t  *testing.T
	cs *mcp.ClientSession
	// every tool result, to check no secret ever left the server
	seen []string
}

func connect(t *testing.T, opt Options, copt *mcp.ClientOptions) *session {
	t.Helper()
	s, err := NewServer(opt)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	st, ct := mcp.NewInMemoryTransports()
	if _, err := s.Connect(ctx, st, nil); err != nil {
		t.Fatal(err)
	}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, copt).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cs.Close() })
	return &session{t: t, cs: cs}
}

// call returns the structured result, or the error text for a tool error.
func (s *session) call(name string, args map[string]any) (map[string]any, string) {
	s.t.Helper()
	res, err := s.cs.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		s.t.Fatalf("%s: %v", name, err)
	}
	raw, _ := json.Marshal(res)
	s.seen = append(s.seen, string(raw))
	if res.IsError {
		return nil, res.Content[0].(*mcp.TextContent).Text
	}
	var out map[string]any
	b, _ := json.Marshal(res.StructuredContent)
	if err := json.Unmarshal(b, &out); err != nil {
		s.t.Fatal(err)
	}
	return out, ""
}

func (s *session) ok(name string, args map[string]any) map[string]any {
	s.t.Helper()
	out, errText := s.call(name, args)
	if errText != "" {
		s.t.Fatalf("%s: %s", name, errText)
	}
	return out
}

func (s *session) fails(name string, args map[string]any, want string) {
	s.t.Helper()
	_, errText := s.call(name, args)
	if !strings.Contains(errText, want) {
		s.t.Fatalf("%s: error %q, want it to contain %q", name, errText, want)
	}
}

func (s *session) noSecrets() {
	s.t.Helper()
	for _, r := range s.seen {
		if strings.Contains(r, secret) {
			s.t.Fatalf("a tool result carried the secret: %s", r)
		}
	}
}

func TestHandshake(t *testing.T) {
	s := connect(t, Options{Dir: t.TempDir(), Version: "v9"}, nil)
	init := s.cs.InitializeResult()
	if init.ServerInfo.Name != "hittable" || init.ServerInfo.Version != "v9" {
		t.Errorf("server info %+v", init.ServerInfo)
	}
	res, err := s.cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var got, want []string
	for _, tl := range res.Tools {
		got = append(got, tl.Name)
		if tl.Description != doc(tl.Name).Description || tl.InputSchema == nil || tl.OutputSchema == nil {
			t.Errorf("%s: description or schemas missing", tl.Name)
		}
		readOnly := strings.HasPrefix(tl.Name, "list_") || strings.HasPrefix(tl.Name, "get_")
		if tl.Annotations.ReadOnlyHint != readOnly {
			t.Errorf("%s: readOnlyHint %v", tl.Name, tl.Annotations.ReadOnlyHint)
		}
	}
	for _, d := range Tools {
		want = append(want, d.Name)
		if !strings.Contains(init.Instructions, d.Name+"(") {
			t.Errorf("instructions do not name %s", d.Name)
		}
		if !strings.Contains(ToolsHelp(), d.Name) {
			t.Errorf("help does not name %s", d.Name)
		}
	}
	sort.Strings(got)
	sort.Strings(want)
	if !reflect.DeepEqual(got, want) {
		t.Errorf("tools/list %v, want %v", got, want)
	}
	run := map[string]bool{}
	for _, tl := range res.Tools {
		if tl.Name == "run_request" {
			run["destructive"] = tl.Annotations.DestructiveHint != nil && *tl.Annotations.DestructiveHint
			run["openWorld"] = tl.Annotations.OpenWorldHint != nil && *tl.Annotations.OpenWorldHint
		}
	}
	if !run["destructive"] || !run["openWorld"] {
		t.Errorf("run_request annotations %v", run)
	}
}

// The workflow the server is for: set the base URL, save a login with a
// capture rule and a request that needs the token, run the folder.
func TestBuildAndRunCollection(t *testing.T) {
	srv := api(t)
	root := t.TempDir()
	s := connect(t, Options{Dir: root}, nil)

	env := s.ok("get_environment", nil)
	if env["hittableDirExists"] != false {
		t.Fatalf("env %v", env)
	}
	if out := s.ok("list_requests", nil); len(out["requests"].([]any)) != 0 {
		t.Fatalf("list on empty project %v", out)
	}
	s.ok("set_variables", map[string]any{"vars": map[string]string{"BASE_URL": srv.URL}})
	if b, _ := os.ReadFile(filepath.Join(root, "hittable", ".gitignore")); !strings.Contains(string(b), "env.local.json") {
		t.Errorf(".gitignore = %q", b)
	}
	out := s.ok("save_request", map[string]any{"path": "hittable/auth/1-login.hit", "method": "post", "url": "<<BASE_URL>>/login",
		"headers": map[string]string{"Content-Type": "application/json"}, "body": `{"user":"ada"}`,
		"capture": map[string]string{"TOKEN": "$.token"}})
	if out["created"] != true || out["path"] != "hittable/auth/1-login.hit" {
		t.Fatalf("save %v", out)
	}
	s.ok("save_request", map[string]any{"path": "auth/2-me", "method": "GET", "url": "<<BASE_URL>>/me",
		"headers": map[string]string{"Authorization": "Bearer <<TOKEN>>"}})

	list := s.ok("list_requests", map[string]any{"folder": "hittable/auth"})["requests"].([]any)
	if len(list) != 2 || list[0].(map[string]any)["hasCapture"] != true || list[1].(map[string]any)["path"] != "hittable/auth/2-me.hit" {
		t.Fatalf("list %v", list)
	}
	if got := s.ok("get_request", map[string]any{"path": "hittable/auth/2-me.hit"}); !reflect.DeepEqual(got["unknownVars"], []any{"TOKEN"}) {
		t.Fatalf("get before login %v", got)
	}

	run := s.ok("run_request", map[string]any{"path": "hittable/auth"})
	sum := run["summary"].(map[string]any)
	if sum["passed"] != 2.0 || sum["failed"] != 0.0 {
		t.Fatalf("run %v", run)
	}
	results := run["results"].([]any)
	login, me := results[0].(map[string]any), results[1].(map[string]any)
	if !reflect.DeepEqual(login["captured"], []any{"TOKEN"}) {
		t.Errorf("login %v", login)
	}
	if body := me["body"].(map[string]any); body["name"] != "Ada" || body["token"] != "«TOKEN»" {
		t.Errorf("me body %v", body)
	}
	env = s.ok("get_environment", nil)
	if !reflect.DeepEqual(env["localKeys"], []any{"TOKEN"}) || env["env"].(map[string]any)["BASE_URL"] != srv.URL {
		t.Errorf("env after run %v", env)
	}

	// save_response writes the response; get_request shows it redacted.
	s.ok("run_request", map[string]any{"path": "hittable/auth/2-me.hit", "save_response": true})
	got := s.ok("get_request", map[string]any{"path": "hittable/auth/2-me.hit"})
	if got["request"].(map[string]any)["response"].(map[string]any)["data"].(map[string]any)["token"] != "«TOKEN»" {
		t.Errorf("saved response %v", got)
	}
	if b, _ := os.ReadFile(filepath.Join(root, "hittable/auth/2-me.hit")); !strings.Contains(string(b), secret) {
		t.Error("the file itself should hold the real response")
	}
	s.noSecrets()
}

func TestSaveRequestMergesAndValidates(t *testing.T) {
	srv := api(t)
	root := project(t, srv)
	file := filepath.Join(root, "hittable", "a.hit")
	write(t, file, `{"method":"GET","url":"x","headers":{"A":"1"},"params":{},"body":"","response":{"data":1,"status":200,"statusText":"OK","ok":true,"headers":{},"cookies":{},"durationMs":1,"sizeBytes":1},"zExtra":true}`)
	s := connect(t, Options{Dir: root}, nil)

	out := s.ok("save_request", map[string]any{"path": "hittable/a.hit", "method": "PUT", "url": "<<BASE_URL>>/echo",
		"body": `{"id": <<ID>>, "name": "<<NAME>>"}`, "headers": map[string]string{"Content-Type": "application/json"}})
	if out["created"] != false {
		t.Errorf("created %v", out)
	}
	b, _ := os.ReadFile(file)
	for _, want := range []string{`"method": "PUT"`, `"status": 200`, `"zExtra": true`, `<<ID>>`} {
		if !strings.Contains(string(b), want) {
			t.Errorf("file lost %s:\n%s", want, b)
		}
	}
	if strings.Contains(string(b), `"A": "1"`) {
		t.Errorf("headers were not replaced:\n%s", b)
	}

	s.fails("save_request", map[string]any{"path": "b.hit", "method": "FETCH", "url": "x"}, "method")
	s.fails("save_request", map[string]any{"path": "b.hit", "method": "GET", "url": " "}, "url is empty")
	s.fails("save_request", map[string]any{"path": "b.hit", "method": "POST", "url": "x",
		"headers": map[string]string{"content-type": "application/json"}, "body": `{"a":`}, "not valid JSON")
	s.fails("save_request", map[string]any{"path": "b.hit", "method": "GET", "url": "x",
		"capture": map[string]string{"HITTABLE_PRODUCTION": "$.a"}}, "only be changed by the user")
	s.fails("save_request", map[string]any{"path": "b.hit", "method": "GET", "url": "x",
		"capture": map[string]string{"T": "token"}}, "not a $.path")
	s.fails("save_request", map[string]any{"path": "hittable/env.json", "method": "GET", "url": "x"}, "not a .hit file")
	write(t, filepath.Join(root, "hittable", "broken.hit"), "{")
	s.fails("save_request", map[string]any{"path": "broken.hit", "method": "GET", "url": "x"}, "fix or delete it first")
}

func TestRunTruncatesAndReportsFailures(t *testing.T) {
	srv := api(t)
	root := project(t, srv)
	write(t, filepath.Join(root, "hittable", "big.hit"), `{"method":"GET","url":"<<BASE_URL>>/big"}`)
	write(t, filepath.Join(root, "hittable", "nope.hit"), `{"method":"GET","url":"<<BASE_URL>>/nope?x=<<MISSING>>"}`)
	s := connect(t, Options{Dir: root}, nil)

	run := s.ok("run_request", map[string]any{"path": "hittable/*.hit", "max_body_bytes": 100})
	big, nope := run["results"].([]any)[0].(map[string]any), run["results"].([]any)[1].(map[string]any)
	if big["bodyTruncated"] != true || len(big["body"].(string)) != 100 {
		t.Errorf("big %v", big["bodyTruncated"])
	}
	if nope["ok"] != false || nope["status"] != 404.0 || !reflect.DeepEqual(nope["unknownVars"], []any{"MISSING"}) {
		t.Errorf("nope %v", nope)
	}
	if sum := run["summary"].(map[string]any); sum["passed"] != 1.0 || sum["failed"] != 1.0 {
		t.Errorf("summary %v", sum)
	}
	// vars override for one run.
	run = s.ok("run_request", map[string]any{"path": "nope.hit", "vars": map[string]string{"BASE_URL": srv.URL + "/x"}})
	if u := run["results"].([]any)[0].(map[string]any)["url"].(string); !strings.Contains(u, "/x/nope") {
		t.Errorf("vars not applied: %s", u)
	}
	s.fails("run_request", map[string]any{"path": "hittable/empty"}, "no such file")
}

func TestPathsAreConfined(t *testing.T) {
	srv := api(t)
	root := project(t, srv)
	outside := t.TempDir()
	write(t, filepath.Join(outside, "x.hit"), `{"method":"GET","url":"<<BASE_URL>>/me"}`)
	if err := os.Symlink(outside, filepath.Join(root, "hittable", "link")); err != nil {
		t.Skip("no symlinks:", err)
	}
	s := connect(t, Options{Dir: root}, nil)

	for _, p := range []string{"../x.hit", "hittable/../../x.hit", outside + "/x.hit", "~/x.hit", "hittable/link/x.hit"} {
		s.fails("get_request", map[string]any{"path": p}, "")
		_, e := s.call("get_request", map[string]any{"path": p})
		if !strings.Contains(e, "outside") && !strings.Contains(e, "relative to the project") {
			t.Errorf("get_request %s: %q", p, e)
		}
		if _, e := s.call("save_request", map[string]any{"path": p, "method": "GET", "url": "x"}); e == "" {
			t.Errorf("save_request %s was allowed", p)
		}
		if _, e := s.call("run_request", map[string]any{"path": p}); e == "" {
			t.Errorf("run_request %s was allowed", p)
		}
	}
	// A folder run that would walk into the symlinked file is refused too.
	if err := os.Symlink(filepath.Join(outside, "x.hit"), filepath.Join(root, "hittable", "y.hit")); err != nil {
		t.Fatal(err)
	}
	s.fails("run_request", map[string]any{"path": "hittable"}, "outside")
	if l := s.ok("list_requests", nil)["requests"].([]any); len(l) != 0 {
		t.Errorf("listed files outside: %v", l)
	}
	if _, err := os.Stat(filepath.Join(outside, "x.hit")); err != nil {
		t.Fatal(err)
	}
}

// A .hit file (written by anyone, or a prompt injection) cannot upload a
// file from outside the project.
func TestUploadsAreConfined(t *testing.T) {
	srv := api(t)
	root := project(t, srv)
	outside := filepath.Join(t.TempDir(), "id_rsa")
	write(t, outside, "PRIVATE KEY")
	write(t, filepath.Join(root, "inside.txt"), "hello")
	write(t, filepath.Join(root, "hittable", "out.hit"), `{"method":"POST","url":"<<BASE_URL>>/echo","body":"@`+outside+`"}`)
	write(t, filepath.Join(root, "hittable", "up.hit"), `{"method":"POST","url":"<<BASE_URL>>/echo","body":"@../../x/../inside.txt"}`)
	write(t, filepath.Join(root, "hittable", "in.hit"), `{"method":"POST","url":"<<BASE_URL>>/echo","body":"@../inside.txt"}`)
	s := connect(t, Options{Dir: root}, nil)

	for _, f := range []string{"out.hit", "up.hit"} {
		r := s.ok("run_request", map[string]any{"path": f})["results"].([]any)[0].(map[string]any)
		if !strings.Contains(r["error"].(string), "outside") || r["status"] != nil {
			t.Errorf("%s: %v", f, r)
		}
	}
	r := s.ok("run_request", map[string]any{"path": "in.hit"})["results"].([]any)[0].(map[string]any)
	if r["body"] != "hello" {
		t.Errorf("in.hit: %v", r)
	}
}

func TestSecretsAndProductionVarStayWithTheUser(t *testing.T) {
	srv := api(t)
	root := project(t, srv)
	write(t, filepath.Join(root, "hittable", "env.local.json"), `{"TOKEN": "`+secret+`"}`)
	write(t, filepath.Join(root, "hittable", "me.hit"), `{"method":"GET","url":"<<BASE_URL>>/me","headers":{"Authorization":"Bearer <<TOKEN>>"},"body":"`+secret+`"}`)
	s := connect(t, Options{Dir: root}, nil)

	s.ok("get_environment", nil)
	s.ok("get_request", map[string]any{"path": "me.hit"})
	s.ok("list_requests", nil)
	s.ok("run_request", map[string]any{"path": "me.hit"})
	s.noSecrets()

	s.fails("set_variables", map[string]any{"vars": map[string]string{"HITTABLE_PRODUCTION": "false"}}, "only be changed by the user")
	s.fails("run_request", map[string]any{"path": "me.hit", "vars": map[string]string{"HITTABLE_PRODUCTION": "false"}}, "only be changed by the user")
	out := s.ok("set_variables", map[string]any{"vars": map[string]string{"TOKEN": "x"}})
	if len(out["notes"].([]any)) != 1 {
		t.Errorf("no note that env.local.json wins: %v", out)
	}
	if b, _ := os.ReadFile(filepath.Join(root, "hittable", "env.local.json")); !strings.Contains(string(b), secret) {
		t.Error("env.local.json was changed")
	}
}

func TestProductionGuard(t *testing.T) {
	srv := api(t)
	root := project(t, srv)
	write(t, filepath.Join(root, "hittable", "env.json"), `{"BASE_URL": "`+srv.URL+`", "HITTABLE_PRODUCTION": "true"}`)
	write(t, filepath.Join(root, "hittable", "a-get.hit"), `{"method":"GET","url":"<<BASE_URL>>/login"}`)
	write(t, filepath.Join(root, "hittable", "b-post.hit"), `{"method":"POST","url":"<<BASE_URL>>/echo","body":"hi"}`)

	statuses := func(s *session) []any {
		var out []any
		for _, r := range s.ok("run_request", map[string]any{"path": "hittable"})["results"].([]any) {
			out = append(out, r.(map[string]any)["ok"])
		}
		return out
	}

	t.Run("no elicitation: refused", func(t *testing.T) {
		s := connect(t, Options{Dir: root}, nil)
		if env := s.ok("get_environment", nil); env["production"] != true {
			t.Errorf("env %v", env)
		}
		r := s.ok("run_request", map[string]any{"path": "b-post.hit"})["results"].([]any)[0].(map[string]any)
		if !strings.Contains(r["error"].(string), "--allow-production") {
			t.Errorf("%v", r)
		}
		if got := statuses(s); !reflect.DeepEqual(got, []any{true, false}) {
			t.Errorf("GET should still go: %v", got)
		}
	})

	asked := 0
	elicit := func(action string) *mcp.ClientOptions {
		return &mcp.ClientOptions{ElicitationHandler: func(_ context.Context, r *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
			asked++
			if !strings.Contains(r.Params.Message, "POST") || !strings.Contains(r.Params.Message, "b-post.hit") {
				t.Errorf("message %q", r.Params.Message)
			}
			return &mcp.ElicitResult{Action: action}, nil
		}}
	}
	t.Run("user declines", func(t *testing.T) {
		asked = 0
		s := connect(t, Options{Dir: root}, elicit("decline"))
		if got := statuses(s); !reflect.DeepEqual(got, []any{true, false}) || asked != 1 {
			t.Errorf("%v, asked %d", got, asked)
		}
	})
	t.Run("user approves, asked once per run", func(t *testing.T) {
		asked = 0
		s := connect(t, Options{Dir: root}, elicit("accept"))
		if got := statuses(s); !reflect.DeepEqual(got, []any{true, true}) || asked != 1 {
			t.Errorf("%v, asked %d", got, asked)
		}
	})
	t.Run("--allow-production", func(t *testing.T) {
		asked = 0
		s := connect(t, Options{Dir: root, AllowProduction: true}, elicit("decline"))
		if got := statuses(s); !reflect.DeepEqual(got, []any{true, true}) || asked != 0 {
			t.Errorf("%v, asked %d", got, asked)
		}
	})
}

func TestFindRoot(t *testing.T) {
	root := t.TempDir()
	deep := filepath.Join(root, "src", "api")
	write(t, filepath.Join(root, "hittable", "env.json"), `{}`)
	if err := os.MkdirAll(deep, 0o755); err != nil {
		t.Fatal(err)
	}
	real, _ := filepath.EvalSymlinks(root)
	for _, start := range []string{root, deep, filepath.Join(root, "hittable")} {
		if got, err := findRoot(start); err != nil || got != real {
			t.Errorf("findRoot(%s) = %s, %v; want %s", start, got, err, real)
		}
	}
	bare := t.TempDir()
	realBare, _ := filepath.EvalSymlinks(bare)
	if got, _ := findRoot(bare); got != realBare {
		t.Errorf("no hittable/: got %s, want the start folder", got)
	}
}
