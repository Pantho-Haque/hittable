// Package hitmcp is `hittable mcp`: an MCP server over stdio that lets Claude
// and other AI tools read, write and run a project's .hit requests. Every
// tool is a thin wrapper over hitfile (the format) and hitrun (sending,
// capture, redaction — shared with `hittable run`).
package hitmcp

import (
	"fmt"
	"strings"
)

// ToolDoc describes one tool. This list is the single source for the
// server's handshake instructions, the tools' descriptions and
// `hittable mcp -h`, so the three cannot disagree.
type ToolDoc struct {
	Name, Title, Description, Inputs string
}

// Tools is every tool the server offers, in the order a collection is built.
var Tools = []ToolDoc{
	{"list_requests", "List requests",
		"List the .hit requests under hittable/ (or one folder of it): path, method, URL as written (with <<VAR>> templates) and whether it has capture rules.",
		"folder?"},
	{"get_request", "Read a request",
		"Read one .hit file: method, url, headers, params, body, capture and the last saved response, plus the <<VAR>> names the environment does not define. Secret values are shown as «KEY».",
		"path"},
	{"get_environment", "Read the environment",
		"Show hittable/env.json (keys and values), the keys of env.local.json (secrets: values are never shown), whether the environment is marked production, and whether hittable/ exists yet.",
		"–"},
	{"set_variables", "Set variables",
		"Set variables in hittable/env.json (creates hittable/, env.json and .gitignore when missing). Never writes env.local.json; HITTABLE_PRODUCTION cannot be set.",
		"vars {KEY: value}"},
	{"save_request", "Save a request",
		"Create or update a .hit file (folders are created). Fields you leave out keep their current value; the saved response and unknown keys are kept. Use <<VAR>> for values from the environment and capture to save values from the response for later requests.",
		"path, method, url, headers?, params?, body?, capture?"},
	{"run_request", "Run requests",
		"Send a .hit file, every .hit under a folder (in path order), or a pattern like hittable/users/*.hit, one at a time, and return each response (status, time, headers, body cut at max_body_bytes) and a summary. Capture rules save values into env.local.json for the requests after them. Secret values are shown as «KEY».",
		"path, vars?, max_body_bytes? (16000), save_response? (false)"},
}

func doc(name string) ToolDoc {
	for _, t := range Tools {
		if t.Name == name {
			return t
		}
	}
	panic("hitmcp: no tool " + name)
}

// ToolsHelp is the tool list as `hittable mcp -h` prints it.
func ToolsHelp() string {
	var b strings.Builder
	for _, t := range Tools {
		fmt.Fprintf(&b, "  %-16s %s\n  %-16s inputs: %s\n", t.Name, t.Description, "", t.Inputs)
	}
	return wrapHelp(b.String())
}

// wrapHelp wraps each description line at 88 columns under its indent.
func wrapHelp(s string) string {
	var out []string
	for _, line := range strings.Split(strings.TrimRight(s, "\n"), "\n") {
		indent := strings.Repeat(" ", 19)
		for len(line) > 88 {
			cut := strings.LastIndex(line[:88], " ")
			if cut <= len(indent) {
				break
			}
			out = append(out, line[:cut])
			line = indent + strings.TrimLeft(line[cut:], " ")
		}
		out = append(out, line)
	}
	return strings.Join(out, "\n")
}

// instructions are sent to the client at the handshake: what the server is
// for, the .hit format and how to build a collection.
func instructions() string {
	var b strings.Builder
	b.WriteString(`Hittable keeps HTTP API requests as .hit files in the project's hittable/ folder, shared by the Hittable terminal app, web app and CLI.

A .hit file is JSON: {"method":"POST","url":"<<BASE_URL>>/users","headers":{"Content-Type":"application/json"},"params":{},"body":"{\"name\":\"Ada\"}","capture":{"USER_ID":"$.id"},"response":null}. headers and params are flat string maps; body is a string (JSON is escaped inside it).

<<VAR>> anywhere in url, header and param values, or body is replaced from hittable/env.json, with hittable/env.local.json (secrets, never committed) on top. Unknown <<VAR>>s are sent as written.

capture maps a variable to "$.json.path", "header:Name" or "cookie:name". After a 2xx response the values are saved to env.local.json, so a login request with {"TOKEN":"$.token"} gives every later request <<TOKEN>>.

An environment with HITTABLE_PRODUCTION=true needs the user's approval for POST, PUT, PATCH and DELETE.

Paths are relative to the project, e.g. hittable/users/create.hit.

Tools:
`)
	for _, t := range Tools {
		fmt.Fprintf(&b, "- %s(%s): %s\n", t.Name, t.Inputs, t.Description)
	}
	b.WriteString(`
To build a collection for a backend: read its routes, get_environment, set_variables BASE_URL (and other non-secret values), save_request one file per endpoint in folders by resource (login first, with capture for its token), then run_request the folder and fix what fails.`)
	return b.String()
}
