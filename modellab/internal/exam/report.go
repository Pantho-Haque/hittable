package exam

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"
)

// Report is one run of one model.
type Report struct {
	Model    string    `json:"model"`
	File     string    `json:"file,omitempty"`
	SHA256   string    `json:"sha256,omitempty"`
	Endpoint string    `json:"endpoint,omitempty"`
	When     time.Time `json:"when"`
	Host     string    `json:"host"`
	RSSBytes int64     `json:"rssBytes,omitempty"`
	Sets     []string  `json:"sets"` // the eval files used

	Commit  *CommitScore  `json:"commit,omitempty"`
	FIM     *FIMScore     `json:"fim,omitempty"`
	Body    *BodyScore    `json:"body,omitempty"`
	Explain *ExplainScore `json:"explain,omitempty"`
	Agent   *AgentScore   `json:"agent,omitempty"`
}

// NewReport starts a report for a target.
func NewReport(t *Target) Report {
	r := Report{When: time.Now(), Host: runtime.GOOS + "/" + runtime.GOARCH}
	if t != nil {
		r.Model, r.File, r.SHA256, r.Endpoint = t.Name, t.File, t.SHA256, t.Endpoint
	}
	return r
}

func (r Report) stamp() string {
	return r.When.Format("20060102-150405") + "-" + safeName(r.Model)
}

func safeName(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '.' || r == '-' || r == '_' {
			return r
		}
		return '-'
	}, s)
}

// Save writes results/<stamp>.json, .md, and -cases.jsonl, and returns the
// JSON path.
func (r Report) Save(dir string, cases []CaseResult) (string, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	base := filepath.Join(dir, r.stamp())
	b, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(base+".json", append(b, '\n'), 0o644); err != nil {
		return "", err
	}
	if err := os.WriteFile(base+".md", []byte(r.Markdown()), 0o644); err != nil {
		return "", err
	}
	if len(cases) > 0 {
		if err := WriteJSONL(base+"-cases.jsonl", cases); err != nil {
			return "", err
		}
	}
	return base + ".json", nil
}

// Markdown is the human-readable report.
func (r Report) Markdown() string {
	var b strings.Builder
	fmt.Fprintf(&b, "# %s — %s\n\n", r.Model, r.When.Format("2006-01-02 15:04"))
	if r.File != "" {
		fmt.Fprintf(&b, "- file: `%s`", r.File)
		if r.SHA256 != "" {
			fmt.Fprintf(&b, " (sha256 `%s`)", short(r.SHA256))
		}
		b.WriteString("\n")
	}
	fmt.Fprintf(&b, "- host: %s", r.Host)
	if r.RSSBytes > 0 {
		fmt.Fprintf(&b, " · server memory %s", gb(r.RSSBytes))
	}
	b.WriteString("\n")
	if len(r.Sets) > 0 {
		fmt.Fprintf(&b, "- sets: %s\n", strings.Join(r.Sets, ", "))
	}
	b.WriteString("\n")
	b.WriteString(Table([]Report{r}))
	if r.Agent != nil && len(r.Agent.ByCategory) > 0 {
		b.WriteString("\n| agent category | success |\n|---|---|\n")
		for _, k := range sortedCategories(r.Agent.ByCategory) {
			fmt.Fprintf(&b, "| %s | %s |\n", k, pct(r.Agent.ByCategory[k]))
		}
	}
	return b.String()
}

// Summary is one line for JOURNAL.md.
func (r Report) Summary() string {
	var parts []string
	if c := r.Commit; c != nil {
		parts = append(parts, fmt.Sprintf("commit: as-written %s · fallback %s · valid %s · scope %s · subject F1 %.2f · type %s",
			pct(c.ModelRate), pct(c.FallbackRate), pct(c.ValidRate), pct(c.ScopeMatch), c.SubjectF1, pct(c.TypeMatch)))
	}
	if f := r.FIM; f != nil {
		parts = append(parts, fmt.Sprintf("fim: first line %s · exact %s · parses %s · p50 %dms", pct(f.FirstLine), pct(f.Exact), pct(f.ParseRate), f.P50ms))
	}
	if h := r.Body; h != nil {
		parts = append(parts, fmt.Sprintf("body: json %s · finished %s · keys %s · templates %s", pct(h.JSONValid), pct(h.Complete), pct(h.KeyRecall), pct(h.TemplatesKept)))
	}
	if e := r.Explain; e != nil {
		parts = append(parts, fmt.Sprintf("explain: mentions %s · shape %s", pct(e.MentionRecall), pct(e.ShapeOK)))
	}
	if a := r.Agent; a != nil {
		parts = append(parts, fmt.Sprintf("agent: success %s · checks %s · bad calls %s · %.1f steps", pct(a.Success), pct(a.CheckPassed), pct(a.BadCalls), a.AvgSteps))
	}
	if r.RSSBytes > 0 {
		parts = append(parts, "memory "+gb(r.RSSBytes))
	}
	return strings.Join(parts, " · ")
}

// Journal adds a run to the top of JOURNAL.md's "## Runs" section.
func Journal(path, kind, line string) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	entry := fmt.Sprintf("- %s · %s · %s\n", time.Now().Format("2006-01-02 15:04"), kind, line)
	s := string(b)
	const head = "## Runs\n"
	i := strings.Index(s, head)
	if i < 0 {
		s = strings.TrimRight(s, "\n") + "\n\n" + head + "\n" + entry
	} else {
		at := i + len(head)
		if strings.HasPrefix(s[at:], "\n") {
			at++
		}
		s = s[:at] + entry + s[at:]
	}
	return os.WriteFile(path, []byte(s), 0o644)
}

// LoadLatest finds the newest saved report for each model name.
func LoadLatest(dir string) (map[string]Report, error) {
	files, _ := filepath.Glob(filepath.Join(dir, "*.json"))
	sort.Strings(files) // the stamp sorts by time
	out := map[string]Report{}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			return nil, err
		}
		var r Report
		if json.Unmarshal(b, &r) != nil || r.Model == "" {
			continue
		}
		out[r.Model] = r
	}
	return out, nil
}

// Table renders reports side by side, one column per model.
func Table(rs []Report) string {
	type row struct {
		name string
		get  func(Report) string
	}
	opt := func(f func(Report) (float64, bool), format func(float64) string) func(Report) string {
		return func(r Report) string {
			if v, ok := f(r); ok {
				return format(v)
			}
			return "—"
		}
	}
	p := func(v float64) string { return pct(v) }
	ms := func(v float64) string { return fmt.Sprintf("%.0f ms", v) }
	rows := []row{
		{"commit · as written", opt(func(r Report) (float64, bool) { return cv(r, func(c *CommitScore) float64 { return c.ModelRate }) }, p)},
		{"commit · fallback", opt(func(r Report) (float64, bool) { return cv(r, func(c *CommitScore) float64 { return c.FallbackRate }) }, p)},
		{"commit · valid", opt(func(r Report) (float64, bool) { return cv(r, func(c *CommitScore) float64 { return c.ValidRate }) }, p)},
		{"commit · scope match", opt(func(r Report) (float64, bool) {
			if r.Commit == nil {
				return 0, false
			}
			return r.Commit.ScopeMatch, r.Commit.ScopedN > 0
		}, p)},
		{"commit · subject F1", opt(func(r Report) (float64, bool) { return cv(r, func(c *CommitScore) float64 { return c.SubjectF1 }) }, func(v float64) string { return fmt.Sprintf("%.2f", v) })},
		{"commit · type (free)", opt(func(r Report) (float64, bool) {
			if r.Commit == nil {
				return 0, false
			}
			return r.Commit.TypeMatch, r.Commit.TypedN > 0
		}, p)},
		{"commit · p50", opt(func(r Report) (float64, bool) { return cv(r, func(c *CommitScore) float64 { return float64(c.P50ms) }) }, ms)},
		{"fim · first line", opt(func(r Report) (float64, bool) { return fv(r, func(f *FIMScore) float64 { return f.FirstLine }) }, p)},
		{"fim · exact", opt(func(r Report) (float64, bool) { return fv(r, func(f *FIMScore) float64 { return f.Exact }) }, p)},
		{"fim · edit similarity", opt(func(r Report) (float64, bool) { return fv(r, func(f *FIMScore) float64 { return f.EditSim }) }, func(v float64) string { return fmt.Sprintf("%.2f", v) })},
		{"fim · still parses", opt(func(r Report) (float64, bool) { return fv(r, func(f *FIMScore) float64 { return f.ParseRate }) }, p)},
		{"fim · p50", opt(func(r Report) (float64, bool) { return fv(r, func(f *FIMScore) float64 { return float64(f.P50ms) }) }, ms)},
		{"body · valid JSON", opt(func(r Report) (float64, bool) { return bv(r, func(b *BodyScore) float64 { return b.JSONValid }) }, p)},
		{"body · finished (not cut off)", opt(func(r Report) (float64, bool) { return bv(r, func(b *BodyScore) float64 { return b.Complete }) }, p)},
		{"body · key recall", opt(func(r Report) (float64, bool) { return bv(r, func(b *BodyScore) float64 { return b.KeyRecall }) }, p)},
		{"body · templates kept", opt(func(r Report) (float64, bool) { return bv(r, func(b *BodyScore) float64 { return b.TemplatesKept }) }, p)},
		{"explain · mentions", opt(func(r Report) (float64, bool) { return ev(r, func(e *ExplainScore) float64 { return e.MentionRecall }) }, p)},
		{"explain · shape", opt(func(r Report) (float64, bool) { return ev(r, func(e *ExplainScore) float64 { return e.ShapeOK }) }, p)},
		{"agent · success", opt(func(r Report) (float64, bool) { return av(r, func(a *AgentScore) float64 { return a.Success }) }, p)},
		{"agent · checks held", opt(func(r Report) (float64, bool) { return av(r, func(a *AgentScore) float64 { return a.CheckPassed }) }, p)},
		{"agent · bad tool calls", opt(func(r Report) (float64, bool) { return av(r, func(a *AgentScore) float64 { return a.BadCalls }) }, p)},
		{"agent · ran out of steps", opt(func(r Report) (float64, bool) { return av(r, func(a *AgentScore) float64 { return a.StepLimit }) }, p)},
		{"agent · steps per task", opt(func(r Report) (float64, bool) { return av(r, func(a *AgentScore) float64 { return a.AvgSteps }) }, func(v float64) string { return fmt.Sprintf("%.1f", v) })},
		{"server memory", func(r Report) string {
			if r.RSSBytes == 0 {
				return "—"
			}
			return gb(r.RSSBytes)
		}},
	}
	var b strings.Builder
	b.WriteString("| metric |")
	for _, r := range rs {
		b.WriteString(" " + r.Model + " |")
	}
	b.WriteString("\n|---|")
	for range rs {
		b.WriteString("---|")
	}
	b.WriteString("\n")
	for _, rw := range rows {
		cells := make([]string, len(rs))
		any := false
		for i, r := range rs {
			cells[i] = rw.get(r)
			any = any || cells[i] != "—"
		}
		if !any {
			continue
		}
		b.WriteString("| " + rw.name + " | " + strings.Join(cells, " | ") + " |\n")
	}
	return b.String()
}

func cv(r Report, f func(*CommitScore) float64) (float64, bool) {
	if r.Commit == nil {
		return 0, false
	}
	return f(r.Commit), true
}
func fv(r Report, f func(*FIMScore) float64) (float64, bool) {
	if r.FIM == nil {
		return 0, false
	}
	return f(r.FIM), true
}
func bv(r Report, f func(*BodyScore) float64) (float64, bool) {
	if r.Body == nil {
		return 0, false
	}
	return f(r.Body), true
}
func av(r Report, f func(*AgentScore) float64) (float64, bool) {
	if r.Agent == nil {
		return 0, false
	}
	return f(r.Agent), true
}
func ev(r Report, f func(*ExplainScore) float64) (float64, bool) {
	if r.Explain == nil {
		return 0, false
	}
	return f(r.Explain), true
}

// Gate is one ship rule's verdict for the candidate.
type Gate struct {
	Task   string
	Pass   bool
	Reason string
}

// Gates applies the plan's ship rules to cand against every reference: a task
// only ships if the candidate clears all of them.
//
//   - commit: used as written at least as often, and falls back no more often.
//   - fim: a better first line, and parses within 2 points.
//   - body: valid JSON ≥ 95% and key recall at least as good.
//   - explain: mentions at least as good.
//   - agent: success and checks held at least as good, bad tool calls no more.
func Gates(cand Report, refs []Report) []Gate {
	var out []Gate
	check := func(task string, has bool, rules func(ref Report) (bool, string)) {
		if !has {
			return
		}
		g := Gate{Task: task, Pass: true}
		for _, ref := range refs {
			if ok, why := rules(ref); !ok {
				g.Pass = false
				g.Reason = why
				break
			}
		}
		if g.Pass {
			g.Reason = "beats or matches every reference"
		}
		out = append(out, g)
	}
	check("commit", cand.Commit != nil, func(ref Report) (bool, string) {
		if ref.Commit == nil {
			return true, ""
		}
		c, r := cand.Commit, ref.Commit
		if c.ModelRate+c.RepairedRate < r.ModelRate+r.RepairedRate-1e-9 && ref.Model != Heuristic {
			return false, fmt.Sprintf("used %s vs %s for %s", pct(c.ModelRate+c.RepairedRate), pct(r.ModelRate+r.RepairedRate), ref.Model)
		}
		if c.FallbackRate > r.FallbackRate+1e-9 && ref.Model != Heuristic {
			return false, fmt.Sprintf("falls back %s vs %s for %s", pct(c.FallbackRate), pct(r.FallbackRate), ref.Model)
		}
		if c.ValidRate < r.ValidRate-1e-9 {
			return false, fmt.Sprintf("valid %s vs %s for %s", pct(c.ValidRate), pct(r.ValidRate), ref.Model)
		}
		if c.SubjectF1 < r.SubjectF1-1e-9 {
			return false, fmt.Sprintf("subject F1 %.2f vs %.2f for %s", c.SubjectF1, r.SubjectF1, ref.Model)
		}
		return true, ""
	})
	check("fim", cand.FIM != nil, func(ref Report) (bool, string) {
		if ref.FIM == nil {
			return true, ""
		}
		if cand.FIM.FirstLine <= ref.FIM.FirstLine {
			return false, fmt.Sprintf("first line %s vs %s for %s", pct(cand.FIM.FirstLine), pct(ref.FIM.FirstLine), ref.Model)
		}
		if cand.FIM.ParseRate < ref.FIM.ParseRate-0.02 {
			return false, fmt.Sprintf("parses %s vs %s for %s", pct(cand.FIM.ParseRate), pct(ref.FIM.ParseRate), ref.Model)
		}
		return true, ""
	})
	check("body", cand.Body != nil, func(ref Report) (bool, string) {
		if cand.Body.JSONValid < 0.95 {
			return false, "valid JSON " + pct(cand.Body.JSONValid) + " (needs 95%)"
		}
		if ref.Body != nil && cand.Body.KeyRecall < ref.Body.KeyRecall-1e-9 {
			return false, fmt.Sprintf("key recall %s vs %s for %s", pct(cand.Body.KeyRecall), pct(ref.Body.KeyRecall), ref.Model)
		}
		return true, ""
	})
	check("agent", cand.Agent != nil, func(ref Report) (bool, string) {
		if ref.Agent == nil {
			return true, ""
		}
		c, r := cand.Agent, ref.Agent
		if c.Success < r.Success-1e-9 {
			return false, fmt.Sprintf("success %s vs %s for %s", pct(c.Success), pct(r.Success), ref.Model)
		}
		if c.CheckPassed < r.CheckPassed-1e-9 {
			return false, fmt.Sprintf("checks %s vs %s for %s", pct(c.CheckPassed), pct(r.CheckPassed), ref.Model)
		}
		if c.BadCalls > r.BadCalls+1e-9 {
			return false, fmt.Sprintf("bad tool calls %s vs %s for %s", pct(c.BadCalls), pct(r.BadCalls), ref.Model)
		}
		return true, ""
	})
	check("explain", cand.Explain != nil, func(ref Report) (bool, string) {
		if ref.Explain != nil && cand.Explain.MentionRecall < ref.Explain.MentionRecall-1e-9 {
			return false, fmt.Sprintf("mentions %s vs %s for %s", pct(cand.Explain.MentionRecall), pct(ref.Explain.MentionRecall), ref.Model)
		}
		return true, ""
	})
	return out
}

func percentile(xs []int64, p int) int64 {
	if len(xs) == 0 {
		return 0
	}
	s := append([]int64(nil), xs...)
	sort.Slice(s, func(i, j int) bool { return s[i] < s[j] })
	i := (len(s) - 1) * p / 100
	return s[i]
}

func pct(v float64) string { return fmt.Sprintf("%.0f%%", v*100) }

func gb(n int64) string { return fmt.Sprintf("%.2f GB", float64(n)/1e9) }

func short(sha string) string {
	if len(sha) > 12 {
		return sha[:12]
	}
	return sha
}

// Sample takes n cases spread evenly over the whole set (every set file and
// every part of each), the same ones on every run, so a limited run is still
// a fair comparison. n <= 0 or n >= len(xs) keeps them all.
func Sample[T any](xs []T, n int) []T {
	if n <= 0 || n >= len(xs) {
		return xs
	}
	out := make([]T, 0, n)
	for i := 0; i < n; i++ {
		out = append(out, xs[i*len(xs)/n])
	}
	return out
}
