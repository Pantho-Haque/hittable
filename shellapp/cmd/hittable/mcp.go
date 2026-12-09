package main

import (
	"context"
	"os"
	"os/signal"

	"github.com/spf13/cobra"

	"github.com/hittable/shellapp/internal/hitmcp"
)

var flagMCPAllowProduction bool

var mcpCmd = &cobra.Command{
	Use:   "mcp [path]",
	Short: "Run an MCP server so Claude and other AI tools can read, write and run .hit requests",
	Long: `Run an MCP (Model Context Protocol) server on stdin/stdout. An AI tool —
Claude Code, Claude Desktop, VS Code, Cursor, Codex, Zed — starts it and can then
list, read, write and run this project's .hit requests: "make a collection for
this backend, then run it."

The project is [path], else the directory the tool starts the server in; from
there it walks up to the nearest folder holding hittable/. Tools only touch
files under that hittable/ folder.

Tools:
` + hitmcp.ToolsHelp() + `

Secrets: env.local.json values never reach the AI tool — they are shown as
«KEY» — and no tool writes env.local.json (only capture rules and you do).
Uploads (@file bodies) must be inside the project. POST, PUT, PATCH and DELETE to
an environment with HITTABLE_PRODUCTION=true ask you first when the client can
ask, and are refused otherwise, unless you start the server with
--allow-production. No tool can change HITTABLE_PRODUCTION.

Setup:
  Claude Code      claude mcp add hittable -- hittable mcp
  .mcp.json        {"mcpServers": {"hittable": {"command": "hittable", "args": ["mcp"]}}}
                   (commit it in the project root to share with your team)
  Claude Desktop   open hittable_<version>_<os>_<arch>.mcpb from the release page and
                   pick the project folder; or in claude_desktop_config.json:
                   {"mcpServers": {"hittable": {"command": "/full/path/to/hittable",
                    "args": ["mcp", "/full/path/to/project"]}}}
  VS Code          .vscode/mcp.json: {"servers": {"hittable": {"type": "stdio",
                    "command": "hittable", "args": ["mcp", "${workspaceFolder}"]}}}
  Cursor           .cursor/mcp.json: {"mcpServers": {"hittable": {"command": "hittable",
                    "args": ["mcp", "${workspaceFolder}"]}}}
  Codex            codex mcp add hittable -- hittable mcp
  Zed              settings.json: {"context_servers": {"hittable": {"command": "hittable",
                    "args": ["mcp"]}}}

Try it with the MCP Inspector:
  npx @modelcontextprotocol/inspector hittable mcp`,
	Args: cobra.MaximumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		dir := ""
		if len(args) == 1 {
			dir = args[0]
		}
		// Stdout carries the protocol and nothing else.
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
		defer stop()
		return hitmcp.Run(ctx, hitmcp.Options{Dir: dir, Version: version, AllowProduction: flagMCPAllowProduction})
	},
}

func init() {
	mcpCmd.Flags().BoolVar(&flagMCPAllowProduction, "allow-production", false, "send state-changing requests to a HITTABLE_PRODUCTION environment without asking")
	rootCmd.AddCommand(mcpCmd)
}
