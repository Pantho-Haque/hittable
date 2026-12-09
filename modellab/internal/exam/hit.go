package exam

import (
	"context"
	"encoding/json"
	"regexp"
	"strings"
	"time"

	"github.com/hittable/modellab/internal/jobs/reqassist"
	"github.com/hittable/modellab/internal/llm"
)

// BodyCase asks for a request body.
type BodyCase struct {
	ID          string            `json:"id"`
	Instruction string            `json:"instruction"`
	Method      string            `json:"method"`
	URL         string            `json:"url"`
	ContentType string            `json:"contentType,omitempty"`
	Headers     map[string]string `json:"headers,omitempty"`
	EnvKeys     []string          `json:"envKeys,omitempty"`
	ExpectKeys  []string          `json:"expectKeys"`          // dotted paths that should exist, e.g. "address.city"; "[]" marks an array root
	Templates   []string          `json:"templates,omitempty"` // placeholders that must appear, e.g. "<<USER_ID>>"
}

// ExplainCase asks what a response means.
type ExplainCase struct {
	ID         string            `json:"id"`
	Method     string            `json:"method"`
	URL        string            `json:"url"`
	Status     int               `json:"status"`
	StatusText string            `json:"statusText"`
	Headers    map[string]string `json:"headers,omitempty"`
	Body       string            `json:"body,omitempty"`
	Mentions   []string          `json:"mentions"` // each "a|b": the answer should name one of them
}

// BodyScore aggregates a body run. Rates are 0..1.
type BodyScore struct {
	N             int     `json:"n"`
	JSONValid     float64 `json:"jsonValid"`
	Complete      float64 `json:"complete"`      // whole JSON as written, not rescued after a cut-off
	KeyRecall     float64 `json:"keyRecall"`     // expected paths present
	TemplatesKept float64 `json:"templatesKept"` // expected placeholders present
	NoInvented    float64 `json:"noInvented"`    // every placeholder used is a listed env key
	P50ms         int64   `json:"p50ms"`
}

// ExplainScore aggregates an explanation run.
type ExplainScore struct {
	N             int     `json:"n"`
	MentionRecall float64 `json:"mentionRecall"`
	ShapeOK       float64 `json:"shapeOK"` // 20–700 characters, no list or code fence
	P50ms         int64   `json:"p50ms"`
}

var placeholder = regexp.MustCompile(`<<([A-Za-z0-9_.-]+)>>`)

// RunBodies drafts every body through the Body tab's prompt.
func RunBodies(ctx context.Context, client llm.Client, cases []BodyCase, progress func(i, n int)) (BodyScore, []CaseResult) {
	var s BodyScore
	var out []CaseResult
	var lat []int64
	var valid, complete, keys, tmpl, honest float64
	withTmpl := 0
	for i, c := range cases {
		if progress != nil {
			progress(i, len(cases))
		}
		req := reqassist.BodyRequest(reqassist.BodyInput{
			Instruction: c.Instruction, Method: c.Method, URL: c.URL,
			ContentType: c.ContentType, Headers: c.Headers, EnvKeys: c.EnvKeys,
		})
		start := time.Now()
		resp, err := client.Complete(ctx, req)
		ms := time.Since(start).Milliseconds()
		lat = append(lat, ms)
		s.N++
		raw := ""
		if err == nil && resp != nil {
			raw = resp.Text
		}
		body, perr := reqassist.ParseBody(raw)
		marks := map[string]bool{"json": perr == nil, "complete": reqassist.BodyComplete(raw)}
		if marks["complete"] {
			complete++
		}
		if perr == nil {
			valid++
			var v any
			json.Unmarshal([]byte(body), &v)
			found := 0
			for _, k := range c.ExpectKeys {
				if hasPath(v, k) {
					found++
				}
			}
			keys += ratio(float64(found), len(c.ExpectKeys))
			listed := map[string]bool{}
			for _, k := range c.EnvKeys {
				listed[k] = true
			}
			ok := true
			for _, m := range placeholder.FindAllStringSubmatch(body, -1) {
				if !listed[m[1]] {
					ok = false
				}
			}
			if ok {
				honest++
			}
			marks["noInvented"] = ok
		}
		if len(c.Templates) > 0 {
			withTmpl++
			kept := 0
			for _, t := range c.Templates {
				if strings.Contains(body, t) {
					kept++
				}
			}
			tmpl += ratio(float64(kept), len(c.Templates))
		}
		got := body
		if perr != nil {
			got = raw
		}
		out = append(out, CaseResult{Task: "body", ID: c.ID, Want: strings.Join(c.ExpectKeys, ", "), Got: got, Marks: marks, Millis: ms})
	}
	if s.N == 0 {
		return s, out
	}
	n := float64(s.N)
	s.JSONValid, s.Complete, s.KeyRecall, s.NoInvented = valid/n, complete/n, keys/n, ratio(honest, int(valid))
	s.TemplatesKept = ratio(tmpl, withTmpl)
	s.P50ms = percentile(lat, 50)
	return s, out
}

// RunExplain asks for every explanation through the Runner's prompt.
func RunExplain(ctx context.Context, client llm.Client, cases []ExplainCase, progress func(i, n int)) (ExplainScore, []CaseResult) {
	var s ExplainScore
	var out []CaseResult
	var lat []int64
	var recall, shape float64
	for i, c := range cases {
		if progress != nil {
			progress(i, len(cases))
		}
		req := reqassist.ExplainRequest(reqassist.ExplainInput{
			Method: c.Method, URL: c.URL, Status: c.Status, StatusText: c.StatusText, Headers: c.Headers, Body: c.Body,
		})
		start := time.Now()
		resp, err := client.Complete(ctx, req)
		ms := time.Since(start).Milliseconds()
		lat = append(lat, ms)
		s.N++
		text := ""
		if err == nil && resp != nil {
			text = strings.TrimSpace(resp.Text)
		}
		hit := 0
		low := strings.ToLower(text)
		for _, m := range c.Mentions {
			for _, alt := range strings.Split(m, "|") {
				if alt = strings.ToLower(strings.TrimSpace(alt)); alt != "" && strings.Contains(low, alt) {
					hit++
					break
				}
			}
		}
		recall += ratio(float64(hit), len(c.Mentions))
		ok := len(text) >= 20 && len(text) <= 700 && !strings.Contains(text, "```") && !strings.HasPrefix(text, "- ") && !strings.Contains(text, "\n- ")
		if ok {
			shape++
		}
		out = append(out, CaseResult{Task: "explain", ID: c.ID, Want: strings.Join(c.Mentions, "; "), Got: text,
			Marks: map[string]bool{"shape": ok}, Millis: ms})
	}
	if s.N > 0 {
		n := float64(s.N)
		s.MentionRecall, s.ShapeOK = recall/n, shape/n
		s.P50ms = percentile(lat, 50)
	}
	return s, out
}

// hasPath reports whether a dotted path exists in a decoded JSON value. A
// segment of "[]" steps into the first element of an array.
func hasPath(v any, path string) bool {
	for _, seg := range strings.Split(path, ".") {
		if seg == "[]" {
			arr, ok := v.([]any)
			if !ok || len(arr) == 0 {
				return false
			}
			v = arr[0]
			continue
		}
		obj, ok := v.(map[string]any)
		if !ok {
			return false
		}
		if v, ok = obj[seg]; !ok {
			return false
		}
	}
	return true
}
