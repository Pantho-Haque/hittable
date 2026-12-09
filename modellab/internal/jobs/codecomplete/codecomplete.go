// Package codecomplete builds the fill-in-the-middle request the editor sends
// for an inline suggestion, and cleans what the model returns. The editor and
// modellab's eval share it, so a model is scored on exactly what users get.
package codecomplete

import (
	"strings"

	"github.com/hittable/modellab/internal/jobs/commitmsg"
	"github.com/hittable/modellab/internal/llm"
)

// Bounds on what one request carries. The prefix matters most (what came
// before the cursor); the suffix tells the model where to stop.
const (
	MaxPrefixBytes = 6000
	MaxSuffixBytes = 2000
	MaxExtraBytes  = 3000 // per extra file
	MaxExtraFiles  = 3
	MaxTokens      = 64
	MaxLines       = 6 // a suggestion is a few lines, not a function
)

// Context is the cursor position in one file, plus other open files.
type Context struct {
	Path   string
	Prefix string // everything before the cursor
	Suffix string // everything after it
	Extra  []llm.InfillFile
}

// Allowed reports whether a file may be sent to the model at all: files that
// look like secrets never are.
func Allowed(path string) bool { return path != "" && !commitmsg.IsSecret(path) }

// Request is the /infill request for c: the prefix cut to its last
// MaxPrefixBytes at a line start, the suffix to its first MaxSuffixBytes at a
// line end, greedy decoding, and the fast path so it never queues behind a
// commit message.
func Request(c Context) llm.Request {
	var extra []llm.InfillFile
	for _, f := range c.Extra {
		if len(extra) == MaxExtraFiles {
			break
		}
		if !Allowed(f.Filename) || f.Filename == c.Path {
			continue
		}
		extra = append(extra, llm.InfillFile{Filename: f.Filename, Text: head(f.Text, MaxExtraBytes)})
	}
	return llm.Request{
		InputPrefix: tail(c.Prefix, MaxPrefixBytes),
		InputSuffix: head(c.Suffix, MaxSuffixBytes),
		InputExtra:  extra,
		MaxTokens:   MaxTokens,
		Temperature: 0,
		Priority:    true,
	}
}

// tail keeps the last n bytes of s, starting at a line.
func tail(s string, n int) string {
	if len(s) <= n {
		return s
	}
	s = s[len(s)-n:]
	if i := strings.IndexByte(s, '\n'); i >= 0 && i < len(s)-1 {
		s = s[i+1:]
	}
	return s
}

// head keeps the first n bytes of s, ending at a line.
func head(s string, n int) string {
	if len(s) <= n {
		return s
	}
	s = s[:n]
	if i := strings.LastIndexByte(s, '\n'); i > 0 {
		s = s[:i+1]
	}
	return s
}

// Clean turns raw model output into what the editor shows: nothing past a
// blank line or MaxLines, no trailing whitespace, and none of the text that
// already follows the cursor (a model often re-types the suffix). An empty
// result means "no suggestion".
func Clean(text, suffix string) string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	if i := strings.Index(text, "\n\n"); i >= 0 {
		text = text[:i]
	}
	lines := strings.Split(text, "\n")
	if len(lines) > MaxLines {
		lines = lines[:MaxLines]
	}
	text = strings.TrimRight(strings.Join(lines, "\n"), " \t\n")

	// Drop the overlap with what comes after the cursor: the longest end of
	// the suggestion that the suffix starts with.
	next := strings.TrimLeft(suffix, " \t")
	for k := min(len(text), len(next)); k > 0; k-- {
		if strings.HasSuffix(text, next[:k]) && strings.TrimSpace(next[:k]) != "" {
			text = strings.TrimRight(text[:len(text)-k], " \t")
			break
		}
	}
	if strings.TrimSpace(text) == "" {
		return ""
	}
	return text
}
