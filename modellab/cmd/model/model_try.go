package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/hittable/modellab/internal/gitx"
	"github.com/hittable/modellab/internal/jobs/codecomplete"
	"github.com/hittable/modellab/internal/jobs/commitmsg"
	"github.com/hittable/modellab/internal/jobs/reqassist"
	"github.com/hittable/modellab/internal/labhome"
	"github.com/hittable/modellab/internal/llm"
	"github.com/hittable/modellab/internal/runner"
)

// serve / ask / test: run the model yourself, the way the app runs it, on the
// published model, the MODELLAB_GGUF override, or any --gguf file.

var (
	flagTryGGUF string
	flagTryPort int
	flagTryRepo string
	flagTryCtx  int
)

var modelServeCmd = &cobra.Command{
	Use:   "serve",
	Short: "Run the model as a local API you can call (curl, a .hit file, any OpenAI client)",
	Long: `Starts llama-server on 127.0.0.1 with the model the app would use, and keeps it
running until ctrl+c. It speaks the OpenAI chat API plus llama.cpp's /infill,
so you can call it from curl, from a .hit request in hittable, or point another
hittable at it with MODELLAB_ENDPOINT.

  model serve                       the published model (or MODELLAB_GGUF)
  model serve --gguf models/X.gguf      any GGUF file
  model serve --port 8090`,
	Args:          cobra.NoArgs,
	SilenceUsage:  true,
	SilenceErrors: true,
	RunE:          runModelServe,
}

var modelAskCmd = &cobra.Command{
	Use:           "ask PROMPT",
	Short:         "Send one prompt to the model and print the answer",
	Args:          cobra.MinimumNArgs(1),
	SilenceUsage:  true,
	SilenceErrors: true,
	RunE:          runModelAsk,
}

var modelTestCmd = &cobra.Command{
	Use:   "test",
	Short: "Run each of the model's jobs once and show what it produced",
	Long: `Starts the model privately and runs the app's own prompts once each:

  commit     a message for the staged changes in --repo (or a built-in sample change)
  complete   an inline suggestion inside a Go function
  body       a JSON request body from one line
  explain    what a 401 response means

It prints every answer with its time, then the server's memory and speed.
For scored runs over every exam case use ./lab exam NAME.`,
	Args:          cobra.NoArgs,
	SilenceUsage:  true,
	SilenceErrors: true,
	RunE:          runModelTest,
}

// tryModel is the GGUF serve/ask/test run: --gguf, MODELLAB_GGUF, then the
// installed published model.
func tryModel() (string, error) {
	if fi, err := os.Stat(runner.ServerPath()); err != nil || fi.IsDir() {
		return "", errors.New("the llama.cpp runtime is not installed: run `./lab setup` first (about 11 MB)")
	}
	for _, p := range []string{flagTryGGUF, runner.OverridePath()} {
		if p == "" {
			continue
		}
		abs, _ := filepath.Abs(p)
		if fi, err := os.Stat(abs); err != nil || fi.IsDir() {
			return "", fmt.Errorf("no model file at %s\n\n%s", abs, getAModel)
		}
		return abs, nil
	}
	if p := labhome.Model(runner.ModelFileName); runner.ModelPublished() {
		if _, err := os.Stat(p); err == nil {
			return p, nil
		}
		return "", errors.New("the model is not downloaded: run `./lab setup`, or pass --gguf FILE")
	}
	return "", fmt.Errorf("the hittable model is not published yet (%s): pass --gguf with a model file.\n\n%s", runner.ModelRepo, getAModel)
}

// getAModel says where a model file comes from while hittable's own is not
// published: the untuned base it is trained from (Apache-2.0, 533 MB).
const getAModel = `To try the commands now, download the untuned base model (533 MB, Apache-2.0):
  curl -L -o ~/Downloads/qwen3.5-0.8b.gguf \
    https://huggingface.co/unsloth/Qwen3.5-0.8B-GGUF/resolve/6ab461498e2023f6e3c1baea90a8f0fe38ab64d0/Qwen3.5-0.8B-Q4_K_M.gguf
  ./lab ask qwen3.5-0.8b "explain HTTP 409 in one sentence"

After training and packaging, each version is models/NAME-q4_k_m.gguf.`

// start runs a private server on path and returns a client for it.
func start(ctx context.Context, path string, port, ctxSize int) (*runner.Supervisor, *llm.HTTPClient, string, error) {
	fmt.Fprintf(os.Stderr, "  starting llama-server with %s …\n", filepath.Base(path))
	s := runner.NewPrivateOn(path, port)
	s.SetContextSize(ctxSize)
	ep, err := s.Endpoint(ctx)
	if err != nil {
		s.Close()
		return nil, nil, "", fmt.Errorf("%w (log: %s)", err, runner.LogPath())
	}
	return s, llm.New(llm.Config{Endpoint: s.Endpoint, Timeout: 2 * time.Minute, FastTimeout: 30 * time.Second}), ep, nil
}

func modelOrHint(string) (string, error) { return tryModel() }

func runModelServe(*cobra.Command, []string) error {
	path, err := modelOrHint("serve")
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	s, _, ep, err := start(ctx, path, flagTryPort, flagTryCtx)
	if err != nil {
		return err
	}
	defer s.Close()
	pid, _, _ := s.Running()
	fmt.Printf(`
  Serving %s
  %s   (pid %d · log %s)

  Chat (OpenAI-compatible):
    curl -s %s/v1/chat/completions -H 'Content-Type: application/json' \
      -d '{"messages":[{"role":"user","content":"Say hello"}],"chat_template_kwargs":{"enable_thinking":false}}'

  Inline completion (what the editor sends):
    curl -s %s/infill -H 'Content-Type: application/json' \
      -d '{"input_prefix":"func add(a, b int) int {\n\treturn ","input_suffix":"\n}\n","n_predict":32}'

  Use it from another hittable:  MODELLAB_ENDPOINT=%s hittable
  Any OpenAI client:             base URL %s/v1

  ctrl+c stops it.
`, filepath.Base(path), ep, pid, runner.LogPath(), ep, ep, ep, ep)
	<-ctx.Done()
	fmt.Fprintln(os.Stderr, "\n  stopped.")
	return nil
}

func runModelAsk(_ *cobra.Command, args []string) error {
	path, err := modelOrHint("ask")
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	s, client, _, err := start(ctx, path, 0, 0)
	if err != nil {
		return err
	}
	defer s.Close()
	t := time.Now()
	resp, err := client.Stream(ctx, llm.Request{
		Messages:    []llm.Message{{Role: llm.RoleUser, Content: strings.Join(args, " ")}},
		MaxTokens:   600,
		Temperature: 0.2,
		NoThinking:  true,
	}, func(c llm.Chunk) { fmt.Print(c.Text) })
	fmt.Println()
	if err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "\n  %s · %s\n", time.Since(t).Round(time.Millisecond), speed(resp))
	return nil
}

func speed(r *llm.Response) string {
	if r == nil || r.CompletionTokens == 0 || r.Total == 0 {
		return ""
	}
	return fmt.Sprintf("%d tokens · %.0f tokens/s", r.CompletionTokens, float64(r.CompletionTokens)/r.Total.Seconds())
}

func runModelTest(*cobra.Command, []string) error {
	path, err := modelOrHint("test")
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	s, client, _, err := start(ctx, path, 0, 0)
	if err != nil {
		return err
	}
	defer s.Close()

	passed, total := 0, 0
	check := func(name string, run func() (string, bool, error)) {
		total++
		t := time.Now()
		out, ok, err := run()
		mark := "✓"
		if err != nil || !ok {
			mark = "✗"
		} else {
			passed++
		}
		fmt.Printf("\n%s %s  (%s)\n", mark, name, time.Since(t).Round(time.Millisecond))
		if err != nil {
			fmt.Printf("    error: %v\n", err)
		}
		for _, l := range strings.Split(strings.TrimRight(out, "\n"), "\n") {
			fmt.Println("    " + l)
		}
	}

	check("commit message", func() (string, bool, error) {
		d, cleanup, err := commitDigest(flagTryRepo)
		if err != nil {
			return "", false, err
		}
		defer cleanup()
		rules, typ := commitmsg.PlainRules(), ""
		if d.Convention {
			rules, _, _ = commitmsg.LoadRules(flagTryRepo)
			typ = commitmsg.InferType(d)
		}
		msg, err := commitmsg.Draft(ctx, client, d, commitmsg.Options{Type: typ, Rules: rules})
		src := map[commitmsg.Source]string{commitmsg.SourceModel: "the model's text, as written",
			commitmsg.SourceRepaired: "the model's text, header repaired", commitmsg.SourceHeuristic: "REJECTED — this is the built-in draft"}[msg.Source]
		return msg.String() + "\n(" + src + ")", msg.Source != commitmsg.SourceHeuristic, err
	})
	check("inline completion", func() (string, bool, error) {
		prefix := "package main\n\nimport \"strings\"\n\n// title capitalises every word of s.\nfunc title(s string) string {\n\twords := strings.Fields(s)\n\tfor i, w := range words {\n\t\t"
		suffix := "\n\t}\n\treturn strings.Join(words, \" \")\n}\n"
		resp, err := client.Complete(ctx, codecomplete.Request(codecomplete.Context{Path: "main.go", Prefix: prefix, Suffix: suffix}))
		if err != nil {
			return "", false, err
		}
		got := codecomplete.Clean(resp.Text, suffix)
		return "for i, w := range words {\n\t\t" + got + "   ← suggested", got != "", nil
	})
	check("request body", func() (string, bool, error) {
		resp, err := client.Complete(ctx, reqassist.BodyRequest(reqassist.BodyInput{
			Instruction: "create a user with a name, an email and a home address", Method: "POST",
			URL: "<<BASE_URL>>/users", ContentType: "application/json", EnvKeys: []string{"BASE_URL", "ORG_ID"},
		}))
		if err != nil {
			return "", false, err
		}
		body, perr := reqassist.ParseBody(resp.Text)
		if perr != nil {
			return resp.Text, false, perr
		}
		return body, true, nil
	})
	check("explain a response", func() (string, bool, error) {
		resp, err := client.Complete(ctx, reqassist.ExplainRequest(reqassist.ExplainInput{
			Method: "GET", URL: "<<BASE_URL>>/me", Status: 401, StatusText: "Unauthorized",
			Body: `{"error":"token_expired","message":"JWT expired at 2026-11-01T10:00:00Z"}`,
		}))
		if err != nil {
			return "", false, err
		}
		text := strings.TrimSpace(resp.Text)
		return text, len(text) >= 20, nil
	})

	pid, _, _ := s.Running()
	fmt.Printf("\n%d of %d jobs produced a usable answer · server memory %s · model %s\n",
		passed, total, humanBytes(runner.ResidentBytes(pid)), filepath.Base(path))
	fmt.Println("Scored runs over the eval sets: go run ./cmd/exam run --model FILE.gguf (from shellapp/)")
	return nil
}

// commitDigest reads the staged changes in repo, or, when nothing is staged
// there, a small sample change in a throwaway repository.
func commitDigest(repo string) (*commitmsg.Digest, func(), error) {
	if r := gitx.Open(repo); r != nil {
		if d, err := commitmsg.Collect(r); err == nil && len(d.Files) > 0 {
			return d, func() {}, nil
		}
	}
	dir, err := os.MkdirTemp("", "hittable-model-test-*")
	if err != nil {
		return nil, nil, err
	}
	cleanup := func() { os.RemoveAll(dir) }
	git := func(args ...string) error {
		cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=test", "-c", "user.email=test@example.com", "-c", "commit.gpgsign=false"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("git %s: %v: %s", args[0], err, out)
		}
		return nil
	}
	write := func(p, s string) {
		os.MkdirAll(filepath.Dir(filepath.Join(dir, p)), 0o755)
		os.WriteFile(filepath.Join(dir, p), []byte(s), 0o644)
	}
	steps := []func() error{
		func() error { return git("init", "-q", "-b", "main") },
		func() error { write("README.md", "# api\n"); return git("add", "-A") },
		func() error { return git("commit", "-q", "-m", "chore: start the project") },
		func() error { return git("commit", "-q", "--allow-empty", "-m", "feat(api): list users") },
		func() error {
			write("internal/ratelimit/ratelimit.go", "// Package ratelimit caps how many requests a client may send per minute.\npackage ratelimit\n\n// Limiter counts requests per client key.\ntype Limiter struct{ max int; seen map[string]int }\n\n// New returns a Limiter allowing max requests per minute.\nfunc New(max int) *Limiter { return &Limiter{max: max, seen: map[string]int{}} }\n\n// Allow reports whether key may send one more request.\nfunc (l *Limiter) Allow(key string) bool { l.seen[key]++; return l.seen[key] <= l.max }\n")
			return git("add", "-A")
		},
	}
	for _, step := range steps {
		if err := step(); err != nil {
			cleanup()
			return nil, nil, err
		}
	}
	fmt.Fprintln(os.Stderr, "  (nothing staged in "+repo+": using a sample change that adds a rate limiter)")
	d, err := commitmsg.Collect(gitx.Open(dir))
	if err != nil {
		cleanup()
		return nil, nil, err
	}
	return d, cleanup, nil
}

func init() {
	for _, c := range []*cobra.Command{modelServeCmd, modelAskCmd, modelTestCmd} {
		c.Flags().StringVar(&flagTryGGUF, "gguf", "", "a GGUF file to run instead of the published model")
		modelCmd.AddCommand(c)
	}
	modelServeCmd.Flags().IntVar(&flagTryPort, "port", 8090, "port on 127.0.0.1")
	modelServeCmd.Flags().IntVar(&flagTryCtx, "ctx", 16384, "context size in tokens (hittable agent uses 16384)")
	modelTestCmd.Flags().StringVar(&flagTryRepo, "repo", ".", "repository whose staged changes the commit check describes")
}
