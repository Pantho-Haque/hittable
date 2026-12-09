package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/hittable/modellab/internal/jobs/agent"
	"github.com/hittable/modellab/internal/llm"
	"github.com/hittable/modellab/internal/runner"
)

var (
	flagAgentEndpoint string
	flagAgentModel    string
	flagAgentYes      bool
	flagAgentSteps    int
	flagAgentCtx      int
	flagAgentSave     string
)

var agentCmd = &cobra.Command{
	Use:   "agent [PROMPT]",
	Short: "A coding agent on the local model: reads, searches, edits and runs commands in this folder",
	Long: `hittable agent works in the current folder with the local model. It lists,
reads and searches files, edits them, and runs commands, asking before every
edit (with the diff) and every command. Nothing outside the folder is reachable.

  hittable agent                          a conversation; /help for commands
  hittable agent "add a test for Parse"   one task, then exit
  hittable agent --gguf FILE.gguf         run any model file
  hittable agent --endpoint http://127.0.0.1:11434/v1 --model qwen3.5:4b
                                          any OpenAI-compatible server with tool calling

The model is the published hittable model, MODELLAB_GGUF, or --gguf.`,
	SilenceUsage:  true,
	SilenceErrors: true,
	RunE:          runAgent,
}

func runAgent(_ *cobra.Command, args []string) error {
	ctx := context.Background()
	client, closeFn, label, err := agentClient(ctx)
	if err != nil {
		return err
	}
	defer closeFn()

	in := bufio.NewReader(os.Stdin)
	tty := isTTY(os.Stdin) && isTTY(os.Stdout)
	ui := &agentUI{in: in, tty: tty, always: flagAgentYes}
	root, _ := os.Getwd()
	s, err := agent.New(agent.Config{
		Root: root, Client: client, Approve: ui.approve, OnEvent: ui.event,
		MaxSteps: flagAgentSteps, Temperature: 0.2,
	})
	if err != nil {
		return err
	}
	save := func() {
		if flagAgentSave != "" {
			if err := saveTranscript(flagAgentSave, s.Messages()); err != nil {
				fmt.Fprintln(os.Stderr, "  could not save the transcript:", err)
			}
		}
	}

	turn := func(text string) error {
		tctx, cancel := context.WithCancel(ctx)
		sig := make(chan os.Signal, 1)
		signal.Notify(sig, os.Interrupt)
		go func() {
			select {
			case <-sig:
				cancel() // ctrl+c stops this task, not the session
			case <-tctx.Done():
			}
		}()
		start := time.Now()
		answer, err := s.Send(tctx, text)
		signal.Stop(sig)
		cancel()
		save()
		switch {
		case errors.Is(err, context.Canceled):
			fmt.Println(ui.dim("  stopped."))
			return nil
		case errors.Is(err, agent.ErrStepLimit):
			fmt.Println(ui.warn(fmt.Sprintf("  stopped after %d tool calls without finishing (--max-steps).", s.Steps())))
			return nil
		case err != nil:
			return err
		}
		fmt.Println("\n" + answer)
		meta := fmt.Sprintf("%d tool calls · %s", s.Steps(), time.Since(start).Round(100*time.Millisecond))
		if ch := s.Changed(); len(ch) > 0 {
			meta += " · changed " + strings.Join(ch, ", ")
		}
		fmt.Println(ui.dim("  " + meta))
		return nil
	}

	if len(args) > 0 {
		return turn(strings.Join(args, " "))
	}

	fmt.Printf("%s in %s · %s\n", ui.bold("hittable agent"), root, label)
	fmt.Println(ui.dim("Asks before every edit and command. /help for commands, /exit or ctrl+d to quit."))
	for {
		fmt.Print("\n" + ui.prompt("› "))
		line, err := in.ReadString('\n')
		if err == io.EOF {
			fmt.Println()
			return nil
		}
		if err != nil {
			return err
		}
		line = strings.TrimSpace(line)
		switch line {
		case "":
			continue
		case "/exit", "/quit":
			return nil
		case "/help":
			fmt.Println("  /clear    forget the conversation (files stay as they are)\n" +
				"  /yes      allow every edit and command from now on (/ask to stop)\n" +
				"  /ask      ask again before each edit and command\n" +
				"  /changed  the files this session changed\n" +
				"  /exit     quit · ctrl+c stops the current task")
			continue
		case "/clear":
			s.Reset()
			fmt.Println(ui.dim("  conversation cleared"))
			continue
		case "/yes":
			ui.always = true
			fmt.Println(ui.warn("  edits and commands now run without asking"))
			continue
		case "/ask":
			ui.always = false
			fmt.Println(ui.dim("  asking before each edit and command"))
			continue
		case "/changed":
			if ch := s.Changed(); len(ch) > 0 {
				fmt.Println("  " + strings.Join(ch, "\n  "))
			} else {
				fmt.Println(ui.dim("  nothing changed yet"))
			}
			continue
		}
		if err := turn(line); err != nil {
			fmt.Println(ui.warn("  error: " + err.Error()))
		}
	}
}

// agentClient connects to --endpoint, or starts the local model privately.
func agentClient(ctx context.Context) (llm.Client, func(), string, error) {
	if flagAgentEndpoint != "" {
		ep := strings.TrimSuffix(strings.TrimRight(flagAgentEndpoint, "/"), "/v1")
		c := llm.New(llm.Config{Endpoint: func(context.Context) (string, error) { return ep, nil }, Timeout: 5 * time.Minute, Model: flagAgentModel})
		label := ep
		if flagAgentModel != "" {
			label = flagAgentModel + " at " + ep
		}
		return c, func() {}, label, nil
	}
	flagTryGGUF = flagAgentGGUF
	path, err := tryModel()
	if err != nil {
		return nil, nil, "", err
	}
	s := runner.NewPrivateOn(path, 0)
	s.SetContextSize(flagAgentCtx)
	fmt.Fprintf(os.Stderr, "starting the model (%s) …\n", baseName(path))
	if _, err := s.Endpoint(ctx); err != nil {
		s.Close()
		return nil, nil, "", fmt.Errorf("%w (log: %s)", err, runner.LogPath())
	}
	c := llm.New(llm.Config{Endpoint: s.Endpoint, Timeout: 5 * time.Minute})
	return c, s.Close, baseName(path), nil
}

var flagAgentGGUF string

func baseName(p string) string {
	if i := strings.LastIndexAny(p, `/\`); i >= 0 {
		return p[i+1:]
	}
	return p
}

// saveTranscript writes the conversation as JSON lines, one message each.
func saveTranscript(path string, msgs []llm.Message) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	enc := json.NewEncoder(f)
	enc.SetEscapeHTML(false)
	for _, m := range msgs {
		if err := enc.Encode(m); err != nil {
			f.Close()
			return err
		}
	}
	return f.Close()
}

// agentUI prints progress and asks for approvals on the terminal.
type agentUI struct {
	in     *bufio.Reader
	tty    bool
	always bool
}

func (u *agentUI) style(code, s string) string {
	if !u.tty {
		return s
	}
	return "\x1b[" + code + "m" + s + "\x1b[0m"
}
func (u *agentUI) dim(s string) string    { return u.style("2", s) }
func (u *agentUI) bold(s string) string   { return u.style("1", s) }
func (u *agentUI) warn(s string) string   { return u.style("33", s) }
func (u *agentUI) prompt(s string) string { return u.style("36;1", s) }

func (u *agentUI) event(e agent.Event) {
	switch e.Kind {
	case "tool":
		fmt.Println(u.style("36", "  ⏺ ") + e.Summary)
	case "result":
		fmt.Println(u.dim("    ⎿ " + e.Summary))
	case "error":
		fmt.Println(u.warn("    ⎿ " + e.Summary))
	}
}

func (u *agentUI) approve(a agent.Approval) agent.Decision {
	if u.always {
		return agent.Allow
	}
	if !isTTY(os.Stdin) {
		return agent.Deny // a script never approves by accident; use --yes
	}
	fmt.Println()
	if a.Detail != "" {
		for _, l := range strings.Split(strings.TrimRight(a.Detail, "\n"), "\n") {
			switch {
			case strings.HasPrefix(l, "+ "), strings.HasPrefix(l, "+++"):
				fmt.Println("    " + u.style("32", l))
			case strings.HasPrefix(l, "- "), strings.HasPrefix(l, "---"):
				fmt.Println("    " + u.style("31", l))
			default:
				fmt.Println("    " + u.dim(l))
			}
		}
	}
	fmt.Print(u.bold("  "+a.Summary) + u.dim(" — allow? [y]es / [n]o / [a]lways ") + "")
	line, _ := u.in.ReadString('\n')
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "y", "yes":
		return agent.Allow
	case "a", "always":
		u.always = true
		return agent.Allow
	}
	return agent.Deny
}

func init() {
	agentCmd.Flags().StringVar(&flagAgentGGUF, "gguf", "", "a GGUF file to run instead of the published model")
	agentCmd.Flags().StringVar(&flagAgentEndpoint, "endpoint", "", "an OpenAI-compatible server to use instead of starting the local model")
	agentCmd.Flags().StringVar(&flagAgentModel, "model", "", "the model name to request from --endpoint")
	agentCmd.Flags().BoolVarP(&flagAgentYes, "yes", "y", false, "allow every edit and command without asking")
	agentCmd.Flags().IntVar(&flagAgentSteps, "max-steps", 24, "tool calls per task")
	agentCmd.Flags().IntVar(&flagAgentCtx, "ctx", 16384, "context size for the local model, in tokens")
	agentCmd.Flags().StringVar(&flagAgentSave, "save", "", "write the conversation to this file as JSON lines")
}
