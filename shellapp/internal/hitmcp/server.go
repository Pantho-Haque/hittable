package hitmcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/hittable/shellapp/internal/hitfile"
	"github.com/hittable/shellapp/internal/hitrun"
)

// Options configure a server.
type Options struct {
	Dir     string // where to look for hittable/ ("" = working directory)
	Version string
	// AllowProduction sends state-changing requests to a production env
	// without asking. Only the user sets it, by starting the server with
	// --allow-production; no tool argument can.
	AllowProduction bool
}

// Run serves MCP on stdin/stdout until the client closes stdin.
func Run(ctx context.Context, opt Options) error {
	s, err := NewServer(opt)
	if err != nil {
		return err
	}
	return s.Run(ctx, &mcp.StdioTransport{})
}

// NewServer builds the server with its six tools.
func NewServer(opt Options) (*mcp.Server, error) {
	dir := opt.Dir
	if dir == "" {
		dir = "."
	}
	root, err := findRoot(dir)
	if err != nil {
		return nil, err
	}
	h := &handlers{w: &workspace{root: root}, allowProduction: opt.AllowProduction}
	version := opt.Version
	if version == "" {
		version = "dev"
	}
	s := mcp.NewServer(&mcp.Implementation{Name: "hittable", Title: "Hittable", Version: version},
		&mcp.ServerOptions{Instructions: instructions(), Capabilities: &mcp.ServerCapabilities{}})

	yes, no := true, false
	readOnly := &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &no}
	write := &mcp.ToolAnnotations{IdempotentHint: true, DestructiveHint: &no, OpenWorldHint: &no}
	mcp.AddTool(s, tool("list_requests", readOnly), h.listRequests)
	mcp.AddTool(s, tool("get_request", readOnly), h.getRequest)
	mcp.AddTool(s, tool("get_environment", readOnly), h.getEnvironment)
	mcp.AddTool(s, tool("set_variables", write), h.setVariables)
	mcp.AddTool(s, tool("save_request", write), h.saveRequest)
	mcp.AddTool(s, tool("run_request", &mcp.ToolAnnotations{DestructiveHint: &yes, OpenWorldHint: &yes}), h.runRequest)
	return s, nil
}

func tool(name string, a *mcp.ToolAnnotations) *mcp.Tool {
	d := doc(name)
	ann := *a
	ann.Title = d.Title
	return &mcp.Tool{Name: d.Name, Title: d.Title, Description: d.Description, Annotations: &ann}
}

type handlers struct {
	w               *workspace
	allowProduction bool
}

// ---- list_requests

type listIn struct {
	Folder string `json:"folder,omitempty" jsonschema:"a folder under hittable/ to list, e.g. hittable/users; default all of hittable/"`
}

type requestSummary struct {
	Path       string `json:"path"`
	Method     string `json:"method,omitempty"`
	URL        string `json:"url,omitempty"`
	HasCapture bool   `json:"hasCapture"`
	Error      string `json:"error,omitempty" jsonschema:"why the file could not be read"`
}

type listOut struct {
	Requests          []requestSummary `json:"requests"`
	HittableDirExists bool             `json:"hittableDirExists"`
}

func (h *handlers) listRequests(_ context.Context, _ *mcp.CallToolRequest, in listIn) (*mcp.CallToolResult, listOut, error) {
	out := listOut{Requests: []requestSummary{}, HittableDirExists: h.w.hitDirExists()}
	dir, err := h.w.resolve(in.Folder)
	if err != nil {
		return nil, out, err
	}
	if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
		if !out.HittableDirExists {
			return nil, out, nil // nothing yet; save_request creates hittable/
		}
		return nil, out, fmt.Errorf("%s is not a folder", h.w.rel(dir))
	}
	files, err := hitrun.Collect([]string{dir})
	if err != nil {
		return nil, out, nil // no .hit files
	}
	for _, f := range files {
		if h.w.confine(f) != nil {
			continue
		}
		s := requestSummary{Path: h.w.rel(f)}
		if hf, err := readHit(f); err != nil {
			s.Error = err.Error()
		} else {
			s.Method, s.URL, s.HasCapture = methodOf(hf), hf.URL, len(hf.Capture) > 0
		}
		out.Requests = append(out.Requests, s)
	}
	return nil, out, nil
}

func readHit(path string) (*hitfile.HitFile, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	h, err := hitfile.Parse(data)
	if err != nil {
		return nil, fmt.Errorf("not valid .hit JSON: %w", err)
	}
	return h, nil
}

func methodOf(h *hitfile.HitFile) string {
	if m := strings.ToUpper(strings.TrimSpace(h.Method)); m != "" {
		return m
	}
	return "GET"
}

// ---- get_request

type pathIn struct {
	Path string `json:"path" jsonschema:"the .hit file, e.g. hittable/users/create.hit"`
}

type getOut struct {
	Path        string         `json:"path"`
	Request     map[string]any `json:"request" jsonschema:"the .hit file's JSON"`
	UnknownVars []string       `json:"unknownVars" jsonschema:"<<VAR>> names the environment does not define"`
}

func (h *handlers) getRequest(_ context.Context, _ *mcp.CallToolRequest, in pathIn) (*mcp.CallToolResult, getOut, error) {
	var out getOut
	full, err := h.hitPath(in.Path)
	if err != nil {
		return nil, out, err
	}
	hf, err := readHit(full)
	if err != nil {
		return nil, out, err
	}
	env, redact := h.envFor(full)
	// Redacted as text so a token in the saved response is hidden too.
	if err := json.Unmarshal([]byte(redact(string(hitfile.Marshal(hf)))), &out.Request); err != nil {
		return nil, out, err
	}
	out.Path = h.w.rel(full)
	out.UnknownVars = append([]string{}, hitfile.UnknownVars(hf, env)...)
	return nil, out, nil
}

// envFor is the layered environment a file is sent with, and the redactor
// for its secrets.
func (h *handlers) envFor(file string) (map[string]string, func(string) string) {
	envPath := hitfile.FindEnv(filepath.Dir(file))
	if envPath == "" {
		return map[string]string{}, func(s string) string { return s }
	}
	return hitfile.LoadEnv(envPath), hitrun.Redactor(envPath)
}

// hitPath resolves a path that must name a .hit file.
func (h *handlers) hitPath(p string) (string, error) {
	full, err := h.w.resolve(p)
	if err != nil {
		return "", err
	}
	if !strings.EqualFold(filepath.Ext(full), ".hit") {
		return "", fmt.Errorf("%s: not a .hit file", p)
	}
	return full, nil
}

// ---- get_environment

type envOut struct {
	EnvFile           string            `json:"envFile"`
	Env               map[string]string `json:"env" jsonschema:"env.json: keys and values"`
	LocalKeys         []string          `json:"localKeys" jsonschema:"env.local.json keys; their values are secret and override env.json"`
	Production        bool              `json:"production" jsonschema:"HITTABLE_PRODUCTION is set: state-changing requests need the user's approval"`
	HittableDirExists bool              `json:"hittableDirExists"`
}

func (h *handlers) getEnvironment(_ context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, envOut, error) {
	p := h.w.envPath()
	out := envOut{EnvFile: h.w.rel(p), Env: map[string]string{}, LocalKeys: []string{}, HittableDirExists: h.w.hitDirExists()}
	if data, err := os.ReadFile(p); err == nil {
		if err := json.Unmarshal(data, &out.Env); err != nil || out.Env == nil {
			return nil, out, fmt.Errorf("%s is not a flat JSON object of strings", out.EnvFile)
		}
	}
	for k := range hitfile.LocalEnv(p) {
		out.LocalKeys = append(out.LocalKeys, k)
	}
	sort.Strings(out.LocalKeys)
	out.Production = hitfile.NeedsConfirmation("POST", hitfile.LoadEnv(p))
	return nil, out, nil
}

// ---- set_variables

type setIn struct {
	Vars map[string]string `json:"vars" jsonschema:"variables to set in hittable/env.json, e.g. {\"BASE_URL\": \"http://localhost:3000\"}"`
}

type setOut struct {
	EnvFile string   `json:"envFile"`
	Written []string `json:"written"`
	Notes   []string `json:"notes,omitempty"`
}

func (h *handlers) setVariables(_ context.Context, _ *mcp.CallToolRequest, in setIn) (*mcp.CallToolResult, setOut, error) {
	p := h.w.envPath()
	out := setOut{EnvFile: h.w.rel(p), Written: []string{}}
	if len(in.Vars) == 0 {
		return nil, out, errors.New("vars is empty")
	}
	for k := range in.Vars {
		if err := checkVarName(k); err != nil {
			return nil, out, err
		}
	}
	if err := h.w.confine(p); err != nil {
		return nil, out, err
	}
	if err := os.MkdirAll(h.w.hitDir(), 0o755); err != nil {
		return nil, out, err
	}
	cur, err := os.ReadFile(p)
	if err != nil && !os.IsNotExist(err) {
		return nil, out, err
	}
	data, err := hitfile.MergeEnvJSON(cur, in.Vars)
	if err != nil {
		return nil, out, fmt.Errorf("%s is not a flat JSON object, so nothing was written", out.EnvFile)
	}
	if err := hitfile.EnsureLocalEnvIgnored(h.w.hitDir()); err != nil {
		return nil, out, err
	}
	if err := os.WriteFile(p, data, 0o644); err != nil {
		return nil, out, err
	}
	local := hitfile.LocalEnv(p)
	for k := range in.Vars {
		out.Written = append(out.Written, k)
		if _, ok := local[k]; ok {
			out.Notes = append(out.Notes, k+" is also in env.local.json, whose value wins when sending")
		}
	}
	sort.Strings(out.Written)
	sort.Strings(out.Notes)
	return nil, out, nil
}

func checkVarName(k string) error {
	switch {
	case strings.TrimSpace(k) == "" || strings.ContainsFunc(k, func(r rune) bool { return r == '<' || r == '>' || unicode.IsSpace(r) }):
		return fmt.Errorf("%q is not a usable variable name", k)
	case k == hitfile.ProductionVar:
		return fmt.Errorf("%s can only be changed by the user", hitfile.ProductionVar)
	}
	return nil
}

// ---- save_request

type saveIn struct {
	Path    string            `json:"path" jsonschema:"the .hit file to write, e.g. hittable/users/create.hit"`
	Method  string            `json:"method" jsonschema:"GET, POST, PUT, PATCH, DELETE, HEAD or OPTIONS"`
	URL     string            `json:"url" jsonschema:"the URL, usually starting with <<BASE_URL>>"`
	Headers map[string]string `json:"headers,omitempty" jsonschema:"request headers; replaces the file's headers"`
	Params  map[string]string `json:"params,omitempty" jsonschema:"query parameters; replaces the file's params"`
	Body    *string           `json:"body,omitempty" jsonschema:"the body as a string (JSON goes in as text)"`
	Capture map[string]string `json:"capture,omitempty" jsonschema:"variable -> $.json.path, header:Name or cookie:name, saved to env.local.json after a 2xx response"`
}

type saveOut struct {
	Path    string `json:"path"`
	Created bool   `json:"created"`
}

var methods = map[string]bool{"GET": true, "POST": true, "PUT": true, "PATCH": true, "DELETE": true, "HEAD": true, "OPTIONS": true}

var templateRe = regexp.MustCompile(`<<[^<>]*>>`)

func (h *handlers) saveRequest(_ context.Context, _ *mcp.CallToolRequest, in saveIn) (*mcp.CallToolResult, saveOut, error) {
	var out saveOut
	p := strings.TrimSpace(in.Path)
	if filepath.Ext(p) == "" {
		p += ".hit"
	}
	full, err := h.hitPath(p)
	if err != nil {
		return nil, out, err
	}
	method := strings.ToUpper(strings.TrimSpace(in.Method))
	if !methods[method] {
		return nil, out, fmt.Errorf("method %q: want GET, POST, PUT, PATCH, DELETE, HEAD or OPTIONS", in.Method)
	}
	if strings.TrimSpace(in.URL) == "" {
		return nil, out, errors.New("url is empty")
	}

	hf := &hitfile.HitFile{Headers: map[string]string{}, Params: map[string]string{}}
	if _, err := os.Stat(full); err == nil {
		if hf, err = readHit(full); err != nil {
			return nil, out, fmt.Errorf("%s exists but %v; fix or delete it first", h.w.rel(full), err)
		}
	} else {
		out.Created = true
	}
	hf.Method, hf.URL = method, strings.TrimSpace(in.URL)
	if in.Headers != nil {
		hf.Headers = in.Headers
	}
	if in.Params != nil {
		hf.Params = in.Params
	}
	if in.Body != nil {
		hf.Body = *in.Body
	}
	if in.Capture != nil {
		hf.Capture = in.Capture
	}
	if err := validate(hf); err != nil {
		return nil, out, err
	}
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		return nil, out, err
	}
	if err := os.WriteFile(full, hitfile.Marshal(hf), 0o644); err != nil {
		return nil, out, err
	}
	out.Path = h.w.rel(full)
	return nil, out, nil
}

func validate(hf *hitfile.HitFile) error {
	ct := hitfile.ContentType(hf.Headers)
	body := strings.TrimSpace(hf.Body)
	if body != "" && strings.Contains(strings.ToLower(ct), "json") && !strings.HasPrefix(body, "@") {
		// <<VAR>> may stand for a number or object, so check with a stand-in.
		if !json.Valid([]byte(templateRe.ReplaceAllString(body, "0"))) {
			return errors.New("body is not valid JSON but Content-Type says JSON")
		}
	}
	if _, err := hitfile.ParseFileRefs(hf.Body, ct); err != nil {
		return fmt.Errorf("body: %w", err)
	}
	for name, src := range hf.Capture {
		if err := checkVarName(name); err != nil {
			return fmt.Errorf("capture: %w", err)
		}
		l := strings.ToLower(strings.TrimSpace(src))
		if !strings.HasPrefix(l, "$") && !strings.HasPrefix(l, "header:") && !strings.HasPrefix(l, "cookie:") {
			return fmt.Errorf("capture %s: %q is not a $.path, header:Name or cookie:name", name, src)
		}
	}
	return nil
}

// ---- run_request

type runIn struct {
	Path         string            `json:"path" jsonschema:"a .hit file, a folder (every .hit under it in path order) or a pattern like hittable/users/*.hit"`
	Vars         map[string]string `json:"vars,omitempty" jsonschema:"variables for this run only, over env.json and env.local.json"`
	MaxBodyBytes int               `json:"max_body_bytes,omitempty" jsonschema:"cut each response body at this many bytes (default 16000)"`
	SaveResponse bool              `json:"save_response,omitempty" jsonschema:"write each response into its .hit file, as the app's send does"`
}

type runSummary struct {
	Total      int   `json:"total"`
	Passed     int   `json:"passed"`
	Failed     int   `json:"failed"`
	Skipped    int   `json:"skipped" jsonschema:"not sent because the call was cancelled"`
	DurationMs int64 `json:"durationMs"`
}

type runOut struct {
	Results []map[string]any `json:"results" jsonschema:"one per request: path, method, url, ok, status, durationMs, sizeBytes, headers, body, bodyTruncated, unknownVars, captured, captureWarnings, error"`
	Summary runSummary       `json:"summary"`
}

func (h *handlers) runRequest(ctx context.Context, req *mcp.CallToolRequest, in runIn) (*mcp.CallToolResult, runOut, error) {
	out := runOut{Results: []map[string]any{}}
	for k := range in.Vars {
		if err := checkVarName(k); err != nil {
			return nil, out, fmt.Errorf("vars: %w", err)
		}
	}
	target, err := h.w.resolve(in.Path)
	if err != nil {
		return nil, out, err
	}
	files, err := hitrun.Collect([]string{target})
	if err != nil {
		return nil, out, errors.New(strings.ReplaceAll(err.Error(), h.w.root+string(filepath.Separator), ""))
	}
	for _, f := range files {
		if err := h.w.confine(f); err != nil {
			return nil, out, fmt.Errorf("%s: %w", h.w.rel(f), err)
		}
	}
	maxBody := in.MaxBodyBytes
	if maxBody <= 0 {
		maxBody = 16000
	}
	confirm, ask := h.productionGate(req, files, in.Vars)
	if ask != nil {
		return ask, out, nil
	}
	opt := hitrun.Options{Vars: in.Vars, AllowProduction: h.allowProduction, Save: in.SaveResponse,
		ConfineDir: h.w.root, Confirm: confirm}

	start := time.Now()
	out.Summary.Total = len(files)
	for _, f := range files {
		if ctx.Err() != nil {
			break
		}
		res := hitrun.Run(ctx, f, opt)
		res.Path = h.w.rel(f)
		if res.Passed() {
			out.Summary.Passed++
		} else {
			out.Summary.Failed++
		}
		m := res.JSON(maxBody)
		delete(m, "type")
		out.Results = append(out.Results, m)
	}
	out.Summary.Skipped = out.Summary.Total - out.Summary.Passed - out.Summary.Failed
	out.Summary.DurationMs = time.Since(start).Milliseconds()
	return nil, out, nil
}

// productionGate decides the run's state-changing requests to production
// environments before anything is sent, so a retried call never sends a
// request twice. It returns the Confirm hook for hitrun, or an input-required
// result that asks the user (MCP multi round-trip; the SDK turns it into an
// elicitation request for older clients). Without elicitation there is no one
// to ask and they are refused; only the user can start the server with
// --allow-production.
func (h *handlers) productionGate(req *mcp.CallToolRequest, files []string, vars map[string]string) (func(context.Context, string, string) error, *mcp.CallToolResult) {
	if h.allowProduction {
		return nil, nil
	}
	var guarded []string
	for _, f := range files {
		hf, err := readHit(f)
		if err != nil {
			continue
		}
		env, redact := h.envFor(f)
		for k, v := range vars {
			env[k] = v
		}
		if m := methodOf(hf); hitfile.NeedsConfirmation(m, env) {
			guarded = append(guarded, fmt.Sprintf("%s %s (%s)", m, redact(hitfile.Resolve(hf, env).FullURL()), h.w.rel(f)))
		}
	}
	if len(guarded) == 0 {
		return nil, nil
	}
	refuse := func(why string) func(context.Context, string, string) error {
		return func(_ context.Context, method, _ string) error {
			return fmt.Errorf("production environment (%s=true): %s %s was not sent", hitfile.ProductionVar, why, method)
		}
	}
	if req == nil || req.Params == nil {
		return refuse("no one could be asked, so"), nil
	}
	if r, ok := req.Params.InputResponses[confirmID].(*mcp.ElicitResult); ok {
		if r.Action == "accept" {
			return func(context.Context, string, string) error { return nil }, nil
		}
		return refuse("the user did not approve it, so"), nil
	}
	caps := req.ClientCapabilities()
	if caps == nil || caps.Elicitation == nil || (caps.Elicitation.Form == nil && caps.Elicitation.URL != nil) {
		return refuse("this client cannot ask the user and the server was not started with --allow-production, so"), nil
	}
	return nil, &mcp.CallToolResult{InputRequests: mcp.InputRequestMap{confirmID: &mcp.ElicitParams{
		Message: "These requests go to an environment marked HITTABLE_PRODUCTION:\n  " +
			strings.Join(guarded, "\n  ") + "\nSend them?",
		RequestedSchema: map[string]any{"type": "object", "properties": map[string]any{}},
	}}}
}

const confirmID = "hittable_production"
