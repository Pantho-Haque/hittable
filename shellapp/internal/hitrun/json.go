package hitrun

import (
	"bytes"
	"encoding/json"
	"strings"
)

// Body is the response body as text — indented JSON, or the text as
// received — redacted and cut at maxBody bytes (0 = all, never mid-rune).
// more is how many bytes were cut.
func (r *Result) Body(maxBody int) (body string, more int) {
	if r.Response == nil {
		return "", 0
	}
	switch d := r.Response.Data.(type) {
	case nil:
	case string:
		body = d
	default:
		var buf bytes.Buffer
		enc := json.NewEncoder(&buf)
		enc.SetEscapeHTML(false)
		enc.SetIndent("", "  ")
		_ = enc.Encode(d)
		body = strings.TrimRight(buf.String(), "\n")
	}
	body = r.Redact(body)
	if maxBody > 0 && len(body) > maxBody {
		cut := maxBody
		for cut > 0 && body[cut]&0xC0 == 0x80 { // never split a character
			cut--
		}
		return body[:cut], len(body) - cut
	}
	return body, 0
}

// JSON is the result as `hittable run --json` and the MCP server report it:
// redacted, body parsed when it is JSON that fits in maxBody, otherwise the
// cut text with bodyTruncated set.
func (r *Result) JSON(maxBody int) map[string]any {
	m := map[string]any{"type": "result", "path": r.Path, "method": r.Method, "url": r.URL, "ok": r.Passed()}
	if len(r.UnknownVars) > 0 {
		m["unknownVars"] = r.UnknownVars
	}
	if r.Err != nil {
		m["error"] = r.Redact(r.Err.Error())
	}
	if len(r.Captured) > 0 {
		m["captured"] = r.Captured
	}
	if len(r.CaptureWarnings) > 0 {
		m["captureWarnings"] = r.CaptureWarnings
	}
	if r.Response == nil {
		return m
	}
	m["status"] = r.Response.Status
	m["statusText"] = r.Response.StatusText
	m["durationMs"] = r.Response.DurationMs
	m["sizeBytes"] = r.Response.SizeBytes
	headers := map[string]string{}
	for k, v := range r.Response.Headers {
		headers[k] = r.Redact(v)
	}
	m["headers"] = headers
	body, more := r.Body(maxBody)
	_, isText := r.Response.Data.(string)
	if more == 0 && !isText && r.Response.Data != nil && json.Valid([]byte(body)) {
		m["body"] = json.RawMessage(body)
	} else {
		m["body"] = body
	}
	if more > 0 {
		m["bodyTruncated"] = true
	}
	return m
}
