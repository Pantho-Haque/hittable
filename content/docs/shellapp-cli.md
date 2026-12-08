---
title: CLI reference
description: Every command, flag and environment variable the hittable binary understands.
---

## Commands

```sh
hittable [path]                # open a directory (never writes anything)
hittable init [path]           # create the hittable/ template
hittable -i collection.json    # import a Postman v2.1 or Insomnia export, then open
hittable -e postman            # export hittable/ as <folder>.postman_collection.json
hittable -e insomnia           # export hittable/ as <folder>.insomnia.json
hittable -e postman -o x.json  # choose the output file
hittable --icons emoji .       # emoji file icons instead of Nerd Font glyphs

hittable run api/login.hit     # send one request, print the response
hittable run hittable/users/   # send every .hit under users/, then a summary
hittable run hittable/ --json  # one JSON line per request, for scripts, CI and AI agents

hittable model enable          # download a local model for commit messages (asks first)
hittable model status          # what is installed, how much disk, is it running
hittable model disable         # stop the server, free the memory, keep the files
hittable model delete          # remove the model and runtime, reclaim the disk

hittable ext search yaml       # search VS Code extensions on Open VSX
hittable ext install <id>      # install one (also id@1.2.3, id@latest, or a .vsix file)
hittable ext list              # installed extensions
hittable ext uninstall <id>    # remove one (enable / disable <id> to switch it)
hittable ext trust [folder]    # allow extension code to run in a folder
hittable ext node [status|install|remove]   # the Node.js extensions with code run in

hittable update                # update to the latest release (verified download)
hittable version               # hittable <version> <os>/<arch>
hittable uninstall             # remove hittable, its data, extensions and the model
hittable -h                    # all options
```

`hittable` takes at most one positional argument. An explicit path is made absolute and must be an existing directory; without one the current directory is used.

## Root flags

| Flag | Meaning |
| :--- | :--- |
| `-i`, `--import <file>` | import a Postman v2.1 or Insomnia v4 export into `hittable/`, then open the app. Prints a report: requests, folders, variables, and anything dropped |
| `-e`, `--export [postman\|insomnia]` | export `hittable/` as a collection; a bare `-e` means `postman`. Writes `<folder>.postman_collection.json` or `<folder>.insomnia.json` next to `hittable/` and prints `exported N requests → <file>` |
| `-o`, `--out <file>` | output file for `--export` |
| `--icons <nerd\|emoji>` | file icon pack; defaults to `nerd` |
| `--version` | same as `hittable version` |

Export without a `hittable/` folder fails with a pointer to `hittable init` or an import.

## `hittable init [path]`

Creates `hittable/testcollection/test.hit` (a real, runnable request), `hittable/notes/sample.md` and `hittable/env.json`. If `hittable/` already exists it says so and exits 0 without touching anything. See [Project format](/docs/project-format) for the files it writes.

## `hittable run <file | folder | pattern>...`

Sends requests without opening the app and prints each response, then a summary. Use it in scripts, CI, git hooks, or let an AI agent (Claude Code, Cursor, Codex) run it and read the output.

```sh
hittable run hittable/users/create.hit                 # one request
hittable run hittable/users/                           # every .hit under users/, in path order
hittable run 'hittable/users/*.hit'                    # a pattern (quoted: hittable expands it)
hittable run hittable/auth/login.hit hittable/users/   # in the order given
hittable run hittable/ --json                          # machine-readable output
hittable run hittable/ --var BASE_URL=http://localhost:4000
```

```
GET    hittable/users/list.hit  ✓ 200 OK · 41 ms · 312 B
[
  { "id": 1, "name": "Ada" }
]

POST   hittable/users/create.hit  ✗ 422 Unprocessable Entity · 63 ms · 30 B
{
  "error": "email is required"
}

2 requests · 1 passed · 1 failed · 110 ms
```

- **Order:** arguments run in the order given; a folder runs every `.hit` under it sorted by path (hidden folders skipped). A file named twice runs once. Requests run one at a time.
- **Variables:** each file uses the closest `hittable/env.json` above it with `env.local.json` on top, as the app does, then any `--var`.
- **Capture:** a file's `capture` rules save values from a 2xx response into `env.local.json` before the next file runs, so `hittable run hittable/auth/login.hit hittable/users/` logs in and the users requests use `<<TOKEN>>`. The output says `captured TOKEN → env.local.json` (never the value) and `! capture NAME: reason` for a rule that captured nothing; `--var` still wins over a captured value. See [Capture](/docs/project-format#capture-log-in-once-use-the-token-everywhere).
- **Secrets:** values from `env.local.json` (4 characters or longer) are printed as `«KEY»` in URLs, headers, bodies and errors, so a log or an AI agent reading the output never sees them.
- **Pass / fail:** a request passes when it returns 2xx. A 4xx/5xx, a network error, an invalid file or a refused request fails.
- **Production:** with `HITTABLE_PRODUCTION=true`, POST, PUT, PATCH and DELETE are refused (and fail) unless `--yes` is given. GET, HEAD and OPTIONS go out.
- **Files are not changed** unless `--save` is given, so a CI run leaves `git status` clean.

| Flag | Meaning |
| :--- | :--- |
| `--json` | one JSON object per line: `{"type":"result","path","method","url","ok","status","statusText","durationMs","sizeBytes","headers","body",…}` per request (`error`, `unknownVars`, `captured`, `captureWarnings`, `bodyTruncated` when they apply), then `{"type":"summary","total","passed","failed","skipped","durationMs"}`. `body` is the parsed JSON when the response is JSON and fits `--max-body`, otherwise text |
| `--var KEY=VALUE` | set a variable over `env.json` and `env.local.json`; repeatable |
| `--max-body <bytes>` | print at most this much of each body (default 16000); `0` prints all |
| `--headers` | also print response headers |
| `--save` | write each response into its `.hit` file, as the app's send does |
| `-y`, `--yes` | allow state-changing requests to a production environment |
| `--bail` | stop at the first failure; the rest count as skipped |

Exit status: `0` every request passed, `1` any failed or was skipped, `2` no `.hit` files matched or a flag was wrong.

## `hittable model …`

| Command | What it does | Flags |
| :--- | :--- | :--- |
| `model enable` | show the disk and memory cost, ask, then download the runtime and the model into `~/.hittable` | `-y`/`--yes` skip the prompt · `--dry-run` show what would be downloaded and stop |
| `model status` | runtime, model, disk use, whether the server is running, and the AI setting | |
| `model disable` | stop the server and free about 3.2 GB of memory; the files stay | |
| `model delete` | remove the model and runtime from disk | `-y`/`--yes` |

Nothing is downloaded until you run `model enable`, and a non-interactive stdin answers "no", so a script piping into it never starts a 2 GB download by accident. Details on what gets installed and how it runs are on the [Commit messages with a local model](/docs/shellapp-ai) page.

## `hittable ext …`

VS Code extensions from [Open VSX](https://open-vsx.org); the same actions are in the app's Extensions panel (<kbd>alt+x</kbd>). See [VS Code extensions](/docs/shellapp-extensions).

| Command | What it does |
| :--- | :--- |
| `ext search <words>` | search Open VSX, most installed first; `✓` marks a verified publisher |
| `ext install <id[@version] \| file.vsix>…` | install with dependencies. Checks the registry's SHA-256 and Ed25519 signature, picks the newest stable version whose `engines.vscode` accepts the API hittable provides and the build for this platform. `id@latest` updates an installed one. `--anyway` takes the newest build even when it asks for a newer VS Code than hittable reports. Microsoft-licensed extensions and ones that need proposed APIs are refused |
| `ext list` | id, version, enabled or disabled, declarative or code, name |
| `ext uninstall <id>…` | remove; refuses while another installed extension depends on it |
| `ext enable <id>…`, `ext disable <id>…` | switch without uninstalling |
| `ext trust [folder]` | let extension code run in a folder (default: the current one); themes and snippets need no trust |
| `ext node status` | which Node.js runs extensions, and from where |
| `ext node install` | install Node.js for your account when there is none: Homebrew, winget, or the official build in `~/.local` (never sudo) |
| `ext node remove` | remove only what `ext node install` put in `~/.local` |

## `hittable update`

| Flag | Meaning |
| :--- | :--- |
| `-y`, `--yes` | skip the confirmation prompt |
| `--check` | report whether an update exists, install nothing |
| `--tag <tag>` | install this exact release tag instead of the latest |

The download is verified against the release's `checksums.txt`; a release that publishes no checksums is refused. A source build (`version dev`) asks before replacing itself with a release. A running instance keeps the old binary until it exits. <kbd>ctrl+c</kbd> mid-update leaves everything unchanged.

## `hittable uninstall`

Refuses while another `hittable` process is running. Removes, in this order: `~/.hittable` (or `$HITTABLE_HOME`, which holds installed extensions and their data), `~/.config/hittable`, `~/.local/share/hittable`, `~/.cache/hittable` and their XDG equivalents, reporting the space freed; then the binary itself, every `hittable` on your `PATH`, `~/.local/bin/hittable` and `~/go/bin/hittable`. Project folders are never touched. A Node.js that `ext node install` put in `~/.local` is kept, since other tools may use it; the command prints how to remove it.

## Environment variables

| Variable | Effect |
| :--- | :--- |
| `HITTABLE_AI=0` | turn commit-message drafting with a model off. `1`/`true`/`on`/`yes` and `0`/`false`/`off`/`no` are accepted |
| `HITTABLE_AI_ENDPOINT` | base URL of an OpenAI-compatible server you already run; hittable will never spawn or download one |
| `HITTABLE_AI_MODEL` | model identifier to request from that endpoint |
| `HITTABLE_HOME` | relocate `~/.hittable` |
| `HITTABLE_NODE=<path>` | the Node.js (20 or newer) extensions run with, instead of the one found on the machine |
| `HITTABLE_IMAGES=kitty\|blocks` | extension icons as real images (kitty graphics protocol) or half blocks; detected by default |
| `HITTABLE_EXT_REGISTRY=<url>` | another Open VSX server (a company mirror) instead of open-vsx.org |
| `HITTABLE_KEYLOG=<path>` | log the key names your terminal actually delivers |
| `HITTABLE_PTYLOG=<path>` | record the raw byte stream a program in the integrated terminal writes, before the emulator sees it |
| `HITTABLE_VERSION`, `HITTABLE_INSTALL_DIR` | installer only: release tag and target directory for `install.sh` |

## Configuration file

`~/.hittable/config.json` is created by `hittable model enable|disable`. An optional `<root>/hittable/config.json` overrides it per project and can be committed. Precedence, highest first: environment → project file → home file → defaults, merged field by field.

```json
{
  "ai": {
    "enabled": true,
    "endpoint": "",
    "model": "qwen2.5-coder-3b-instruct-q4_k_m",
    "timeoutMs": 60000,
    "completionTimeoutMs": 800,
    "maxPromptBytes": 12000,
    "idleMinutes": 10,
    "temperature": 0.2
  }
}
```

A missing, unreadable or malformed file is never fatal: you get the defaults and a warning in the status line. `ai.enabled` means "use a model if one is installed", not a claim that one is. An empty `endpoint` means hittable supervises its own `llama-server`; a non-empty one means "use this server, never spawn, never download".

## Exit codes and output

The TUI runs in the alternate screen with full mouse tracking. CLI subcommands (`init`, `run`, `-e`, `model`, `update`, `uninstall`) print plain text and exit non-zero on failure, so they are safe in scripts. `run` has its own exit codes, listed above.
