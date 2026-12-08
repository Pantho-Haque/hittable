package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/hittable/shellapp/internal/hitrun"
)

var (
	flagRunJSON    bool
	flagRunVars    []string
	flagRunMaxBody int
	flagRunHeaders bool
	flagRunSave    bool
	flagRunYes     bool
	flagRunBail    bool
)

// exitCode ends the process with a code and no "error:" line: the output
// already said what went wrong. 1 = a request failed, 2 = nothing to run.
type exitCode int

func (e exitCode) Error() string { return fmt.Sprintf("exit status %d", int(e)) }

var runCmd = &cobra.Command{
	Use:   "run <file.hit | folder | pattern>...",
	Short: "Send .hit requests without the UI and print the responses",
	Long: `Send one or more .hit requests and print each response, then a summary.

  hittable run hittable/users/create.hit        one request
  hittable run hittable/users/                  every .hit under users/, in path order
  hittable run 'hittable/users/*.hit'           a pattern (quote it to let hittable expand it)
  hittable run hittable/auth/login.hit hittable/users/   in the order given
  hittable run hittable/ --json                 one JSON object per line, for scripts and AI agents
  hittable run hittable/ --var BASE_URL=http://localhost:4000

Variables come from the closest hittable/env.json above each file, with
env.local.json on top, then --var. Values from env.local.json are printed as
«KEY», never in full. Requests run one at a time.

A .hit file's "capture" rules ({"TOKEN": "$.data.token"}, "header:Name",
"cookie:name") save values from a 2xx response into env.local.json, so later
files in the same run — and every later run — use <<TOKEN>>. Log in first:

  hittable run hittable/auth/login.hit hittable/users/

A request passes when it returns 2xx. Exit status: 0 all passed, 1 any failed,
2 no .hit files found or bad arguments.

An environment with HITTABLE_PRODUCTION=true refuses POST, PUT, PATCH and
DELETE unless --yes is given. Responses are not written back to the .hit files
unless --save is given.`,
	Args: cobra.MinimumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		files, err := hitrun.Collect(args)
		if err != nil {
			fmt.Fprintln(os.Stderr, "error:", err)
			return exitCode(2)
		}
		vars := map[string]string{}
		for _, kv := range flagRunVars {
			k, v, ok := strings.Cut(kv, "=")
			if !ok || strings.TrimSpace(k) == "" {
				fmt.Fprintf(os.Stderr, "error: --var %q: want KEY=VALUE\n", kv)
				return exitCode(2)
			}
			vars[strings.TrimSpace(k)] = v
		}
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
		defer stop()
		opt := hitrun.Options{Vars: vars, AllowProduction: flagRunYes, Save: flagRunSave}
		return runFiles(ctx, cmd.OutOrStdout(), files, opt)
	},
}

func runFiles(ctx context.Context, out io.Writer, files []string, opt hitrun.Options) error {
	start := time.Now()
	passed, failed := 0, 0
	for _, f := range files {
		if ctx.Err() != nil {
			break
		}
		res := hitrun.Run(ctx, f, opt)
		res.Path = displayPath(f)
		if flagRunJSON {
			writeJSONLine(out, resultJSON(res))
		} else {
			printResult(out, res)
		}
		if res.Passed() {
			passed++
		} else {
			failed++
			if flagRunBail {
				break
			}
		}
	}
	skipped := len(files) - passed - failed
	ms := time.Since(start).Milliseconds()
	if flagRunJSON {
		writeJSONLine(out, map[string]any{"type": "summary", "total": len(files), "passed": passed, "failed": failed, "skipped": skipped, "durationMs": ms})
	} else {
		line := fmt.Sprintf("%d %s · %d passed · %d failed", len(files), plural(len(files), "request"), passed, failed)
		if skipped > 0 {
			line += fmt.Sprintf(" · %d skipped", skipped)
		}
		fmt.Fprintf(out, "%s · %d ms\n", line, ms)
	}
	if failed > 0 || skipped > 0 {
		return exitCode(1)
	}
	return nil
}

func printResult(out io.Writer, r *hitrun.Result) {
	head := fmt.Sprintf("%-6s %s", r.Method, r.Path)
	if r.Err != nil && r.Response == nil {
		fmt.Fprintf(out, "%s  ✗ %s\n", head, r.Redact(r.Err.Error()))
	} else {
		mark := "✓"
		if !r.Response.Ok {
			mark = "✗"
		}
		fmt.Fprintf(out, "%s  %s %d %s · %d ms · %s\n", head, mark, r.Response.Status, r.Response.StatusText, r.Response.DurationMs, humanBytes(int64(r.Response.SizeBytes)))
		if r.Err != nil { // sent, but --save failed
			fmt.Fprintf(out, "  ! %s\n", r.Err)
		}
	}
	for _, v := range r.UnknownVars {
		fmt.Fprintf(out, "  ! unknown <<%s>> sent as written\n", v)
	}
	if len(r.Captured) > 0 {
		fmt.Fprintf(out, "  captured %s → env.local.json\n", strings.Join(r.Captured, ", "))
	}
	for _, w := range r.CaptureWarnings {
		fmt.Fprintf(out, "  ! capture %s\n", w)
	}
	if r.Response == nil {
		fmt.Fprintln(out)
		return
	}
	if flagRunHeaders {
		keys := make([]string, 0, len(r.Response.Headers))
		for k := range r.Response.Headers {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			fmt.Fprintf(out, "%s: %s\n", k, r.Redact(r.Response.Headers[k]))
		}
		fmt.Fprintln(out)
	}
	if body, more := renderBody(r); body != "" {
		fmt.Fprintln(out, body)
		if more > 0 {
			fmt.Fprintf(out, "… %s more (--max-body 0 shows all)\n", humanBytes(int64(more)))
		}
	}
	fmt.Fprintln(out)
}

// renderBody is the response body as text — indented JSON, or the text as
// received — redacted and cut at --max-body. more is how many bytes were cut.
func renderBody(r *hitrun.Result) (body string, more int) {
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
	if flagRunMaxBody > 0 && len(body) > flagRunMaxBody {
		cut := flagRunMaxBody
		for cut > 0 && !utf8Start(body[cut]) { // never split a character
			cut--
		}
		return body[:cut], len(body) - cut
	}
	return body, 0
}

func utf8Start(b byte) bool { return b&0xC0 != 0x80 }

// resultJSON is one --json line. body is the parsed JSON when it fits in
// --max-body, otherwise the cut text with bodyTruncated set.
func resultJSON(r *hitrun.Result) map[string]any {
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
	body, more := renderBody(r)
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

func writeJSONLine(out io.Writer, v any) {
	enc := json.NewEncoder(out)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
}

// displayPath shows a file relative to the working directory when it is
// under it, so output reads like the command that was typed.
func displayPath(p string) string {
	abs, err := filepath.Abs(p)
	if err != nil {
		return p
	}
	if wd, err := os.Getwd(); err == nil {
		if rel, err := filepath.Rel(wd, abs); err == nil && !strings.HasPrefix(rel, "..") {
			return filepath.ToSlash(rel)
		}
	}
	return abs
}

func plural(n int, word string) string {
	if n == 1 {
		return word
	}
	return word + "s"
}

func init() {
	f := runCmd.Flags()
	f.BoolVar(&flagRunJSON, "json", false, "print one JSON object per request and a summary line (for scripts and AI agents)")
	f.StringArrayVar(&flagRunVars, "var", nil, "set a variable, KEY=VALUE, over env.json and env.local.json (repeatable)")
	f.IntVar(&flagRunMaxBody, "max-body", 16000, "print at most this many bytes of each body; 0 prints all")
	f.BoolVar(&flagRunHeaders, "headers", false, "also print response headers")
	f.BoolVar(&flagRunSave, "save", false, "write each response into its .hit file, as the app's send does")
	f.BoolVarP(&flagRunYes, "yes", "y", false, "send state-changing requests to a HITTABLE_PRODUCTION environment")
	f.BoolVar(&flagRunBail, "bail", false, "stop at the first request that fails")
	rootCmd.AddCommand(runCmd)
}
