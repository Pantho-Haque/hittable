// Command exam tests a local model on hittable's three AI jobs — commit
// messages, inline code completion and .hit help — the way the app runs it.
// Run it from shellapp/:
//
//	go run ./cmd/exam models
//	go run ./cmd/exam run --model qwen3.5-0.8b
//	go run ./cmd/exam compare heuristic current qwen3.5-0.8b
//	go run ./cmd/exam try commit --model qwen3.5-0.8b
//
// See modellab/README.md.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/hittable/modellab/internal/exam"
	"github.com/hittable/modellab/internal/gitx"
	"github.com/hittable/modellab/internal/hitfile"
	"github.com/hittable/modellab/internal/jobs/codecomplete"
	"github.com/hittable/modellab/internal/jobs/commitmsg"
	"github.com/hittable/modellab/internal/jobs/reqassist"
	"github.com/hittable/modellab/internal/labhome"
)

const usage = `exam — test a local model on hittable's AI jobs

  exam models                              list the candidates in models.json
  exam fetch NAME                          download NAME from models.json (SHA checked) to models/NAME.gguf
  exam run --model NAME|FILE.gguf [flags]  score a model and record the run
      --task all|commit,fim,body,explain,agent  which jobs (default all)
      --limit N                              at most N cases per job
      --endpoint URL [--name NAME]           test a server that is already running
  exam compare NAME... CANDIDATE           side-by-side table + ship gates (last = candidate)
  exam try commit [--repo DIR]             draft a message for the staged changes
  exam try fim FILE:LINE[:COL]             complete at a cursor
  exam try body "INSTRUCTION" [--file X.hit]
  exam try explain --file X.hit            explain the response saved in a .hit
      (try takes --model or --endpoint too)
  exam validate                            check every eval set loads and every case is well formed
  exam build commits --repo DIR [--n 150] [--out FILE]
  exam build chronicle [--n 300] [--rows 3000] [--per-repo 6] [--out FILE]
  exam build fim --src DIR [--n 200] [--seed 1] [--out FILE]

The model "heuristic" means no model at all: the app's own commit draft.
Starting a model runs llama-server on this machine; it uses the pinned
runtime from ` + "`./lab setup`" + ` and stops when the command ends.
`

func main() {
	if len(os.Args) < 2 {
		fmt.Print(usage)
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	var err error
	switch os.Args[1] {
	case "models":
		err = cmdModels()
	case "run":
		err = cmdRun(ctx, os.Args[2:])
	case "fetch":
		err = cmdFetch(ctx, os.Args[2:])
	case "compare":
		err = cmdCompare(os.Args[2:])
	case "try":
		err = cmdTry(ctx, os.Args[2:])
	case "build":
		err = cmdBuild(ctx, os.Args[2:])
	case "validate":
		err = cmdValidate()
	case "-h", "--help", "help":
		fmt.Print(usage)
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n%s", os.Args[1], usage)
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "exam:", err)
		os.Exit(1)
	}
}

// labDir is the modellab folder (see internal/labhome).
func labDir() (string, error) {
	for _, d := range []string{labhome.Dir()} {
		if _, err := os.Stat(filepath.Join(d, "models", "models.json")); err == nil {
			return filepath.Abs(d)
		}
	}
	return "", errors.New("run from inside the modellab folder (or set MODELLAB_DIR): models/models.json not found")
}

func cmdModels() error {
	lab, err := labDir()
	if err != nil {
		return err
	}
	reg, err := exam.LoadRegistry(filepath.Join(lab, "models", "models.json"))
	if err != nil {
		return err
	}
	fmt.Printf("%-22s %-10s %9s  %-12s %s\n", "NAME", "ROLE", "SIZE", "LICENCE", "FILE")
	for _, m := range reg.Models {
		state := ""
		if _, err := os.Stat(filepath.Join(exam.CacheDir(), m.File)); err == nil {
			state = "  (downloaded)"
		}
		fmt.Printf("%-22s %-10s %8.2fG  %-12s %s%s\n", m.Name, m.Role, float64(m.Bytes)/1e9, m.License, m.File, state)
	}
	return nil
}

// target starts (or connects to) the model a command names.
func target(ctx context.Context, lab, model, endpoint, name string) (*exam.Target, error) {
	if endpoint != "" {
		if name == "" {
			name = "endpoint"
		}
		return exam.Connect(name, endpoint, model), nil
	}
	if model == "" {
		return nil, errors.New("--model or --endpoint is required")
	}
	if model == exam.Heuristic {
		return &exam.Target{Name: exam.Heuristic}, nil
	}
	reg, err := exam.LoadRegistry(filepath.Join(lab, "models", "models.json"))
	if err != nil {
		return nil, err
	}
	path, m, err := exam.Resolve(ctx, reg, model, progress())
	if err != nil {
		return nil, err
	}
	fmt.Fprintf(os.Stderr, "starting llama-server on %s …\n", filepath.Base(path))
	t, err := exam.Start(ctx, m.Name, path, m.SHA256)
	if err != nil {
		return nil, err
	}
	return t, nil
}

func progress() func(label string, done, total int64) {
	last := time.Time{}
	return func(label string, done, total int64) {
		if time.Since(last) < 500*time.Millisecond && done < total {
			return
		}
		last = time.Now()
		if total > 0 {
			fmt.Fprintf(os.Stderr, "\r%s  %.0f%%   ", label, float64(done)*100/float64(total))
		}
		if done == total {
			fmt.Fprintln(os.Stderr)
		}
	}
}

func cmdRun(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("run", flag.ExitOnError)
	model := fs.String("model", "", "model name in models.json, a .gguf path, or heuristic")
	endpoint := fs.String("endpoint", "", "test an OpenAI-compatible server that is already running")
	name := fs.String("name", "", "name to record an --endpoint run under")
	tasks := fs.String("task", "all", "all, or a comma list of commit, fim, body, explain, agent")
	limit := fs.Int("limit", 0, "at most N cases per job, spread evenly over the set (0 = all)")
	fs.Parse(args)

	lab, err := labDir()
	if err != nil {
		return err
	}
	t, err := target(ctx, lab, *model, *endpoint, *name)
	if err != nil {
		return err
	}
	defer t.Close()
	want := map[string]bool{}
	for _, x := range strings.Split(*tasks, ",") {
		want[strings.TrimSpace(x)] = true
	}
	all := want["all"]
	heuristic := t.Name == exam.Heuristic

	rep := exam.NewReport(t)
	var cases []exam.CaseResult
	tick := func(task string) func(i, n int) {
		return func(i, n int) { fmt.Fprintf(os.Stderr, "\r%-8s %d/%d   ", task, i+1, n) }
	}

	if all || want["commit"] {
		set, files, err := exam.ReadSets[exam.CommitCase](filepath.Join(lab, "exams", "commit"))
		if err != nil {
			return err
		}
		if len(set) > 0 {
			client := t.Client
			if heuristic {
				client = nil
			}
			s, cs, err := exam.RunCommits(ctx, client, exam.Sample(set, *limit), tick("commit"))
			fmt.Fprintln(os.Stderr)
			if err != nil {
				return err
			}
			rep.Commit, cases, rep.Sets = &s, append(cases, cs...), append(rep.Sets, rel(lab, files)...)
		}
	}
	if !heuristic && (all || want["fim"]) {
		set, files, err := exam.ReadSets[exam.FIMCase](filepath.Join(lab, "exams", "fim"))
		if err != nil {
			return err
		}
		if len(set) > 0 {
			s, cs := exam.RunFIM(ctx, t.Client, exam.Sample(set, *limit), tick("fim"))
			fmt.Fprintln(os.Stderr)
			rep.FIM, cases, rep.Sets = &s, append(cases, cs...), append(rep.Sets, rel(lab, files)...)
		}
	}
	if !heuristic && (all || want["body"]) {
		set, files, err := exam.ReadSets[exam.BodyCase](filepath.Join(lab, "exams", "body"))
		if err != nil {
			return err
		}
		if len(set) > 0 {
			s, cs := exam.RunBodies(ctx, t.Client, exam.Sample(set, *limit), tick("body"))
			fmt.Fprintln(os.Stderr)
			rep.Body, cases, rep.Sets = &s, append(cases, cs...), append(rep.Sets, rel(lab, files)...)
		}
	}
	if !heuristic && (all || want["explain"]) {
		set, files, err := exam.ReadSets[exam.ExplainCase](filepath.Join(lab, "exams", "explain"))
		if err != nil {
			return err
		}
		if len(set) > 0 {
			s, cs := exam.RunExplain(ctx, t.Client, exam.Sample(set, *limit), tick("explain"))
			fmt.Fprintln(os.Stderr)
			rep.Explain, cases, rep.Sets = &s, append(cases, cs...), append(rep.Sets, rel(lab, files)...)
		}
	}
	if !heuristic && (all || want["agent"]) {
		set, files, err := exam.ReadSets[exam.AgentCase](filepath.Join(lab, "exams", "agent"))
		if err != nil {
			return err
		}
		if len(set) > 0 {
			fmt.Fprintln(os.Stderr, "agent tasks run in throwaway folders; commands are limited to:", strings.Join(exam.AgentCommands, " "))
			s, cs := exam.RunAgent(ctx, t.Client, exam.Sample(set, *limit), tick("agent"))
			fmt.Fprintln(os.Stderr)
			rep.Agent, cases, rep.Sets = &s, append(cases, cs...), append(rep.Sets, rel(lab, files)...)
		}
	}
	rep.RSSBytes = t.RSS()

	path, err := rep.Save(filepath.Join(lab, "results"), cases)
	if err != nil {
		return err
	}
	fmt.Print(rep.Markdown())
	r, _ := filepath.Rel(lab, path)
	line := rep.Model
	if rep.SHA256 != "" {
		line += " (" + rep.SHA256[:12] + ")"
	}
	if err := exam.Journal(filepath.Join(lab, "JOURNAL.md"), "run", line+" · "+rep.Summary()+" → "+r); err != nil {
		return err
	}
	fmt.Printf("\nsaved %s (and .md, -cases.jsonl); logged in JOURNAL.md\n", r)
	return nil
}

func cmdCompare(args []string) error {
	if len(args) < 2 {
		return errors.New("compare needs at least two model names (the last is the candidate)")
	}
	lab, err := labDir()
	if err != nil {
		return err
	}
	latest, err := exam.LoadLatest(filepath.Join(lab, "results"))
	if err != nil {
		return err
	}
	var rs []exam.Report
	for _, a := range args {
		r, ok := latest[a]
		if !ok {
			return fmt.Errorf("no saved run for %q: exam run --model %s first", a, a)
		}
		rs = append(rs, r)
	}
	fmt.Print(exam.Table(rs))
	cand := rs[len(rs)-1]
	gates := exam.Gates(cand, rs[:len(rs)-1])
	fmt.Printf("\nShip gates for %s:\n", cand.Model)
	var summary []string
	for _, g := range gates {
		mark := "✓"
		if !g.Pass {
			mark = "✗"
		}
		fmt.Printf("  %s %-8s %s\n", mark, g.Task, g.Reason)
		summary = append(summary, mark+" "+g.Task)
	}
	return exam.Journal(filepath.Join(lab, "JOURNAL.md"), "compare",
		strings.Join(args[:len(args)-1], ", ")+" → "+cand.Model+": "+strings.Join(summary, " · "))
}

func cmdTry(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return errors.New("try commit | fim FILE:LINE[:COL] | body \"…\" | explain --file X.hit")
	}
	what, rest := args[0], args[1:]
	fs := flag.NewFlagSet("try", flag.ExitOnError)
	model := fs.String("model", "", "model name, .gguf path, or heuristic")
	endpoint := fs.String("endpoint", "", "a running OpenAI-compatible server")
	repo := fs.String("repo", ".", "repository whose staged changes to describe")
	file := fs.String("file", "", "a .hit file")
	var pos []string
	for len(rest) > 0 { // positional arguments may come before or after flags
		fs.Parse(rest)
		if fs.NArg() == 0 {
			break
		}
		pos, rest = append(pos, fs.Arg(0)), fs.Args()[1:]
	}
	lab, err := labDir()
	if err != nil {
		return err
	}
	t, err := target(ctx, lab, *model, *endpoint, "")
	if err != nil {
		return err
	}
	defer t.Close()
	start := time.Now()
	defer func() { fmt.Fprintf(os.Stderr, "\n(%s)\n", time.Since(start).Round(time.Millisecond)) }()

	switch what {
	case "commit":
		d, err := commitmsg.Collect(gitx.Open(*repo))
		if err != nil {
			return err
		}
		if len(d.Files) == 0 {
			return errors.New("nothing is staged")
		}
		rules := commitmsg.PlainRules()
		typ := ""
		if d.Convention {
			rules, typ = commitmsg.DefaultRules(), commitmsg.InferType(d)
		}
		opts := commitmsg.Options{Type: typ, Rules: rules}
		var msg commitmsg.Message
		if t.Client == nil {
			msg = commitmsg.Generate(d, opts)
		} else {
			msg, err = commitmsg.Draft(ctx, t.Client, d, opts)
			if err != nil {
				fmt.Fprintln(os.Stderr, "model:", err)
			}
		}
		fmt.Println(msg.String())
		fmt.Fprintf(os.Stderr, "\nsource: %s", map[commitmsg.Source]string{commitmsg.SourceModel: "model", commitmsg.SourceRepaired: "model (header repaired)", commitmsg.SourceHeuristic: "heuristic"}[msg.Source])
	case "fim":
		if len(pos) == 0 || t.Client == nil {
			return errors.New("try fim FILE:LINE[:COL] --model NAME")
		}
		path, line, col, err := cursor(pos[0])
		if err != nil {
			return err
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		lines := strings.SplitAfter(string(b), "\n")
		if line < 1 || line > len(lines) {
			return fmt.Errorf("%s has %d lines", path, len(lines))
		}
		at := 0
		for _, l := range lines[:line-1] {
			at += len(l)
		}
		cur := strings.TrimRight(lines[line-1], "\n")
		if col <= 0 || col > len(cur)+1 {
			col = len(cur) + 1
		}
		at += col - 1
		src := string(b)
		resp, err := t.Client.Complete(ctx, codecomplete.Request(codecomplete.Context{Path: path, Prefix: src[:at], Suffix: src[at:]}))
		if err != nil {
			return err
		}
		fmt.Printf("%s\x1b[2m%s\x1b[0m\n", cur[:col-1], codecomplete.Clean(resp.Text, src[at:]))
	case "body":
		if len(pos) == 0 || t.Client == nil {
			return errors.New(`try body "INSTRUCTION" [--file X.hit] --model NAME`)
		}
		in := reqassist.BodyInput{Instruction: strings.Join(pos, " "), Method: "POST"}
		if *file != "" {
			h, keys, err := readHit(*file)
			if err != nil {
				return err
			}
			in.Method, in.URL, in.Headers, in.EnvKeys = h.Method, h.URL, h.Headers, keys
			in.ContentType = h.Headers["Content-Type"]
		}
		resp, err := t.Client.Complete(ctx, reqassist.BodyRequest(in))
		if err != nil {
			return err
		}
		body, err := reqassist.ParseBody(resp.Text)
		if err != nil {
			fmt.Println(resp.Text)
			return err
		}
		fmt.Println(body)
	case "explain":
		if *file == "" || t.Client == nil {
			return errors.New("try explain --file X.hit --model NAME (the .hit must have a saved response)")
		}
		h, _, err := readHit(*file)
		if err != nil {
			return err
		}
		if h.Response == nil {
			return errors.New("that .hit has no saved response: send it in hittable first")
		}
		data, _ := jsonText(h.Response.Data)
		resp, err := t.Client.Complete(ctx, reqassist.ExplainRequest(reqassist.ExplainInput{
			Method: h.Method, URL: h.URL, Status: h.Response.Status, StatusText: h.Response.StatusText,
			Headers: h.Response.Headers, Body: data,
		}))
		if err != nil {
			return err
		}
		fmt.Println(strings.TrimSpace(resp.Text))
	default:
		return fmt.Errorf("unknown try %q", what)
	}
	return nil
}

func cmdBuild(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return errors.New("build commits | chronicle | fim")
	}
	lab, err := labDir()
	if err != nil {
		return err
	}
	what := args[0]
	fs := flag.NewFlagSet("build", flag.ExitOnError)
	n := fs.Int("n", 0, "number of cases")
	repo := fs.String("repo", "..", "repository (commits)")
	src := fs.String("src", ".", "source tree (fim)")
	seed := fs.Int64("seed", 1, "random seed (fim)")
	rows := fs.Int("rows", 3000, "dataset rows to read, in windows of 100 spread over the split (chronicle)")
	perRepo := fs.Int("per-repo", 6, "at most this many cases per repository (chronicle)")
	offset := fs.Int("offset", 0, "first dataset row (chronicle)")
	out := fs.String("out", "", "output .jsonl")
	fs.Parse(args[1:])

	switch what {
	case "commits":
		cases, err := exam.BuildCommitsFromRepo(*repo, orInt(*n, 150))
		if err != nil {
			return err
		}
		return save(orStr(*out, filepath.Join(lab, "exams", "commit", "local.jsonl")), cases)
	case "chronicle":
		fmt.Fprintln(os.Stderr, "reading CommitChronicle (test split) from the Hugging Face dataset viewer …")
		cases, err := exam.BuildChronicle(ctx, "test", *offset, *rows, orInt(*n, 300), *perRepo)
		if err != nil {
			return err
		}
		return save(orStr(*out, filepath.Join(lab, "exams", "commit", "chronicle.jsonl")), cases)
	case "fim":
		cases, err := exam.BuildFIM(*src, orInt(*n, 200), *seed)
		if err != nil {
			return err
		}
		return save(orStr(*out, filepath.Join(lab, "exams", "fim", "local.jsonl")), cases)
	}
	return fmt.Errorf("unknown build %q", what)
}

func save[T any](path string, vs []T) error {
	if err := exam.WriteJSONL(path, vs); err != nil {
		return err
	}
	fmt.Printf("wrote %d cases to %s\n", len(vs), path)
	return nil
}

func cursor(s string) (path string, line, col int, err error) {
	parts := strings.Split(s, ":")
	if len(parts) < 2 {
		return "", 0, 0, fmt.Errorf("want FILE:LINE[:COL], got %q", s)
	}
	path = parts[0]
	if line, err = strconv.Atoi(parts[1]); err != nil {
		return "", 0, 0, err
	}
	if len(parts) > 2 {
		col, _ = strconv.Atoi(parts[2])
	}
	return path, line, col, nil
}

// readHit loads a .hit file and the key names of the env.json beside it.
func readHit(path string) (*hitfile.HitFile, []string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, err
	}
	h, err := hitfile.Parse(b)
	if err != nil {
		return nil, nil, err
	}
	var keys []string
	for dir := filepath.Dir(path); ; dir = filepath.Dir(dir) {
		env := filepath.Join(dir, "env.json")
		if filepath.Base(dir) != "hittable" {
			env = filepath.Join(dir, "hittable", "env.json")
		}
		if _, err := os.Stat(env); err == nil {
			for k := range hitfile.LoadEnv(env) {
				keys = append(keys, k)
			}
			break
		}
		if filepath.Dir(dir) == dir {
			break
		}
	}
	return h, keys, nil
}

func jsonText(v any) (string, error) {
	if s, ok := v.(string); ok {
		return s, nil
	}
	b, err := json.MarshalIndent(v, "", "  ")
	return string(b), err
}

func rel(lab string, files []string) []string {
	var out []string
	for _, f := range files {
		r, _ := filepath.Rel(lab, f)
		out = append(out, r)
	}
	return out
}

func orInt(v, d int) int {
	if v > 0 {
		return v
	}
	return d
}

func orStr(v, d string) string {
	if v != "" {
		return v
	}
	return d
}

func cmdValidate() error {
	lab, err := labDir()
	if err != nil {
		return err
	}
	dir := func(task string) string { return filepath.Join(lab, "exams", task) }
	bad := 0
	report := func(task string, n int, files []string, err error) {
		if err != nil {
			fmt.Printf("✗ %-8s %v\n", task, err)
			bad++
			return
		}
		fmt.Printf("✓ %-8s %4d cases  %s\n", task, n, strings.Join(rel(lab, files), ", "))
	}
	cs, f, err := exam.ReadSets[exam.CommitCase](dir("commit"))
	report("commit", len(cs), f, err)
	fs, f, err := exam.ReadSets[exam.FIMCase](dir("fim"))
	report("fim", len(fs), f, err)
	bs, f, err := exam.ReadSets[exam.BodyCase](dir("body"))
	if err == nil {
		err = uniqueIDs(bs, func(c exam.BodyCase) string { return c.ID })
	}
	if err == nil {
		for _, c := range bs {
			if c.Instruction == "" || len(c.ExpectKeys) == 0 {
				err = fmt.Errorf("%s: instruction and expectKeys are required", c.ID)
				break
			}
		}
	}
	report("body", len(bs), f, err)
	es, f, err := exam.ReadSets[exam.ExplainCase](dir("explain"))
	if err == nil {
		err = uniqueIDs(es, func(c exam.ExplainCase) string { return c.ID })
	}
	if err == nil {
		for _, c := range es {
			if c.Status == 0 || len(c.Mentions) == 0 {
				err = fmt.Errorf("%s: status and mentions are required", c.ID)
				break
			}
		}
	}
	report("explain", len(es), f, err)
	as, f, err := exam.ReadSets[exam.AgentCase](dir("agent"))
	if err == nil {
		err = uniqueIDs(as, func(c exam.AgentCase) string { return c.ID })
	}
	if err == nil {
		for _, c := range as {
			if err = c.Validate(); err != nil {
				break
			}
		}
	}
	report("agent", len(as), f, err)
	if bad > 0 {
		return fmt.Errorf("%d set(s) have problems", bad)
	}
	return nil
}

func uniqueIDs[T any](cs []T, id func(T) string) error {
	seen := map[string]bool{}
	for _, c := range cs {
		if seen[id(c)] {
			return fmt.Errorf("duplicate id %q", id(c))
		}
		seen[id(c)] = true
	}
	return nil
}

// cmdFetch downloads a registered model (checksum checked) and gives it a
// plain name, models/NAME.gguf, as a hard link: no second copy on disk.
func cmdFetch(ctx context.Context, args []string) error {
	if len(args) != 1 {
		return errors.New("usage: exam fetch NAME (a name from models/models.json)")
	}
	lab, err := labDir()
	if err != nil {
		return err
	}
	reg, err := exam.LoadRegistry(filepath.Join(lab, "models", "models.json"))
	if err != nil {
		return err
	}
	path, m, err := exam.Resolve(ctx, reg, args[0], progress())
	if err != nil {
		return err
	}
	named := filepath.Join(filepath.Dir(path), m.Name+".gguf")
	if named != path {
		if _, err := os.Stat(named); os.IsNotExist(err) {
			if err := os.Link(path, named); err != nil {
				return err
			}
		}
	}
	fmt.Println("saved", named)
	return nil
}
