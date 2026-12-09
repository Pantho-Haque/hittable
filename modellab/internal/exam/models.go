// Package eval scores a local model on the three jobs hittable gives it —
// commit messages, inline code completion, and .hit help — using the app's own
// prompt builders (internal/commitmsg, internal/codecomplete,
// internal/reqassist), so a score is a measure of what users would get.
//
// Maintainer tooling: nothing here is part of the shipped binary.
package exam

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/hittable/modellab/internal/labhome"
	"github.com/hittable/modellab/internal/llm"
	"github.com/hittable/modellab/internal/runner"
)

// Model is one candidate in models.json.
type Model struct {
	Name     string `json:"name"`
	Role     string `json:"role"` // "current" (what the app ships), "base", "candidate", "reference"
	Label    string `json:"label"`
	Repo     string `json:"repo"`     // Hugging Face repo
	Revision string `json:"revision"` // pinned commit, never "main"
	File     string `json:"file"`
	Bytes    int64  `json:"bytes"`
	SHA256   string `json:"sha256"`
	License  string `json:"license"`
	Notes    string `json:"notes,omitempty"`
}

// URL is the pinned download address.
func (m Model) URL() string {
	return "https://huggingface.co/" + m.Repo + "/resolve/" + m.Revision + "/" + m.File
}

// Registry is models.json.
type Registry struct {
	Models []Model `json:"models"`
}

// LoadRegistry reads models.json.
func LoadRegistry(path string) (Registry, error) {
	var r Registry
	b, err := os.ReadFile(path)
	if err != nil {
		return r, err
	}
	if err := json.Unmarshal(b, &r); err != nil {
		return r, fmt.Errorf("%s: %w", path, err)
	}
	return r, nil
}

// Find looks a model up by name.
func (r Registry) Find(name string) (Model, bool) {
	for _, m := range r.Models {
		if m.Name == name {
			return m, true
		}
	}
	return Model{}, false
}

// Heuristic is the pseudo-model with no LLM at all: the commit draft the app
// shows when no model is installed. It is the floor every model must clear.
const Heuristic = "heuristic"

// CacheDir is where modellab keeps downloaded candidates, apart from the
// app's own pinned model.
func CacheDir() string { return labhome.Models() }

// Resolve turns a name from models.json, or a path to a .gguf, into a file on
// disk, downloading (and SHA-256 checking) a registry model on first use. The
// "current" model is the app's installed one when present, so it is not
// downloaded twice.
func Resolve(ctx context.Context, reg Registry, nameOrPath string, p runner.Progress) (string, Model, error) {
	if strings.HasSuffix(nameOrPath, ".gguf") {
		if _, err := os.Stat(nameOrPath); err != nil {
			return "", Model{}, err
		}
		abs, _ := filepath.Abs(nameOrPath)
		return abs, Model{Name: strings.TrimSuffix(filepath.Base(abs), ".gguf"), File: filepath.Base(abs), Role: "local"}, nil
	}
	m, ok := reg.Find(nameOrPath)
	if !ok {
		return "", Model{}, fmt.Errorf("no model %q in models.json (or pass a .gguf path)", nameOrPath)
	}
	if m.File == runner.ModelFileName {
		if fi, err := os.Stat(labhome.Model(m.File)); err == nil && fi.Size() == m.Bytes {
			return labhome.Model(m.File), m, nil
		}
	}
	dst := filepath.Join(CacheDir(), m.File)
	if fi, err := os.Stat(dst); err == nil && fi.Size() == m.Bytes {
		return dst, m, nil
	}
	if m.SHA256 == "" || m.Revision == "" || m.Revision == "main" {
		return "", m, fmt.Errorf("%s: models.json must pin a revision and a sha256 before it can be downloaded", m.Name)
	}
	if err := os.MkdirAll(CacheDir(), 0o755); err != nil {
		return "", m, err
	}
	got, err := runner.DownloadVerified(ctx, m.Label, m.URL(), m.File, m.Bytes, m.SHA256, p)
	if err != nil {
		return "", m, err
	}
	if err := os.Rename(got, dst); err != nil {
		return "", m, err
	}
	return dst, m, nil
}

// Target is a model being tested: a client, and the server process when this
// run started one (so its memory can be measured).
type Target struct {
	Name     string
	File     string
	SHA256   string
	Endpoint string
	Client   llm.Client
	PID      int
	close    func()
}

// Close stops a server this run started.
func (t *Target) Close() {
	if t != nil && t.close != nil {
		t.close()
	}
}

// RSS is the server's resident memory now, 0 when unknown (an external
// endpoint, or the heuristic).
func (t *Target) RSS() int64 {
	if t == nil || t.PID == 0 {
		return 0
	}
	return runner.ResidentBytes(t.PID)
}

// AgentContext is the context size models are tested at: `hittable agent`'s default.
const AgentContext = 16384

// ErrNoRuntime means llama-server is not installed yet.
var ErrNoRuntime = errors.New("llama-server is not installed: run `./lab setup` once (it installs the pinned runtime)")

// Start runs the pinned llama-server on a model file, privately: never
// shared with or adopted from a running hittable window.
func Start(ctx context.Context, name, path, sha string) (*Target, error) {
	if fi, err := os.Stat(runner.ServerPath()); err != nil || fi.IsDir() {
		return nil, ErrNoRuntime
	}
	s := runner.NewPrivate(path)
	s.SetContextSize(AgentContext) // what `hittable agent` runs with; the other jobs fit easily
	ep, err := s.Endpoint(ctx)
	if err != nil {
		s.Close()
		return nil, err
	}
	pid, _, _ := s.Running()
	return &Target{
		Name: name, File: filepath.Base(path), SHA256: sha, Endpoint: ep, PID: pid,
		Client: llm.New(llm.Config{Endpoint: s.Endpoint, Timeout: 2 * time.Minute, FastTimeout: 30 * time.Second}),
		close:  s.Close,
	}, nil
}

// Connect tests a server that is already running (Ollama, LM Studio, another
// llama-server). model is sent as the request's model when non-empty.
func Connect(name, endpoint, model string) *Target {
	ep := strings.TrimRight(endpoint, "/")
	return &Target{
		Name: name, Endpoint: ep,
		Client: modelClient{
			Client: llm.New(llm.Config{
				Endpoint:    func(context.Context) (string, error) { return ep, nil },
				Timeout:     2 * time.Minute,
				FastTimeout: 30 * time.Second,
			}),
			model: model,
		},
	}
}

// modelClient stamps a model name on every request.
type modelClient struct {
	llm.Client
	model string
}

func (c modelClient) Complete(ctx context.Context, r llm.Request) (*llm.Response, error) {
	if c.model != "" {
		r.Model = c.model
	}
	return c.Client.Complete(ctx, r)
}

func (c modelClient) Stream(ctx context.Context, r llm.Request, f func(llm.Chunk)) (*llm.Response, error) {
	if c.model != "" {
		r.Model = c.model
	}
	return c.Client.Stream(ctx, r, f)
}

// ReadJSONL reads one JSON value per line, skipping blanks and // comments.
func ReadJSONL[T any](path string) ([]T, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []T
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 16<<20)
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "//") {
			continue
		}
		var v T
		if err := json.Unmarshal([]byte(line), &v); err != nil {
			return nil, fmt.Errorf("%s:%d: %w", path, n, err)
		}
		out = append(out, v)
	}
	return out, sc.Err()
}

// WriteJSONL writes one value per line.
func WriteJSONL[T any](path string, vs []T) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	w := bufio.NewWriter(f)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	for _, v := range vs {
		if err := enc.Encode(v); err != nil {
			f.Close()
			return err
		}
	}
	if err := w.Flush(); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// ReadSets reads every .jsonl in dir (a task's evalsets folder), in name order.
func ReadSets[T any](dir string) ([]T, []string, error) {
	files, _ := filepath.Glob(filepath.Join(dir, "*.jsonl"))
	var all []T
	for _, f := range files {
		vs, err := ReadJSONL[T](f)
		if err != nil {
			return nil, nil, err
		}
		all = append(all, vs...)
	}
	return all, files, nil
}
