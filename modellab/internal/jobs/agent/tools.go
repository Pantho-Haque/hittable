package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/hittable/modellab/internal/jobs/commitmsg"
	"github.com/hittable/modellab/internal/llm"
)

// Limits on what one tool call returns: the model's context is small, so a
// result is cut where it stops being useful rather than where it ends.
const (
	maxReadLines   = 400
	maxResultBytes = 12 << 10
	maxListEntries = 200
	maxMatches     = 60
	maxFileBytes   = 1 << 20
)

// skipDirs are never listed, searched or written: generated or vendored, or
// git's own state.
var skipDirs = map[string]bool{".git": true, "node_modules": true, "vendor": true, ".next": true, "dist": true, "build": true, "target": true}

func schema(s string) json.RawMessage { return json.RawMessage(s) }

// Tools is what the model is offered. Names and argument names are part of
// the training format (shellapp/modellab): change them and retrain.
var Tools = []llm.Tool{
	{Type: "function", Function: llm.ToolFunction{Name: "list_dir",
		Description: "List the files and folders in a folder of the project. Folders end with /.",
		Parameters:  schema(`{"type":"object","properties":{"path":{"type":"string","description":"folder, relative to the project; \".\" for the top"}},"required":["path"]}`)}},
	{Type: "function", Function: llm.ToolFunction{Name: "read_file",
		Description: "Read a text file, with line numbers. Long files: pass start_line and end_line.",
		Parameters:  schema(`{"type":"object","properties":{"path":{"type":"string"},"start_line":{"type":"integer"},"end_line":{"type":"integer"}},"required":["path"]}`)}},
	{Type: "function", Function: llm.ToolFunction{Name: "search",
		Description: "Find lines matching a regular expression (or plain text) in the project's files. Returns path:line: text.",
		Parameters:  schema(`{"type":"object","properties":{"pattern":{"type":"string"},"path":{"type":"string","description":"folder or file to search; default the whole project"}},"required":["pattern"]}`)}},
	{Type: "function", Function: llm.ToolFunction{Name: "edit_file",
		Description: "Replace old_text with new_text in a file. old_text must appear exactly once, character for character, including indentation; read the file first.",
		Parameters:  schema(`{"type":"object","properties":{"path":{"type":"string"},"old_text":{"type":"string"},"new_text":{"type":"string"}},"required":["path","old_text","new_text"]}`)}},
	{Type: "function", Function: llm.ToolFunction{Name: "write_file",
		Description: "Create a file, or replace a whole file, with content. Folders are created as needed.",
		Parameters:  schema(`{"type":"object","properties":{"path":{"type":"string"},"content":{"type":"string"}},"required":["path","content"]}`)}},
	{Type: "function", Function: llm.ToolFunction{Name: "run_command",
		Description: "Run a shell command in the project folder (build, test, git, inspect). Returns its exit code and output.",
		Parameters:  schema(`{"type":"object","properties":{"command":{"type":"string"}},"required":["command"]}`)}},
}

// errDenied is a tool call the user (or the policy) refused.
var errDenied = errors.New("not allowed")

// resolve maps a model-given path into the root, refusing anything that
// would land outside it — by .., an absolute path, or a symlink.
func (s *Session) resolve(p string) (abs, rel string, err error) {
	p = strings.TrimSpace(p)
	if p == "" {
		p = "."
	}
	if filepath.IsAbs(p) {
		if r, e := filepath.Rel(s.root, filepath.Clean(p)); e == nil && !strings.HasPrefix(r, "..") {
			p = r
		} else {
			return "", "", fmt.Errorf("%s is outside the project folder", p)
		}
	}
	rel = filepath.Clean(filepath.FromSlash(p))
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", "", fmt.Errorf("%s is outside the project folder", p)
	}
	abs = filepath.Join(s.root, rel)
	// The deepest existing ancestor decides where a symlink really points.
	probe := abs
	for {
		if real, err := filepath.EvalSymlinks(probe); err == nil {
			if r, e := filepath.Rel(s.root, real); e != nil || r == ".." || strings.HasPrefix(r, ".."+string(filepath.Separator)) {
				return "", "", fmt.Errorf("%s leads outside the project folder", p)
			}
			break
		}
		parent := filepath.Dir(probe)
		if parent == probe {
			break
		}
		probe = parent
	}
	return abs, filepath.ToSlash(rel), nil
}

func (s *Session) run(ctx context.Context, call llm.ToolCall) (string, error) {
	var a struct {
		Path      string `json:"path"`
		StartLine int    `json:"start_line"`
		EndLine   int    `json:"end_line"`
		Pattern   string `json:"pattern"`
		OldText   string `json:"old_text"`
		NewText   string `json:"new_text"`
		Content   string `json:"content"`
		Command   string `json:"command"`
	}
	if err := json.Unmarshal([]byte(call.Function.Arguments), &a); err != nil {
		return "", fmt.Errorf("the arguments are not a JSON object: %v", err)
	}
	switch call.Function.Name {
	case "list_dir":
		return s.listDir(a.Path)
	case "read_file":
		return s.readFile(a.Path, a.StartLine, a.EndLine)
	case "search":
		return s.search(a.Pattern, a.Path)
	case "edit_file":
		return s.editFile(a.Path, a.OldText, a.NewText)
	case "write_file":
		return s.writeFile(a.Path, a.Content)
	case "run_command":
		return s.runCommand(ctx, a.Command)
	}
	return "", fmt.Errorf("there is no tool %q; the tools are list_dir, read_file, search, edit_file, write_file, run_command", call.Function.Name)
}

func (s *Session) listDir(p string) (string, error) {
	abs, rel, err := s.resolve(p)
	if err != nil {
		return "", err
	}
	entries, err := os.ReadDir(abs)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	n := 0
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() && skipDirs[name] {
			continue
		}
		if n == maxListEntries {
			fmt.Fprintf(&b, "… %d more\n", len(entries)-n)
			break
		}
		if e.IsDir() {
			name += "/"
		}
		b.WriteString(name + "\n")
		n++
	}
	if n == 0 {
		return rel + " is empty", nil
	}
	return b.String(), nil
}

func (s *Session) readFile(p string, from, to int) (string, error) {
	abs, rel, err := s.resolve(p)
	if err != nil {
		return "", err
	}
	if commitmsg.IsSecret(rel) && s.ask(Approval{Kind: "read-secret", Summary: "read " + rel + " (it looks like a secret)"}) != Allow {
		return "", errDenied
	}
	fi, err := os.Stat(abs)
	if err != nil {
		return "", err
	}
	if fi.IsDir() {
		return "", fmt.Errorf("%s is a folder: use list_dir", rel)
	}
	if fi.Size() > maxFileBytes {
		return "", fmt.Errorf("%s is %d bytes, too big to read", rel, fi.Size())
	}
	data, err := os.ReadFile(abs)
	if err != nil {
		return "", err
	}
	if !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
		return "", fmt.Errorf("%s is a binary file", rel)
	}
	lines := strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
	if from < 1 {
		from = 1
	}
	if to < from || to > len(lines) {
		to = len(lines)
	}
	if to-from+1 > maxReadLines {
		to = from + maxReadLines - 1
	}
	var b strings.Builder
	for i := from; i <= to && i <= len(lines); i++ {
		fmt.Fprintf(&b, "%4d│ %s\n", i, lines[i-1])
	}
	if to < len(lines) {
		fmt.Fprintf(&b, "… %d more lines (read_file with start_line %d)\n", len(lines)-to, to+1)
	}
	if strings.TrimSpace(string(data)) == "" {
		return rel + " is empty", nil
	}
	return b.String(), nil
}

func (s *Session) search(pattern, p string) (string, error) {
	if pattern == "" {
		return "", errors.New("pattern is empty")
	}
	re, err := regexp.Compile(pattern)
	if err != nil {
		re = regexp.MustCompile(regexp.QuoteMeta(pattern))
	}
	abs, _, err := s.resolve(p)
	if err != nil {
		return "", err
	}
	var out []string
	more := 0
	filepath.WalkDir(abs, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if skipDirs[d.Name()] && path != abs {
				return filepath.SkipDir
			}
			return nil
		}
		rel, _ := filepath.Rel(s.root, path)
		rel = filepath.ToSlash(rel)
		if commitmsg.IsSecret(rel) {
			return nil // never searched into a result
		}
		if fi, err := d.Info(); err != nil || fi.Size() > maxFileBytes {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil || !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
			return nil
		}
		for i, line := range strings.Split(string(data), "\n") {
			if re.MatchString(line) {
				if len(out) == maxMatches {
					more++
					continue
				}
				out = append(out, fmt.Sprintf("%s:%d: %s", rel, i+1, strings.TrimSpace(cut(line, 200))))
			}
		}
		return nil
	})
	if len(out) == 0 {
		return "no matches for " + pattern, nil
	}
	if more > 0 {
		out = append(out, fmt.Sprintf("… %d more matches", more))
	}
	return strings.Join(out, "\n"), nil
}

func (s *Session) editFile(p, old, neu string) (string, error) {
	abs, rel, err := s.resolve(p)
	if err != nil {
		return "", err
	}
	if err := writable(rel); err != nil {
		return "", err
	}
	data, err := os.ReadFile(abs)
	if err != nil {
		return "", fmt.Errorf("%v (use write_file to create a file)", err)
	}
	src := string(data)
	switch n := strings.Count(src, old); {
	case old == "":
		return "", errors.New("old_text is empty: use write_file to replace a whole file")
	case n == 0:
		return "", fmt.Errorf("old_text does not appear in %s; read_file it and copy the text exactly, indentation included", rel)
	case n > 1:
		return "", fmt.Errorf("old_text appears %d times in %s; include more of the surrounding lines so it matches once", n, rel)
	}
	out := strings.Replace(src, old, neu, 1)
	if s.ask(Approval{Kind: "edit", Summary: "edit " + rel, Detail: Diff(rel, src, out)}) != Allow {
		return "", errDenied
	}
	if err := os.WriteFile(abs, []byte(out), modeOf(abs)); err != nil {
		return "", err
	}
	s.changed[rel] = true
	return fmt.Sprintf("edited %s (%+d lines)", rel, strings.Count(out, "\n")-strings.Count(src, "\n")), nil
}

func (s *Session) writeFile(p, content string) (string, error) {
	abs, rel, err := s.resolve(p)
	if err != nil {
		return "", err
	}
	if err := writable(rel); err != nil {
		return "", err
	}
	old, readErr := os.ReadFile(abs)
	detail := Diff(rel, string(old), content)
	verb := "overwrite "
	if readErr != nil {
		verb = "create "
	}
	if s.ask(Approval{Kind: "write", Summary: verb + rel, Detail: detail}) != Allow {
		return "", errDenied
	}
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		return "", err
	}
	if err := os.WriteFile(abs, []byte(content), modeOf(abs)); err != nil {
		return "", err
	}
	s.changed[rel] = true
	return fmt.Sprintf("wrote %s (%d lines)", rel, strings.Count(content, "\n")+1), nil
}

func writable(rel string) error {
	first, _, _ := strings.Cut(rel, "/")
	if skipDirs[first] || rel == "." {
		return fmt.Errorf("%s is not a file the agent may write", rel)
	}
	return nil
}

func modeOf(abs string) fs.FileMode {
	if fi, err := os.Stat(abs); err == nil {
		return fi.Mode().Perm()
	}
	return 0o644
}

func (s *Session) runCommand(ctx context.Context, command string) (string, error) {
	command = strings.TrimSpace(command)
	if command == "" {
		return "", errors.New("command is empty")
	}
	if s.cfg.Commands != nil {
		prog := strings.Fields(command)[0]
		if !s.cfg.Commands(prog) {
			return "", fmt.Errorf("%s is not allowed here", prog)
		}
	}
	if s.ask(Approval{Kind: "command", Summary: "run: " + command}) != Allow {
		return "", errDenied
	}
	timeout := s.cfg.CommandTimeout
	if timeout <= 0 {
		timeout = 2 * time.Minute
	}
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(cctx, "sh", "-c", command)
	cmd.Dir = s.root
	cmd.Env = append(append(os.Environ(), "TERM=dumb", "NO_COLOR=1", "GIT_PAGER=cat", "PAGER=cat"), s.cfg.Env...)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Run()
	code := 0
	var exit *exec.ExitError
	switch {
	case errors.As(err, &exit):
		code = exit.ExitCode()
	case cctx.Err() == context.DeadlineExceeded:
		return headTail(out.String()), fmt.Errorf("timed out after %s", timeout)
	case err != nil:
		return "", err
	}
	// A command may change files; the transcript only needs to know it ran.
	return fmt.Sprintf("exit %d\n%s", code, headTail(out.String())), nil
}

// headTail keeps the start and the end of a long output: the command line
// echo and the final error are both where the information is.
func headTail(s string) string {
	if len(s) <= maxResultBytes {
		return s
	}
	h := maxResultBytes / 3
	return s[:h] + fmt.Sprintf("\n… %d bytes cut …\n", len(s)-maxResultBytes) + s[len(s)-(maxResultBytes-h):]
}

func cut(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

// Diff is a compact unified-style diff of two texts: changed lines with
// three lines of context, for approving an edit.
func Diff(name, a, b string) string {
	if a == b {
		return "(no change)"
	}
	al, bl := splitLines(a), splitLines(b)
	// Common prefix and suffix; the middle is the change. Small edits — the
	// only kind the agent should make — come out exact.
	p := 0
	for p < len(al) && p < len(bl) && al[p] == bl[p] {
		p++
	}
	sa, sb := len(al), len(bl)
	for sa > p && sb > p && al[sa-1] == bl[sb-1] {
		sa, sb = sa-1, sb-1
	}
	var out strings.Builder
	fmt.Fprintf(&out, "--- %s\n+++ %s\n@@ -%d +%d @@\n", name, name, p+1, p+1)
	from := max(0, p-3)
	for _, l := range al[from:p] {
		out.WriteString("  " + l + "\n")
	}
	for _, l := range al[p:sa] {
		out.WriteString("- " + l + "\n")
	}
	for _, l := range bl[p:sb] {
		out.WriteString("+ " + l + "\n")
	}
	for _, l := range al[sa:min(len(al), sa+3)] {
		out.WriteString("  " + l + "\n")
	}
	return out.String()
}

func splitLines(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(s, "\n"), "\n")
}

// Changed lists the files this session wrote, sorted.
func (s *Session) Changed() []string {
	out := make([]string, 0, len(s.changed))
	for p := range s.changed {
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}
