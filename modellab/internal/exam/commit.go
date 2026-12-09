package exam

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/hittable/modellab/internal/gitx"
	"github.com/hittable/modellab/internal/jobs/commitmsg"
	"github.com/hittable/modellab/internal/llm"
)

// CommitCase is one real commit: the files before and after, the message a
// person wrote, and the subjects that came before it in the same repository
// (the app learns the repo's convention and scopes from those).
type CommitCase struct {
	ID      string       `json:"id"`
	Repo    string       `json:"repo,omitempty"`
	License string       `json:"license,omitempty"`
	Message string       `json:"message"`
	History []string     `json:"history,omitempty"` // oldest first
	Files   []CommitFile `json:"files"`
}

// CommitFile is one changed file. Status is A, M or D.
type CommitFile struct {
	Path   string `json:"path"`
	Status string `json:"status"`
	Old    string `json:"old,omitempty"`
	New    string `json:"new,omitempty"`
}

// CommitScore aggregates a commit run. Rates are 0..1.
type CommitScore struct {
	N int `json:"n"`
	// App mode: the type comes from the picker (InferType), as in the Git panel.
	ModelRate    float64 `json:"modelRate"`    // the model's text was used as written
	RepairedRate float64 `json:"repairedRate"` // used after the header was repaired
	FallbackRate float64 `json:"fallbackRate"` // rejected: the heuristic draft was shown
	ValidRate    float64 `json:"validRate"`    // the final message passes the rules
	ScopeMatch   float64 `json:"scopeMatch"`   // of cases where the person used a scope
	SubjectF1    float64 `json:"subjectF1"`    // word overlap with the person's subject
	BodyRate     float64 `json:"bodyRate"`     // a body survived validation
	// Free mode: the model also picks the type.
	TypeMatch float64 `json:"typeMatch"` // of conventional cases
	ScopedN   int     `json:"scopedN"`   // cases ScopeMatch is over
	TypedN    int     `json:"typedN"`    // cases TypeMatch is over
	P50ms     int64   `json:"p50ms"`
	P95ms     int64   `json:"p95ms"`
}

// CaseResult is one case's output, kept for reading through a run.
type CaseResult struct {
	Task   string          `json:"task"`
	ID     string          `json:"id"`
	Want   string          `json:"want,omitempty"`
	Got    string          `json:"got"`
	Marks  map[string]bool `json:"marks,omitempty"`
	Note   string          `json:"note,omitempty"`
	Millis int64           `json:"ms"`
}

var convHeader = regexp.MustCompile(`^([a-z]+)(?:\(([^)]+)\))?!?: (.+)$`)

// SplitHeader parses a person's first line into type, scope, subject.
func SplitHeader(msg string) (typ, scope, subject string) {
	first, _, _ := strings.Cut(strings.TrimSpace(msg), "\n")
	if m := convHeader.FindStringSubmatch(strings.TrimSpace(first)); m != nil {
		return m[1], m[2], m[3]
	}
	return "", "", strings.TrimSpace(first)
}

// RunCommits drafts every case twice (app mode and free mode) with client,
// or with the heuristic alone when client is nil.
func RunCommits(ctx context.Context, client llm.Client, cases []CommitCase, progress func(i, n int)) (CommitScore, []CaseResult, error) {
	var s CommitScore
	var out []CaseResult
	var lat []int64
	scoped, conventional := 0, 0
	var model, repaired, fallback, valid, scopeOK, body, typeOK float64
	var f1 float64

	for i, c := range cases {
		if progress != nil {
			progress(i, len(cases))
		}
		dir, err := Replay(c)
		if err != nil {
			out = append(out, CaseResult{Task: "commit", ID: c.ID, Note: "replay failed: " + err.Error()})
			continue
		}
		d, err := commitmsg.Collect(gitx.Open(dir))
		if err != nil || len(d.Files) == 0 {
			os.RemoveAll(dir)
			out = append(out, CaseResult{Task: "commit", ID: c.ID, Note: fmt.Sprintf("nothing staged (%v)", err)})
			continue
		}
		rules := commitmsg.PlainRules()
		if d.Convention {
			rules = commitmsg.DefaultRules()
		}
		wantType, wantScope, wantSubject := SplitHeader(c.Message)

		start := time.Now()
		var msg commitmsg.Message
		if client == nil {
			msg = commitmsg.Generate(d, commitmsg.Options{Type: picked(d), Rules: rules})
		} else {
			msg, _ = commitmsg.Draft(ctx, client, d, commitmsg.Options{Type: picked(d), Rules: rules})
		}
		ms := time.Since(start).Milliseconds()
		lat = append(lat, ms)

		s.N++
		switch msg.Source {
		case commitmsg.SourceModel:
			model++
		case commitmsg.SourceRepaired:
			repaired++
		default:
			fallback++
		}
		ok := commitmsg.Validate(msg.String(), rules) == nil
		if ok {
			valid++
		}
		if strings.TrimSpace(msg.Body) != "" && msg.Source != commitmsg.SourceHeuristic {
			body++
		}
		if wantScope != "" {
			scoped++
			if strings.EqualFold(msg.Scope, wantScope) {
				scopeOK++
			}
		}
		f := wordF1(msg.Subject, wantSubject)
		f1 += f

		marks := map[string]bool{"valid": ok, "model": msg.Source == commitmsg.SourceModel}
		// Free mode: does the model pick the type a person picked?
		if wantType != "" && d.Convention {
			conventional++
			var free commitmsg.Message
			if client == nil {
				free = commitmsg.Generate(d, commitmsg.Options{Rules: rules})
			} else {
				free, _ = commitmsg.Draft(ctx, client, d, commitmsg.Options{Rules: rules})
			}
			marks["type"] = free.Type == wantType
			if free.Type == wantType {
				typeOK++
			}
		}
		out = append(out, CaseResult{Task: "commit", ID: c.ID, Want: c.Message, Got: msg.String(), Marks: marks,
			Note: fmt.Sprintf("source=%s subjectF1=%.2f", sourceName(msg.Source), f), Millis: ms})
		os.RemoveAll(dir)
	}
	if s.N == 0 {
		return s, out, fmt.Errorf("no commit case could be replayed")
	}
	n := float64(s.N)
	s.ModelRate, s.RepairedRate, s.FallbackRate = model/n, repaired/n, fallback/n
	s.ValidRate, s.BodyRate, s.SubjectF1 = valid/n, body/n, f1/n
	s.ScopeMatch, s.ScopedN = ratio(scopeOK, scoped), scoped
	s.TypeMatch, s.TypedN = ratio(typeOK, conventional), conventional
	s.P50ms, s.P95ms = percentile(lat, 50), percentile(lat, 95)
	return s, out, nil
}

// picked is the type the Git panel's picker starts on.
func picked(d *commitmsg.Digest) string {
	if !d.Convention {
		return ""
	}
	return commitmsg.InferType(d)
}

func sourceName(s commitmsg.Source) string {
	switch s {
	case commitmsg.SourceModel:
		return "model"
	case commitmsg.SourceRepaired:
		return "repaired"
	}
	return "heuristic"
}

// Replay builds a throwaway repository whose staged change is the case: a
// base commit with the old files, the history subjects as empty commits on
// top, then the new files staged.
func Replay(c CommitCase) (string, error) {
	dir, err := os.MkdirTemp("", "exam-commit-*")
	if err != nil {
		return "", err
	}
	git := func(args ...string) error {
		cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=eval", "-c", "user.email=eval@example.com", "-c", "commit.gpgsign=false"}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull)
		if out, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("git %s: %v: %s", args[0], err, out)
		}
		return nil
	}
	fail := func(err error) (string, error) { os.RemoveAll(dir); return "", err }
	if err := git("init", "-q", "-b", "main"); err != nil {
		return fail(err)
	}
	write := func(p, body string) error {
		full := filepath.Join(dir, filepath.FromSlash(p))
		if !strings.HasPrefix(full, dir+string(filepath.Separator)) {
			return fmt.Errorf("path escapes the repo: %s", p)
		}
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			return err
		}
		return os.WriteFile(full, []byte(body), 0o644)
	}
	for _, f := range c.Files {
		if f.Status != "A" {
			if err := write(f.Path, f.Old); err != nil {
				return fail(err)
			}
		}
	}
	base := "initial commit"
	hist := c.History
	if len(hist) > 0 {
		base, hist = hist[0], hist[1:]
	}
	if err := git("add", "-A"); err != nil {
		return fail(err)
	}
	if err := git("commit", "-q", "--allow-empty", "-m", base); err != nil {
		return fail(err)
	}
	for _, h := range hist {
		if strings.TrimSpace(h) == "" {
			continue
		}
		if err := git("commit", "-q", "--allow-empty", "-m", h); err != nil {
			return fail(err)
		}
	}
	for _, f := range c.Files {
		full := filepath.Join(dir, filepath.FromSlash(f.Path))
		switch f.Status {
		case "D":
			os.Remove(full)
		default:
			if err := write(f.Path, f.New); err != nil {
				return fail(err)
			}
		}
	}
	if err := git("add", "-A"); err != nil {
		return fail(err)
	}
	return dir, nil
}

// wordF1 is the F1 of the two subjects' lower-cased word sets.
func wordF1(got, want string) float64 {
	g, w := words(got), words(want)
	if len(g) == 0 || len(w) == 0 {
		return 0
	}
	common := 0
	for x := range g {
		if w[x] {
			common++
		}
	}
	if common == 0 {
		return 0
	}
	p, r := float64(common)/float64(len(g)), float64(common)/float64(len(w))
	return 2 * p * r / (p + r)
}

func words(s string) map[string]bool {
	out := map[string]bool{}
	for _, f := range strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9')
	}) {
		out[f] = true
	}
	return out
}

func ratio(a float64, n int) float64 {
	if n == 0 {
		return 0
	}
	return a / float64(n)
}
