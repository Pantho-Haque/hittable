package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/spf13/cobra"

	"github.com/hittable/shellapp/internal/collection"
	"github.com/hittable/shellapp/internal/noderuntime"
	"github.com/hittable/shellapp/internal/rootdir"
	"github.com/hittable/shellapp/internal/scaffold"
	"github.com/hittable/shellapp/ui"
	"github.com/hittable/shellapp/ui/components/explorer"
	"github.com/hittable/shellapp/ui/screens"
)

var (
	flagImport string
	flagExport string
	flagOut    string
	flagIcons  string
)

// version is stamped at build time:
//
//	go build -ldflags "-X main.version=v1.2.3" ./cmd/hittable
//
// A source build leaves it as "dev", which is the honest answer for one.
var version = "dev"

var versionCmd = &cobra.Command{
	Use:   "version",
	Short: "Print the version and exit",
	Args:  cobra.NoArgs,
	Run: func(*cobra.Command, []string) {
		fmt.Printf("hittable %s %s/%s\n", version, runtime.GOOS, runtime.GOARCH)
	},
}

var rootCmd = &cobra.Command{
	Use:   "hittable [path | file]",
	Short: "Terminal API client for .hit request files",
	Long: `hittable.sh opens a project directory as an API workspace. Requests live in
plain .hit files (shared with the Hittable web app), variables in hittable/env.json.

  hittable                     open the current directory
  hittable ~/code/api          open another directory
  hittable api/login.hit       open one file on its own (editor + terminal, no explorer/Git/Find)
  hittable init                create the hittable/ template (test request, env.json, notes)
  hittable -i collection.json  import a Postman v2.1 or Insomnia export, then open
  hittable -e postman          export hittable/ as a Postman collection (<folder>.postman_collection.json)
  hittable -e insomnia         export hittable/ as an Insomnia collection (<folder>.insomnia.json)
  hittable -e postman -o x.json  choose the output file

<<<<<<< Updated upstream
  hittable run hittable/users/create.hit   send one request, print the response
  hittable run hittable/users/             send every .hit under users/, then a summary
  hittable run hittable/ --json            one JSON line per request (scripts, CI, AI agents)
  hittable run hittable/auth/login.hit hittable/users/
                                           log in first: its "capture" rules save the token to
                                           env.local.json for the requests after it
                                           (hittable run -h: --var, --headers, --save, --yes, --bail)

  hittable mcp                 MCP server: Claude and other AI tools list, write and run
                               your .hit requests (hittable mcp -h: tools and setup)

  hittable model enable        download a local model so the Git panel can draft
                               commit messages (asks before using disk / memory)
  hittable model status        what is installed, how much disk, is it running
  hittable model disable       stop the server, free the memory, keep the files
  hittable model delete        remove it from this machine, reclaim the disk

=======
>>>>>>> Stashed changes
  hittable ext search yaml     find VS Code extensions on Open VSX
  hittable ext install redhat.vscode-yaml   install one (also: a .vsix file)
  hittable ext list | uninstall | enable | disable | trust | node
                               (or alt+p › Extensions inside the app)

  hittable update              update to the latest release (verified download)
  hittable uninstall           remove hittable, its data and extensions from this machine

Inside the app: alt+x Extensions · alt+p command palette · ? or F1 every key.

Environment:
  HITTABLE_HOME              where state lives (default ~/.hittable)
  HITTABLE_NODE              the Node.js extensions run with (default: the one on PATH)
  HITTABLE_IMAGES            kitty | blocks: how extension icons are drawn
  HITTABLE_EXT_REGISTRY      an Open VSX mirror instead of open-vsx.org`,
	Args: func(cmd *cobra.Command, args []string) error {
		return cobra.MaximumNArgs(1)(cmd, exportFormatArg(args))
	},
	SilenceUsage:  true,
	SilenceErrors: true,
	RunE: func(cmd *cobra.Command, args []string) error {
		if flagIcons == "emoji" {
			explorer.IconMode = "emoji"
		}
		args = exportFormatArg(args)
		if len(args) == 1 && flagExport == "" && flagImport == "" {
			if fi, err := os.Stat(args[0]); err == nil && !fi.IsDir() {
				abs, err := filepath.Abs(args[0])
				if err != nil {
					return err
				}
				return runProgram(ui.NewFileApp(abs))
			}
		}
		root, err := rootdir.Resolve(args)
		if err != nil {
			return fmt.Errorf("resolving root: %w", err)
		}
		hittableDir := filepath.Join(root, "hittable")

		if flagExport != "" {
			return runExport(root, hittableDir)
		}
		if flagImport != "" {
			rep, err := collection.Import(flagImport, hittableDir)
			if err != nil {
				return fmt.Errorf("import: %w", err)
			}
			fmt.Println(rep)
			screens.InitialStatus = fmt.Sprintf("Imported %d requests from %s into %s", rep.Requests, rep.Format, filepath.Base(rep.Dir))
		}
		return runTUI(root)
	},
}

var initCmd = &cobra.Command{
	Use:   "init [path]",
	Short: "Create the hittable/ template (testcollection/test.hit, env.json, notes/)",
	Args:  cobra.MaximumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		root, err := rootdir.Resolve(args)
		if err != nil {
			return err
		}
		if _, err := os.Stat(filepath.Join(root, "hittable")); err == nil {
			fmt.Println("hittable/ already exists in", root)
			return nil
		}
		if err := scaffold.Ensure(root); err != nil {
			return err
		}
		fmt.Printf("created %s/hittable/ (testcollection/test.hit, env.json, notes/sample.md)\n", root)
		return nil
	},
}

var uninstallCmd = &cobra.Command{
	Use:   "uninstall",
	Short: "Remove hittable, its data and its extensions from this machine",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		if pids := runningInstances(); len(pids) > 0 {
			return fmt.Errorf("hittable is currently running (pid %s) — close it first, then run `hittable uninstall` again", strings.Join(pids, ", "))
		}
		// Data first, binaries last. The other order can strand the app's data
		// (extensions, Node.js downloads) with no tool left on the machine to
		// clean it up.
		freed, dataDirs := removeAppData()

		var removed []string
		for _, p := range installedBinaries() {
			if err := os.Remove(p); err == nil {
				removed = append(removed, p)
			}
		}
		if len(removed) == 0 && len(dataDirs) == 0 {
			fmt.Println("nothing to remove")
			return nil
		}
		if len(removed) > 0 {
			fmt.Println("removed:")
			for _, p := range removed {
				fmt.Println("  " + p)
			}
		}
		if len(dataDirs) > 0 {
			fmt.Println("removed app data:")
			for _, d := range dataDirs {
				fmt.Println("  " + d)
			}
			fmt.Printf("  (%s freed)\n", humanBytes(freed))
		}
		fmt.Println("hittable has been uninstalled. Your project files (hittable/ folders) were left untouched.")
		if note := noderuntime.InstalledByHittable(); note != "" {
			fmt.Println("The Node.js hittable installed for extensions was kept, since other tools may use it.")
			fmt.Println("To remove it:", note)
		}
		return nil
	},
}

// exportFormatArg handles `hittable -e insomnia [path]`: the format lands in
// args because -e takes an optional value, so a leading bare format word is
// taken as the format, not as the path.
func exportFormatArg(args []string) []string {
	if flagExport != "" && len(args) > 0 {
		switch f := strings.ToLower(args[0]); f {
		case "postman", "insomnia":
			flagExport = f
			return args[1:]
		}
	}
	return args
}

func runTUI(root string) error { return runProgram(ui.NewApp(root)) }

func runProgram(app *ui.App) error {
	p := tea.NewProgram(app, tea.WithAltScreen(), tea.WithMouseAllMotion(),
		tea.WithInput(ui.MouseSafeInput(os.Stdin)))
	screens.SetTeaProgram(p)
	if _, err := p.Run(); err != nil {
		return fmt.Errorf("running TUI: %w", err)
	}
	app.Cleanup()
	return nil
}

func runExport(root, hittableDir string) error {
	if _, err := os.Stat(hittableDir); err != nil {
		return fmt.Errorf("no hittable/ folder in %s (run `hittable init` or import a collection first)", root)
	}
	name := filepath.Base(root)
	var data []byte
	var n int
	var err error
	out := flagOut
	switch strings.ToLower(flagExport) {
	case "postman", "":
		data, n, err = collection.ExportPostman(hittableDir, name)
		if out == "" {
			out = filepath.Join(root, name+".postman_collection.json")
		}
	case "insomnia":
		data, n, err = collection.ExportInsomnia(hittableDir, name)
		if out == "" {
			out = filepath.Join(root, name+".insomnia.json")
		}
	default:
		return fmt.Errorf("unknown export format %q (use postman or insomnia)", flagExport)
	}
	if err != nil {
		return err
	}
	if err := os.WriteFile(out, data, 0o644); err != nil {
		return err
	}
	fmt.Printf("exported %d requests → %s\n", n, out)
	return nil
}

// runningInstances lists other hittable processes (not this one).
func runningInstances() []string {
	out, err := exec.Command("pgrep", "-x", "hittable").Output()
	if err != nil {
		return nil
	}
	me := strconv.Itoa(os.Getpid())
	var pids []string
	for _, l := range strings.Fields(string(out)) {
		if l != me {
			pids = append(pids, l)
		}
	}
	return pids
}

// installedBinaries finds this executable and every `hittable` on PATH.
func installedBinaries() []string {
	seen := map[string]bool{}
	var out []string
	add := func(p string) {
		if p == "" {
			return
		}
		if r, err := filepath.EvalSymlinks(p); err == nil {
			p = r
		}
		if fi, err := os.Stat(p); err != nil || fi.IsDir() || seen[p] {
			return
		}
		seen[p] = true
		out = append(out, p)
	}
	if exe, err := os.Executable(); err == nil {
		add(exe)
	}
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		add(filepath.Join(dir, "hittable"))
	}
	if home, err := os.UserHomeDir(); err == nil {
		add(filepath.Join(home, ".local", "bin", "hittable"))
		add(filepath.Join(home, "go", "bin", "hittable"))
	}
	return out
}

func init() {
	rootCmd.Flags().StringVarP(&flagImport, "import", "i", "", "import a Postman v2.1 or Insomnia export file into hittable/, then open")
	rootCmd.Flags().StringVarP(&flagExport, "export", "e", "", "export hittable/ as a collection: postman (default) or insomnia")
	rootCmd.Flags().Lookup("export").NoOptDefVal = "postman"
	rootCmd.Flags().StringVarP(&flagOut, "out", "o", "", "output file for --export (default: <folder>.postman_collection.json)")
	rootCmd.Flags().StringVar(&flagIcons, "icons", "nerd", `file icon pack: "nerd" (Nerd Font glyphs) or "emoji"`)
	rootCmd.Version = version
	rootCmd.AddCommand(initCmd, updateCmd, uninstallCmd, versionCmd)
}

func main() {
	if err := rootCmd.Execute(); err != nil {
		var code exitCode
		if errors.As(err, &code) {
			os.Exit(int(code))
		}
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}
