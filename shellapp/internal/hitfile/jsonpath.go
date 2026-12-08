package hitfile

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// A port of the web app's utils/jsonPath.ts (an RFC 9535 subset, no filter
// expressions), used for capture. Both apps run testdata/capture_cases.json.
//
//	$            root
//	.key ['key'] ["key"]   member
//	[n] [-n]     index (negative counts from the end)
//	[*] .*       every child
//	[start:end]  array slice (either side optional, negatives from the end)
//	..sel        recursive descent: sel applied to every node at any depth

type selKind int

const (
	selName selKind = iota
	selIndex
	selWild
	selSlice
)

type pathSeg struct {
	kind       selKind
	name       string
	index      int
	start, end *int
	descendant bool
}

var intRE = regexp.MustCompile(`^-?\d+$`)

func parseJSONPath(input string) ([]pathSeg, error) {
	s := strings.TrimSpace(input)
	if !strings.HasPrefix(s, "$") {
		return nil, fmt.Errorf("a path starts with $")
	}
	var segs []pathSeg
	i := 1
	for i < len(s) {
		descendant := false
		switch {
		case strings.HasPrefix(s[i:], ".."):
			descendant = true
			i += 2
			if i >= len(s) {
				return nil, fmt.Errorf("`..` needs a name, * or [ ] after it")
			}
		case s[i] == '.':
			i++
			if i >= len(s) {
				return nil, fmt.Errorf("`.` needs a name or * after it")
			}
			if s[i] == '[' || s[i] == '.' {
				return nil, fmt.Errorf("unexpected %q after \".\"", s[i])
			}
		case s[i] != '[':
			return nil, fmt.Errorf("unexpected %q at position %d", s[i], i)
		}
		if s[i] == '[' {
			seg, next, err := parseBracket(s, i)
			if err != nil {
				return nil, err
			}
			seg.descendant = descendant
			segs = append(segs, seg)
			i = next
			continue
		}
		if s[i] == '*' {
			segs = append(segs, pathSeg{kind: selWild, descendant: descendant})
			i++
			continue
		}
		j := i
		for j < len(s) && !strings.ContainsRune(".[]*'\" \t\n", rune(s[j])) {
			j++
		}
		if j == i {
			return nil, fmt.Errorf("unexpected %q at position %d", s[i], i)
		}
		segs = append(segs, pathSeg{kind: selName, name: s[i:j], descendant: descendant})
		i = j
	}
	return segs, nil
}

func parseBracket(s string, start int) (pathSeg, int, error) {
	i := start + 1
	if i < len(s) && (s[i] == '\'' || s[i] == '"') {
		quote := s[i]
		var name strings.Builder
		i++
		for i < len(s) && s[i] != quote {
			if s[i] == '\\' {
				i++
				if i >= len(s) {
					break
				}
			}
			name.WriteByte(s[i])
			i++
		}
		if i >= len(s) {
			return pathSeg{}, 0, fmt.Errorf("unterminated string")
		}
		i++ // closing quote
		if i >= len(s) || s[i] != ']' {
			return pathSeg{}, 0, fmt.Errorf("expected ] after the quoted name")
		}
		return pathSeg{kind: selName, name: name.String()}, i + 1, nil
	}
	rel := strings.IndexByte(s[i:], ']')
	if rel < 0 {
		return pathSeg{}, 0, fmt.Errorf("missing ]")
	}
	body := strings.TrimSpace(s[i : i+rel])
	next := i + rel + 1
	if body == "*" {
		return pathSeg{kind: selWild}, next, nil
	}
	if intRE.MatchString(body) {
		n, _ := strconv.Atoi(body)
		return pathSeg{kind: selIndex, index: n}, next, nil
	}
	if parts := strings.Split(body, ":"); len(parts) == 2 {
		var bounds [2]*int
		ok := true
		for k, p := range parts {
			p = strings.TrimSpace(p)
			if p == "" {
				continue
			}
			if !intRE.MatchString(p) {
				ok = false
				break
			}
			n, _ := strconv.Atoi(p)
			bounds[k] = &n
		}
		if ok {
			return pathSeg{kind: selSlice, start: bounds[0], end: bounds[1]}, next, nil
		}
	}
	if strings.HasPrefix(body, "?") {
		return pathSeg{}, 0, fmt.Errorf("filter expressions are not supported")
	}
	if body == "" {
		return pathSeg{}, 0, fmt.Errorf("empty [ ]")
	}
	return pathSeg{}, 0, fmt.Errorf("%q is not an index, slice, * or quoted name", body)
}

// selectChildren returns the children of v picked by seg. Objects are walked
// in Go's map order, which differs from the web app's; capture refuses a
// path with several matches, so that order never decides a value.
func selectChildren(v any, seg pathSeg) []any {
	switch seg.kind {
	case selName:
		if m, ok := v.(map[string]any); ok {
			if c, ok := m[seg.name]; ok {
				return []any{c}
			}
		}
		return nil
	case selWild:
		switch t := v.(type) {
		case []any:
			return t
		case map[string]any:
			out := make([]any, 0, len(t))
			for _, c := range t {
				out = append(out, c)
			}
			return out
		}
		return nil
	}
	arr, ok := v.([]any)
	if !ok {
		return nil
	}
	n := len(arr)
	if seg.kind == selIndex {
		i := seg.index
		if i < 0 {
			i += n
		}
		if i >= 0 && i < n {
			return []any{arr[i]}
		}
		return nil
	}
	clamp := func(p *int, def int) int {
		x := def
		if p != nil {
			x = *p
			if x < 0 {
				x += n
			}
		}
		return min(max(x, 0), n)
	}
	from, to := clamp(seg.start, 0), clamp(seg.end, n)
	if from >= to {
		return nil
	}
	return arr[from:to]
}

func descendantsOrSelf(v any, out []any) []any {
	out = append(out, v)
	for _, c := range selectChildren(v, pathSeg{kind: selWild}) {
		out = descendantsOrSelf(c, out)
	}
	return out
}

// QueryJSONPath returns every value path selects in data.
func QueryJSONPath(data any, path string) ([]any, error) {
	segs, err := parseJSONPath(path)
	if err != nil {
		return nil, err
	}
	nodes := []any{data}
	for _, seg := range segs {
		from := nodes
		if seg.descendant {
			from = nil
			for _, n := range nodes {
				from = descendantsOrSelf(n, from)
			}
		}
		nodes = nil
		for _, n := range from {
			nodes = append(nodes, selectChildren(n, seg)...)
		}
	}
	return nodes, nil
}
