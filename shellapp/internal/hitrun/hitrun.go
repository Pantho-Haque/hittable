// Package hitrun sends .hit files without the UI: `hittable run` today, the
// MCP server's run tool next. It resolves each file against the closest
// hittable/env.json (env.local.json on top), keeps the production guard, and
// reports what happened in a shape that is safe to print for another tool.
package hitrun

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/hittable/shellapp/internal/hitfile"
)

// Collect expands files, folders (every .hit under them, in path order) and
// glob patterns into the list of .hit files to run, in the order given.
// A file listed twice runs once, at its first position.
func Collect(args []string) ([]string, error) {
	var out []string
	seen := map[string]bool{}
	add := func(p string) {
		if abs, err := filepath.Abs(p); err == nil && !seen[abs] {
			seen[abs] = true
			out = append(out, p)
		}
	}
	for _, arg := range args {
		matches := []string{arg}
		if strings.ContainsAny(arg, "*?[") { // a pattern the shell left alone (quoted, or no match there)
			m, err := filepath.Glob(arg)
			if err != nil {
				return nil, fmt.Errorf("bad pattern %q: %w", arg, err)
			}
			if len(m) == 0 {
				return nil, fmt.Errorf("%s: no files match", arg)
			}
			matches = m
		}
		for _, p := range matches {
			fi, err := os.Stat(p)
			if err != nil {
				return nil, err
			}
			if !fi.IsDir() {
				if !isHit(p) {
					return nil, fmt.Errorf("%s: not a .hit file", p)
				}
				add(p)
				continue
			}
			var found []string
			err = filepath.WalkDir(p, func(path string, d fs.DirEntry, err error) error {
				if err != nil {
					return err
				}
				if d.IsDir() && path != p && strings.HasPrefix(d.Name(), ".") {
					return filepath.SkipDir
				}
				if !d.IsDir() && isHit(path) {
					found = append(found, path)
				}
				return nil
			})
			if err != nil {
				return nil, err
			}
			sort.Strings(found)
			for _, f := range found {
				add(f)
			}
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("no .hit files in %s", strings.Join(args, " "))
	}
	return out, nil
}

func isHit(p string) bool { return strings.EqualFold(filepath.Ext(p), ".hit") }

// Options apply to every file in a run.
type Options struct {
	Vars            map[string]string // --var overrides, on top of env.json + env.local.json
	AllowProduction bool              // send state-changing methods to a production env
	Save            bool              // write the response into the .hit file, like the app's send
	// Confirm, when set, decides a state-changing request to a production env
	// that AllowProduction does not already allow: nil sends it, an error is
	// the reason it is refused.
	Confirm func(ctx context.Context, method, url string) error
	// ConfineDir, when set, refuses @file uploads that resolve (symlinks
	// followed) outside it, so a .hit file cannot send ~/.ssh/id_rsa.
	ConfineDir string
}

// Result is one file's outcome. Err is set when nothing came back (bad file,
// refused, network error); a 4xx/5xx is a Response with Ok false.
type Result struct {
	Path        string
	Method      string
	URL         string // resolved, with secrets redacted
	Response    *hitfile.Response
	UnknownVars []string
	// Captured names the variables this response wrote to env.local.json
	// (the values are never reported); CaptureWarnings says why other
	// capture rules produced nothing, "NAME: reason".
	Captured        []string
	CaptureWarnings []string
	Err             error
	redact          func(string) string
}

// Passed reports a 2xx response.
func (r *Result) Passed() bool { return r.Err == nil && r.Response != nil && r.Response.Ok }

// Redact replaces every env.local.json value in s with «KEY», so printing a
// response never hands a secret to whatever reads the output.
func (r *Result) Redact(s string) string {
	if r.redact == nil {
		return s
	}
	return r.redact(s)
}

// Run sends one .hit file.
func Run(ctx context.Context, path string, opt Options) *Result {
	res := &Result{Path: path}
	data, err := os.ReadFile(path)
	if err != nil {
		res.Err = err
		return res
	}
	h, err := hitfile.Parse(data)
	if err != nil {
		res.Err = fmt.Errorf("not valid .hit JSON: %w", err)
		return res
	}
	res.Method = strings.ToUpper(strings.TrimSpace(h.Method))
	if res.Method == "" {
		res.Method = "GET"
	}

	dir := filepath.Dir(path)
	env := map[string]string{}
	envPath := hitfile.FindEnv(dir)
	if envPath != "" {
		env = hitfile.LoadEnv(envPath)
		res.redact = Redactor(envPath)
	}
	for k, v := range opt.Vars {
		env[k] = v
	}
	res.URL = res.Redact(hitfile.Resolve(h, env).FullURL())
	if strings.TrimSpace(h.URL) == "" {
		res.Err = fmt.Errorf("url is empty")
		return res
	}
	res.UnknownVars = hitfile.UnknownVars(h, env)

	if hitfile.NeedsConfirmation(res.Method, env) && !opt.AllowProduction {
		if opt.Confirm == nil {
			res.Err = fmt.Errorf("production environment (%s=true): refusing to send %s without --yes", hitfile.ProductionVar, res.Method)
			return res
		}
		if err := opt.Confirm(ctx, res.Method, res.URL); err != nil {
			res.Err = err
			return res
		}
	}

	if opt.ConfineDir != "" {
		if err := confineUploads(h, env, dir, opt.ConfineDir); err != nil {
			res.Err = err
			return res
		}
	}

	send := *h
	send.Response = nil
	resp, err := hitfile.ExecuteAndCaptureContext(ctx, &send, env, dir)
	if err != nil {
		res.Err = err
		return res
	}
	res.Response = resp
	res.capture(h, envPath)

	if opt.Save {
		h.Response = resp
		if err := os.WriteFile(path, hitfile.Marshal(h), 0o644); err != nil {
			res.Err = fmt.Errorf("sent, but saving the response failed: %w", err)
		}
	}
	return res
}

// capture applies the file's capture rules and saves what they yield into
// env.local.json, where the next file in the run (and every other tool)
// reads it. The redactor is rebuilt so the new values are hidden too — the
// response that carried a token is about to be printed.
func (r *Result) capture(h *hitfile.HitFile, envPath string) {
	cr := hitfile.ApplyCapture(h.Capture, r.Response)
	r.CaptureWarnings = cr.Warnings
	if len(cr.Values) == 0 {
		return
	}
	if envPath == "" {
		r.CaptureWarnings = append(r.CaptureWarnings, "no hittable/env.json above this file, so "+strings.Join(cr.Names(), ", ")+" could not be saved")
		return
	}
	if err := hitfile.MergeLocalEnv(envPath, cr.Values); err != nil {
		r.CaptureWarnings = append(r.CaptureWarnings, err.Error())
		return
	}
	r.Captured = cr.Names()
	r.redact = Redactor(envPath)
}

// Redactor hides the values of the env.local.json beside envPath, as «KEY».
// It returns the text unchanged when there is nothing to hide.
func Redactor(envPath string) func(string) string {
	if r := redactor(hitfile.LocalEnv(envPath)); r != nil {
		return r
	}
	return func(s string) string { return s }
}

// redactor replaces local values longest first, so a value that contains
// another is replaced whole. Values under 4 characters are left alone: "1" or
// "dev" would mangle ordinary text without protecting anything.
func redactor(local map[string]string) func(string) string {
	type kv struct{ k, v string }
	var pairs []kv
	for k, v := range local {
		if len(v) >= 4 {
			pairs = append(pairs, kv{k, v})
		}
	}
	if len(pairs) == 0 {
		return nil
	}
	sort.Slice(pairs, func(i, j int) bool { return len(pairs[i].v) > len(pairs[j].v) })
	var args []string
	for _, p := range pairs {
		args = append(args, p.v, "«"+p.k+"»")
	}
	r := strings.NewReplacer(args...)
	return r.Replace
}

// confineUploads refuses a body whose @file references resolve outside dir.
func confineUploads(h *hitfile.HitFile, env map[string]string, baseDir, dir string) error {
	r := hitfile.Resolve(h, env)
	refs, err := hitfile.ParseFileRefs(r.Body, hitfile.ContentType(r.Headers))
	if err != nil {
		return err
	}
	for _, f := range refs.Files() {
		if !Within(dir, hitfile.ResolvePath(baseDir, f.Path)) {
			return fmt.Errorf("upload %s is outside %s; refused", f.Path, dir)
		}
	}
	return nil
}

// Within reports whether p, with symlinks resolved as far as it exists, is
// dir or inside it.
func Within(dir, p string) bool {
	rel, err := filepath.Rel(RealPath(dir), RealPath(p))
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

// RealPath is p made absolute with every symlink in its existing part
// resolved; the part that does not exist yet is joined on as written.
func RealPath(p string) string {
	p, _ = filepath.Abs(p)
	rest := ""
	for {
		if real, err := filepath.EvalSymlinks(p); err == nil {
			return filepath.Join(real, rest)
		}
		parent := filepath.Dir(p)
		if parent == p {
			return filepath.Join(p, rest)
		}
		rest = filepath.Join(filepath.Base(p), rest)
		p = parent
	}
}
