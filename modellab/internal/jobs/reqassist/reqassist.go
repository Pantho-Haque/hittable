// Package reqassist holds the two prompts the local model answers for a .hit
// file: draft a request body from a one-line instruction, and explain a
// response. The Runner and modellab's eval share it, so a model is scored on
// exactly what users get.
//
// Nothing secret reaches the model: env values are never sent (only the key
// names, so it can write <<KEY>> placeholders), and credential-bearing
// headers go out as "<redacted>".
package reqassist

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/hittable/modellab/internal/llm"
)

// Bounds on what one request carries.
const (
	MaxExplainBody = 4 << 10
	MaxEnvKeys     = 40
	bodyTokens     = 600
	explainTokens  = 220
)

// BodyInput is what the Body tab knows when the user asks for a body.
type BodyInput struct {
	Instruction string
	Method      string
	URL         string // the template, <<KEY>> tokens unresolved
	ContentType string
	Headers     map[string]string
	EnvKeys     []string // names only
}

// BodyRequest asks for one JSON object and nothing else.
func BodyRequest(in BodyInput) llm.Request {
	var sys strings.Builder
	sys.WriteString("You write HTTP request bodies for an API client. Reply with one JSON object only: no prose, no code fence.\n")
	sys.WriteString("Use realistic example values. Where a value should come from the environment, write the placeholder <<KEY>> with one of the listed keys, as a JSON string.\n")
	sys.WriteString("Never invent a placeholder that is not listed.")

	var u strings.Builder
	fmt.Fprintf(&u, "Request: %s %s\n", orDefault(in.Method, "POST"), in.URL)
	if in.ContentType != "" {
		fmt.Fprintf(&u, "Content-Type: %s\n", in.ContentType)
	}
	if h := headerLines(in.Headers); h != "" {
		u.WriteString("Headers:\n" + h)
	}
	if keys := envKeys(in.EnvKeys); keys != "" {
		u.WriteString("Environment keys: " + keys + "\n")
	}
	fmt.Fprintf(&u, "Body to write: %s", strings.TrimSpace(in.Instruction))

	return llm.Request{
		System:      sys.String(),
		Messages:    []llm.Message{{Role: llm.RoleUser, Content: u.String()}},
		Format:      "json",
		MaxTokens:   bodyTokens,
		Temperature: 0.2,
		DRY:         0.8,
		NoThinking:  true,
	}
}

// ParseBody pulls the JSON object out of a reply and formats it with two-space
// indentation, as the Body tab writes JSON.
func ParseBody(text string) (string, error) {
	text = unfence(text)
	start, end := strings.IndexAny(text, "{["), strings.LastIndexAny(text, "}]")
	if start < 0 {
		return "", fmt.Errorf("reqassist: the reply has no JSON")
	}
	var v any
	err := fmt.Errorf("reqassist: the reply has no JSON")
	if end > start {
		err = json.Unmarshal([]byte(text[start:end+1]), &v)
	}
	if err != nil {
		cut, ok := closeCutOff(text[start:])
		if !ok {
			return "", fmt.Errorf("reqassist: the reply is not valid JSON: %w", err)
		}
		v = nil
		if err := json.Unmarshal([]byte(cut), &v); err != nil {
			return "", err
		}
	}
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false) // <<KEY>> stays <<KEY>>
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return "", err
	}
	return strings.TrimSuffix(b.String(), "\n"), nil
}

func unfence(text string) string {
	text = strings.TrimSpace(text)
	text = strings.TrimPrefix(text, "```json")
	text = strings.TrimPrefix(text, "```")
	return strings.TrimSuffix(strings.TrimSpace(text), "```")
}

// BodyComplete reports whether a reply holds a whole JSON value, one that
// ParseBody did not have to rescue. Training labels must be complete.
func BodyComplete(text string) bool {
	text = unfence(text)
	start, end := strings.IndexAny(text, "{["), strings.LastIndexAny(text, "}]")
	return start >= 0 && end > start && json.Valid([]byte(text[start:end+1]))
}

// closeCutOff rescues a reply that max_tokens cut off mid-object (a small
// model listing items it never stops adding): it keeps everything up to the
// last complete member or element and closes the open brackets.
func closeCutOff(text string) (string, bool) {
	type cut struct {
		at     int
		closer string
	}
	var cuts []cut
	var stack []byte
	inStr, esc := false, false
	for i := 0; i < len(text); i++ {
		c := text[i]
		switch {
		case esc:
			esc = false
		case inStr:
			esc, inStr = c == '\\', c != '"'
		case c == '"':
			inStr = true
		case c == '{':
			stack = append(stack, '}')
		case c == '[':
			stack = append(stack, ']')
		case c == '}' || c == ']':
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
		case c == ',' && len(stack) > 0:
			closer := make([]byte, len(stack))
			for j := range stack {
				closer[j] = stack[len(stack)-1-j]
			}
			cuts = append(cuts, cut{i, string(closer)})
		}
	}
	for i := len(cuts) - 1; i >= 0 && i >= len(cuts)-20; i-- {
		if s := text[:cuts[i].at] + cuts[i].closer; json.Valid([]byte(s)) {
			return s, true
		}
	}
	return "", false
}

// ExplainInput is a response as the Runner shows it.
type ExplainInput struct {
	Method, URL string
	Status      int
	StatusText  string
	Headers     map[string]string
	Body        string
}

// ExplainRequest asks for two or three plain sentences: what the response
// means and, for an error, the most likely cause and what to try.
func ExplainRequest(in ExplainInput) llm.Request {
	sys := "You explain HTTP responses to a developer in an API client. Answer in two or three short sentences of plain text: " +
		"what the response means, and for an error the most likely cause and what to try. No lists, no code fences, no greeting."

	var u strings.Builder
	fmt.Fprintf(&u, "Request: %s %s\n", orDefault(in.Method, "GET"), in.URL)
	fmt.Fprintf(&u, "Status: %d %s\n", in.Status, in.StatusText)
	if h := headerLines(in.Headers); h != "" {
		u.WriteString("Headers:\n" + h)
	}
	body := in.Body
	if len(body) > MaxExplainBody {
		body = body[:MaxExplainBody] + "\n… (truncated)"
	}
	if strings.TrimSpace(body) != "" {
		u.WriteString("Body:\n" + body)
	}
	return llm.Request{
		System:      sys,
		Messages:    []llm.Message{{Role: llm.RoleUser, Content: u.String()}},
		MaxTokens:   explainTokens,
		Temperature: 0.2,
		NoThinking:  true,
	}
}

// Sensitive reports a header whose value must not leave the machine.
func Sensitive(name string) bool {
	n := strings.ToLower(name)
	switch n {
	case "authorization", "proxy-authorization", "cookie", "set-cookie":
		return true
	}
	for _, w := range []string{"token", "secret", "key", "password", "session", "auth"} {
		if strings.Contains(n, w) {
			return true
		}
	}
	return false
}

// headerLines renders headers sorted, credentials redacted.
func headerLines(h map[string]string) string {
	names := make([]string, 0, len(h))
	for k := range h {
		names = append(names, k)
	}
	sort.Strings(names)
	var b strings.Builder
	for _, k := range names {
		v := h[k]
		if Sensitive(k) {
			v = "<redacted>"
		}
		fmt.Fprintf(&b, "  %s: %s\n", k, v)
	}
	return b.String()
}

func envKeys(keys []string) string {
	ks := append([]string(nil), keys...)
	sort.Strings(ks)
	if len(ks) > MaxEnvKeys {
		ks = ks[:MaxEnvKeys]
	}
	return strings.Join(ks, ", ")
}

func orDefault(s, d string) string {
	if strings.TrimSpace(s) == "" {
		return d
	}
	return s
}
