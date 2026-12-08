package hitfile

import (
	"bytes"
	"encoding/json"
	"sort"
)

type HitFile struct {
	Method  string            `json:"method"`
	URL     string            `json:"url"`
	Headers map[string]string `json:"headers"`
	Params  map[string]string `json:"params"`
	Body    string            `json:"body"`
	// Capture maps a variable name to where its value comes from in the
	// response: a JSONPath ($.data.token), header:Name or cookie:name. After
	// a 2xx response the values are written to env.local.json. Omitted from
	// the file when empty, so files without captures are unchanged.
	Capture  map[string]string `json:"capture,omitempty"`
	Response *Response         `json:"response"`
	// Extra holds keys this version does not know, written back unchanged
	// after the known ones, so a newer field survives an edit made here.
	Extra map[string]json.RawMessage `json:"-"`
}

type Response struct {
	Data       interface{}       `json:"data"`
	Status     int               `json:"status"`
	StatusText string            `json:"statusText"`
	Ok         bool              `json:"ok"`
	Headers    map[string]string `json:"headers"`
	Cookies    map[string]string `json:"cookies"`
	DurationMs int64             `json:"durationMs"`
	SizeBytes  int               `json:"sizeBytes"`
}

// knownKeys is the order fields are written in, shared with the web app's
// serializeHitFile: unknown keys follow, sorted.
var knownKeys = []string{"method", "url", "headers", "params", "body", "capture", "response"}

// hitFields is HitFile without its methods, so (un)marshalling it does not recurse.
type hitFields HitFile

func (h *HitFile) UnmarshalJSON(data []byte) error {
	var f hitFields
	if err := json.Unmarshal(data, &f); err != nil {
		return err
	}
	var all map[string]json.RawMessage
	if err := json.Unmarshal(data, &all); err != nil {
		return err
	}
	for _, k := range knownKeys {
		delete(all, k)
	}
	f.Extra = nil
	if len(all) > 0 {
		f.Extra = all
	}
	*h = HitFile(f)
	return nil
}

func (h HitFile) MarshalJSON() ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	buf.WriteByte('{')
	n := 0
	put := func(k string, v any) error {
		if n > 0 {
			buf.WriteByte(',')
		}
		n++
		if err := enc.Encode(k); err != nil {
			return err
		}
		buf.Truncate(buf.Len() - 1) // Encode's newline
		buf.WriteByte(':')
		if err := enc.Encode(v); err != nil {
			return err
		}
		buf.Truncate(buf.Len() - 1)
		return nil
	}
	fields := []struct {
		k string
		v any
	}{{"method", h.Method}, {"url", h.URL}, {"headers", h.Headers}, {"params", h.Params}, {"body", h.Body}}
	for _, f := range fields {
		if err := put(f.k, f.v); err != nil {
			return nil, err
		}
	}
	if len(h.Capture) > 0 {
		if err := put("capture", h.Capture); err != nil {
			return nil, err
		}
	}
	if err := put("response", h.Response); err != nil {
		return nil, err
	}
	extra := make([]string, 0, len(h.Extra))
	for k := range h.Extra {
		extra = append(extra, k)
	}
	sort.Strings(extra)
	for _, k := range extra {
		if err := put(k, h.Extra[k]); err != nil {
			return nil, err
		}
	}
	buf.WriteByte('}')
	return buf.Bytes(), nil
}

func Parse(data []byte) (*HitFile, error) {
	var h HitFile
	if err := json.Unmarshal(data, &h); err != nil {
		return nil, err
	}
	if h.Headers == nil {
		h.Headers = map[string]string{}
	}
	if h.Params == nil {
		h.Params = map[string]string{}
	}
	return &h, nil
}

// Marshal renders h as indented JSON without HTML escaping, so <<KEY>>
// templates stay readable and byte-compatible with the web app's files.
func Marshal(h *HitFile) []byte {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	_ = enc.Encode(h) // Encode appends a trailing newline
	return buf.Bytes()
}
