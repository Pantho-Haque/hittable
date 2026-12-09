package exam

import (
	"context"
	"encoding/json"
	"go/parser"
	"go/token"
	"path/filepath"
	"strings"
	"time"

	"github.com/hittable/modellab/internal/jobs/codecomplete"
	"github.com/hittable/modellab/internal/llm"
)

// FIMCase is a cursor in a real file with the text that was there.
type FIMCase struct {
	ID     string `json:"id"`
	Path   string `json:"path"`
	Prefix string `json:"prefix"`
	Suffix string `json:"suffix"`
	Target string `json:"target"`
}

// FIMScore aggregates a completion run. Rates are 0..1.
type FIMScore struct {
	N         int     `json:"n"`
	Exact     float64 `json:"exact"`     // the whole suggestion matches
	FirstLine float64 `json:"firstLine"` // its first line matches (what tab mostly accepts)
	EditSim   float64 `json:"editSim"`   // first-line similarity, 1 = identical
	ParseRate float64 `json:"parseRate"` // the file still parses with it (Go and JSON, of files that parsed before)
	EmptyRate float64 `json:"emptyRate"` // no suggestion at all
	P50ms     int64   `json:"p50ms"`
	P95ms     int64   `json:"p95ms"`
}

// RunFIM asks for a completion at every case's cursor, through the editor's
// own request and cleanup.
func RunFIM(ctx context.Context, client llm.Client, cases []FIMCase, progress func(i, n int)) (FIMScore, []CaseResult) {
	var s FIMScore
	var out []CaseResult
	var lat []int64
	var exact, first, sim, empty, parsed float64
	parseable := 0
	for i, c := range cases {
		if progress != nil {
			progress(i, len(cases))
		}
		req := codecomplete.Request(codecomplete.Context{Path: c.Path, Prefix: c.Prefix, Suffix: c.Suffix})
		start := time.Now()
		resp, err := client.Complete(ctx, req)
		ms := time.Since(start).Milliseconds()
		lat = append(lat, ms)
		got := ""
		if err == nil && resp != nil {
			got = codecomplete.Clean(resp.Text, c.Suffix)
		}
		s.N++
		marks := map[string]bool{}
		if got == "" {
			empty++
		}
		if strings.TrimSpace(got) == strings.TrimSpace(c.Target) {
			exact++
			marks["exact"] = true
		}
		g1, w1 := firstLine(got), firstLine(c.Target)
		if g1 == w1 && w1 != "" {
			first++
			marks["firstLine"] = true
		}
		sim += similarity(g1, w1)
		if ok, applies := parses(c.Path, c.Prefix+c.Target+c.Suffix); applies && ok {
			parseable++
			if p, _ := parses(c.Path, c.Prefix+got+c.Suffix); p {
				parsed++
				marks["parses"] = true
			}
		}
		note := ""
		if err != nil {
			note = err.Error()
		}
		out = append(out, CaseResult{Task: "fim", ID: c.ID, Want: c.Target, Got: got, Marks: marks, Note: note, Millis: ms})
	}
	if s.N == 0 {
		return s, out
	}
	n := float64(s.N)
	s.Exact, s.FirstLine, s.EditSim, s.EmptyRate = exact/n, first/n, sim/n, empty/n
	s.ParseRate = ratio(parsed, parseable)
	s.P50ms, s.P95ms = percentile(lat, 50), percentile(lat, 95)
	return s, out
}

func firstLine(s string) string {
	l, _, _ := strings.Cut(strings.TrimSpace(s), "\n")
	return strings.TrimSpace(l)
}

// parses reports whether src parses, for the languages that can be checked
// without a toolchain. applies is false for anything else.
func parses(path, src string) (ok, applies bool) {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".go":
		_, err := parser.ParseFile(token.NewFileSet(), path, src, parser.AllErrors)
		return err == nil, true
	case ".json", ".hit":
		return json.Valid([]byte(src)), true
	}
	return false, false
}

// similarity is 1 - Levenshtein distance / the longer length, on runes.
func similarity(a, b string) float64 {
	ra, rb := []rune(a), []rune(b)
	if len(ra) == 0 && len(rb) == 0 {
		return 1
	}
	prev := make([]int, len(rb)+1)
	cur := make([]int, len(rb)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(ra); i++ {
		cur[0] = i
		for j := 1; j <= len(rb); j++ {
			cost := 1
			if ra[i-1] == rb[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev, cur = cur, prev
	}
	return 1 - float64(prev[len(rb)])/float64(max(len(ra), len(rb)))
}
