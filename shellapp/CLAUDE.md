# hittable.sh — Full Requirements & Architecture Spec

This is the complete, self-contained source of truth for `hittable.sh`, a terminal-based
(TUI) API client written in Go. Read this doc top to bottom before writing any code — it
supersedes any prior draft. An agent picking this up cold should be able to build the
entire app from this file alone.

---

## 1. What this app is

`hittable.sh` is a **directory-mode-only** terminal API client, in the spirit of
`posting.sh`, built for testing API contracts from the command line. There is no global
store, no "modes to switch between," and no concept of opening the app without a working
directory. Launching the binary **is** opening a directory — full stop.

```
cd myproject
hittable          # opens Directory Mode against the current directory
# or
hittable ~/code/myproject   # opens Directory Mode against an explicit path
```

The one exception is a single file: `hittable path/to/file` opens just that file
(v3.2) — the editor and the integrated terminal, with no explorer, Git or Find. A `.hit`
file still opens in the runner (Runner / Text toggle, send), and its `<<KEY>>` tokens
resolve against the nearest `hittable/env.json` above it. Any other file opens in the
editor. There is no separate "global mode" and no alternate storage backend.

### 1.1 File-format parity with the web app

`hittable.sh` and the existing browser-based Hittable web app must be able to open the
**same project folder** interchangeably. Every file this app creates or edits — `.hit`
files and `env.json` — uses plain JSON (`encoding/json`), matching the web app's format
exactly, field for field. This is a hard constraint, not a preference.

---

## 2. Directory scaffolding

Scaffolding is explicit (v2.8): `hittable init [path]` creates the `hittable/` template
below; plain `hittable [path]` opens the directory as-is and never writes anything.
`hittable -i <file>` imports a Postman v2.1 / Insomnia export into `hittable/<Collection>/`
(folders → directories, requests → `.hit`, variables merged into `env.json`), then opens.
`hittable -e [postman|insomnia] [-o file]` exports `hittable/` as a collection.
`hittable uninstall` removes the binary (refuses while another instance runs).
`hittable run <file|folder|pattern>...` sends requests headless (v3.6, `internal/hitrun`).
`hittable mcp [path]` is an MCP server over stdio for AI tools (v3.8, `internal/hitmcp`).

The `init` template:

```
<root>/
└── hittable/
    ├── testcollection/
    │   └── test.hit
    ├── notes/
    │   └── sample.md
    ├── env.json
    └── .gitignore        # lists env.local.json (v3.3)
```

`env.local.json` (optional, never committed) has the same flat shape as `env.json`
and overrides it key by key.

**`test.hit`** — a real, immediately-runnable request (not an empty stub):

```json
{
  "method": "GET",
  "url": "https://jsonplaceholder.typicode.com/posts/1",
  "headers": {
    "Content-Type": "application/json"
  },
  "params": {},
  "body": "",
  "response": null
}
```

**`env.json`** — flat key/value JSON, nothing nested:

```json
{
  "BASE_URL": "https://jsonplaceholder.typicode.com",
  "AUTH_TOKEN": ""
}
```

**`notes/sample.md`**:

```markdown
# Notes

Write your notes here.
```

Scaffolding must never overwrite an existing `hittable/` folder or any file inside it —
it only fills in what's missing on a genuinely fresh directory.

---

## 3. `.hit` file schema (canonical, shared with the web app)

```json
{
  "method": "PATCH",
  "url": "https://jsonplaceholder.typicode.com/posts/3",
  "headers": {
    "Content-Type": "application/json"
  },
  "params": {},
  "body": "{\n\t\"title\": \"Partially Updated\"\n}",
  "response": {
    "data": {
      "userId": 1,
      "id": 3,
      "title": "Partially Updated23",
      "body": "et iusto sed quo iure\nvoluptatem occaecati omnis eligendi aut ad\nvoluptatem doloribus vel accusantium quis pariatur\nmolestiae porro eius odio et labore et velit aut"
    },
    "status": 200,
    "statusText": "OK",
    "ok": true,
    "headers": {
      "content-type": "application/json; charset=utf-8",
      "cache-control": "no-cache"
    },
    "cookies": {},
    "durationMs": 546,
    "sizeBytes": 226
  }
}
```

Rules:
- `headers` and `params` are flat JSON objects (string → string), never arrays.
- `body` is a raw string — may itself contain escaped JSON, or be empty.
- `response` is `null` until the request has been sent at least once from this file.
- `capture` (v3.7, optional, omitted when empty, written between `body` and `response`):
  variable name → `$.jsonpath` | `header:Name` | `cookie:name`. After a 2xx response the
  values are merged into `env.local.json` (`hitfile.ApplyCapture` / `MergeLocalEnv`; web:
  `utils/capture.ts`). A path must match exactly one value; `HITTABLE_PRODUCTION` cannot be
  captured. Both apps run `internal/hitfile/testdata/capture_cases.json` (identical copy in
  `tests/unit/fixtures/capture.cases.json`, checked by the web test).
- Unknown keys are kept (`HitFile.Extra`) and written after the known ones, sorted, in both
  apps — key order is `method url headers params body capture response`, then extras.
- `<<KEY>>` tokens anywhere in `url`, `headers` values, `params` values, or `body` resolve
  against `env.json`. `env.json` is global: any `.hit` file anywhere under `hittable/`,
  in any nested folder, can reference any key in it.
- `env.json` itself is just a flat `map[string]string` — no schema beyond that.
- **File uploads** reuse `body` and the `Content-Type` header; there are no new keys.
  A body that is one line `@path[;type=T][;filename=F]` sends that file's bytes; with
  `Content-Type: multipart/form-data` the body is a JSON object of fields, where a
  `"@path"` value is a file part and anything else a text field. `@@` escapes a
  literal `@`. Paths are relative to the `.hit` file's folder (absolute and `~/` work
  in the terminal app only). `docs/file-uploads.md` at the repo root is the contract
  shared with the web app, pinned by `internal/hitfile/testdata/filebody_cases.json`.

---

## 4. Layout & navigation

### 4.1 Screen layout

```
┌ /myproject ──────────────────┬───────────────────────────────────────────────────────┐
│ 📁 myproject                 │  PATCH ▾   https://jsonplaceholder.typicode.com/posts/3│
│  ▾ 📁 hittable                │ ┌────────┬─────────┬──────┐        [ Runner | Text ]  │
│    ▾ 📁 testcollection        │ │ Params │ Headers │ Body │             (⌘⏎ Send)     │
│      ⚡ test.hit  ◀ active    │ └────────┴─────────┴──────┘                           │
│    ▸ 📁 notes                 │  Content-Type: application/json                        │
│    🔧 env.json                │                                                        │
│  ▸ 📁 src                     │ ────────────────────────────────────────────────────── │
│  📄 go.mod                    │  Response · 200 OK · 546ms · 226B                      │
│  📄 README.md                 │  {                                                     │
│                                │    "userId": 1,                                       │
│                                │    "id": 3,                                           │
│                                │    "title": "Partially Updated"                       │
│                                │  }                                                    │
├────────────────────────────────┴──────────────────────────────────────────────────────┤
│ ctrl+B focus explorer · ↑↓ navigate · ⏎ open/expand · tab switch · ctrl+⏎ send       │
└─────────────────────────────────────────────────────────────────────────────────────────┘
```

- **Explorer header**: `/<root folder name>` — a literal leading slash followed by the
  name of the directory the app was launched against (e.g. `/myproject`). Not the word
  "Explorer" anywhere.
- **Explorer body**: the entire working root, recursively, exactly like a VS Code file
  tree — folders and files interleaved per their actual on-disk order, distinct icons for
  `.hit` / `.md` / `.json` / generic files, `📂`/`📁` chevrons on folders to show
  expanded/collapsed state. File icons: `⚡` for `.hit`, `📝` for `.md`, `🔧` for
  `env.json`, `📋` for `.json`, `📄` for generic.
- **Main pane**: file path breadcrumb → URL bar (method dropdown + interpolated URL) →
  Params/Headers/Body tab bar with a Runner/Text toggle in the corner (`.hit` files only)
  → response panel (status/timing/size + Chroma-highlighted JSON body with search).
- **Footer**: live key hints for whatever's focused.

### 4.2 Navigation model

- **Mouse**: clicking any file in the Explorer selects **and opens** it in one action
  (single click, no double-click, no delay). Clicking a folder toggles its expand/collapse
  state. Bubble Tea's mouse-all-motion mode is enabled app-wide so this works natively in
  the terminal. Hover feedback highlights the element under the cursor.
- **Draggable separator**: the `│` between Explorer and main pane is clickable and
  draggable — mouse-down + drag resizes the Explorer width; release commits. Width is
  clamped between 15 and `terminal_width - 20`.
- **`Ctrl+B`** toggles focus to the Explorer pane. Pressing it again while the Explorer
  is already focused toggles back to the last-focused main pane element — sidebar focus is
  a toggle, not a one-way jump.
- **While the Explorer is focused**: `↑`/`↓` (or `j`/`k` as a vim-style alias) move the
  selection cursor up/down through the currently-visible (i.e. respecting collapsed
  folders) flattened list of nodes.
- **`Enter` on a folder**: toggles it open/closed, accordion-style — expanding reveals its
  children inline in the tree (pushing everything below it down), collapsing hides them.
  Does not move focus out of the Explorer.
- **`Enter` on a file**: opens it in the main pane. Plain files open in the generic text
  editor. `.hit` files open in **Runner view** by default (URL bar + tabs + response
  panel), with the `[ Runner | Text ]` toggle available to switch to raw JSON.
- **`Tab`** cycles focus between the Explorer and the main pane's sub-regions (URL bar →
  tab bar → body/response) when the main pane has focus.
- **`x`** opens a context menu on the currently cursor-highlighted node (New File, New
  Folder, Rename, Delete). Also accessible via right-click on the node.
- **`Ctrl+T`** toggles between Runner and Text view for `.hit` files.
- **`Ctrl+F`** opens search in the response panel.
- **`Enter` on URL bar** opens the method dropdown (GET/POST/PUT/PATCH/DELETE/HEAD/OPTIONS).
- There is no double-click and no double-press anywhere in the open/expand flow, on mouse
  or keyboard.

---

## 5. Autosave & state consistency

Every edit — in Runner view or Text view, on a `.hit` file, `env.json`, or any plain file
— commits to the in-memory model immediately and is persisted to disk without an explicit
save action, and without ever losing or resetting content when switching files or view
modes. This is architected in from the start:

- **One `DocumentModel` per open file path**, created the first time a path is opened in
  the session and kept in an in-memory `Store` for the rest of the session. Re-opening an
  already-open path reuses its model rather than re-reading it. The one exception is an
  edit made *outside* the app (a git discard / checkout, the integrated terminal, another
  editor): `reloadExternalEdits` compares each open file's mtime and size against what the
  model last matched and adopts the disk content when they differ. A document with edits
  that have not reached the write queue wins, so typing is never replaced.
- A single `document.Update(path, fn)` function is the only way any view mutates a
  document's content: lock → apply `fn` → increment a `generation` counter → unlock →
  enqueue a debounced (~150–300ms), per-path serialized disk write carrying that
  generation and a content snapshot.
- At flush time, if a newer generation exists for that path than the one this write is
  carrying, the write is dropped — a fresher one is already queued behind it. This is what
  prevents a slow/stale write from ever clobbering a newer edit.
- **Runner view and Text view for `.hit` files both operate on the same underlying
  struct** — Text view renders a live `json.MarshalIndent` of it and parses keystrokes back
  in when valid; Runner view patches individual fields directly. There is exactly one copy
  of a file's content in memory at any time; switching view modes via `Ctrl+T` is a
  content transformation, never a reload.
- `env.json` follows the identical `DocumentModel`/write-queue pattern — no special-casing.
- The Explorer's tree structure (names/paths/kind/expanded-state) is entirely separate
  from `DocumentModel` and never holds file content.

---

## 6. Tech stack

- **Go 1.23+**
- **TUI**: `github.com/charmbracelet/bubbletea` (with `tea.WithMouseAllMotion()`
  enabled for true hover tracking), `github.com/charmbracelet/bubbles` (textinput, textarea,
  viewport, table), `github.com/charmbracelet/lipgloss`
- **Mouse hit-testing**: `github.com/lrstanley/bubblezone` for precise zone-based click detection
- **Syntax highlighting**: `github.com/alecthomas/chroma` for JSON body/response
- **Code editor**: `bubbles/textarea` as the buffer + a custom Chroma (Dracula) renderer
- **File icons**: `github.com/epilande/go-devicons` for Nerd Font file type icons
- **CLI entry**: `github.com/spf13/cobra` — a single root command; no subcommands needed
  beyond accepting an optional path argument
- **Storage format**: standard library `encoding/json` only — no YAML anywhere in this
  app
- **File watching** (optional, for detecting external edits made outside the app while
  it's running): `github.com/fsnotify/fsnotify`
- **Clipboard** (copy request as curl): `github.com/atotto/clipboard`

## 7. Package layout

```
cmd/hittable/
└── main.go                    # entrypoint; resolves root (CWD or arg), launches TUI

internal/
├── rootdir/
│   └── rootdir.go              # resolves & validates the working root path
├── scaffold/
│   ├── scaffold.go             # idempotent hittable/ + default file creation
│   └── scaffold_test.go        # idempotency + existing-dir tests
├── hitfile/
│   ├── schema.go                # Go struct for .hit, json tags matching §3 exactly
│   ├── schema_test.go           # round-trip marshal/unmarshal test
│   ├── interpolate.go           # <<KEY>> resolution against env.json
│   ├── request.go               # .hit -> net/http request, ExecuteAndCapture, AsCurl
│   ├── capture.go               # capture rules → values, env.local.json merge (v3.7)
│   ├── jsonpath.go              # port of the web app's utils/jsonPath.ts, for capture
│   └── filebody.go              # @file references in a body (docs/file-uploads.md)
├── hitrun/
│   ├── hitrun.go                # headless send: Collect files, Run one (env lookup, redaction, prod guard, ConfineDir)
│   └── json.go                  # Result.Body / Result.JSON: the `run --json` and MCP result shape
├── hitmcp/
│   ├── tools.go                 # the tool table → tool descriptions, handshake instructions, `mcp -h`
│   ├── server.go                # go-sdk server, the six handlers, production gate (multi round-trip)
│   └── workspace.go             # project root discovery, path confinement under hittable/
├── document/
│   ├── model.go                  # DocumentModel + generation counter + ViewMode
│   ├── store.go                  # in-memory Map[path]*DocumentModel + Delete
│   ├── writequeue.go             # per-path debounced, generation-guarded disk writer
│   └── document_test.go          # write-queue race, concurrency, thread-safety tests
├── extensions/                   # Open VSX client, .vsix install/verify, index, trust, themes, snippets, language ids
├── exthost/                      # Node extension host (js/host.js), JSON-RPC, webview server, UTF-16 columns
├── noderuntime/                  # pinned Node.js download / HITTABLE_NODE
├── download/                     # resumable, retrying, SHA-256-verified download; safe zip/tar.gz extract; FreeDisk, ProcessAlive
└── (env.json is read and saved by ui/screens; requests run in hitfile.ExecuteAndCapture;
     the tree lives in ui/components/explorer. The old envfile, httpclient and
     internal/explorer packages were never wired in and were removed.)

ui/
├── theme/
│   └── theme.go                 # dark theme, cyan accents, all Lip Gloss styles
├── components/
│   ├── explorer/
│   │   ├── model.go              # ExplorerComponent struct, New, SetSize, RebuildTree
│   │   ├── update.go             # Update, keyMap, keyboard navigation
│   │   ├── view.go               # View rendering, context menu overlay
│   │   ├── hover.go              # Click, Hover, scroll helpers
│   │   └── contextmenu.go        # Context menu state, rename, add, delete
│   ├── requesteditor/
│   │   ├── urlbar.go              # method dropdown + URL input
│   │   ├── paramstab.go           # JSON params editor with validation
│   │   ├── headerstab.go          # JSON headers editor with validation
│   │   ├── bodytab.go             # raw body textarea
│   │   ├── bodytype.go            # body type inference / Content-Type (mirrors web utils/bodyType.ts)
│   │   └── tabs_test.go           # JSON round-trip, invalid indicator, pretty-print tests
│   ├── responseviewer/
│   │   ├── model.go               # ResponseViewer struct, New, SetSize
│   │   ├── search.go              # Search overlay, doSearch, Next/PrevMatch
│   │   └── view.go                # View rendering, Chroma highlighting, search icon
│   └── texteditor/
│       └── texteditor.go          # vimtea-based editor with status bar
├── screens/
│   ├── model.go                   # MainScreen struct, NewMainScreen, SetSize
│   ├── update.go                  # Update, handleKey, handleMouse, focus routing
│   ├── view.go                    # View, renderRunnerView, renderTabs, renderFooter
│   ├── helpers.go                 # Interpolation, file ops, save/send logic
│   ├── screens_test.go            # Tab click, toggle, Esc, method select, search icon tests
│   └── persist_test.go            # Live persistence tests for params/headers/body
└── app.go                          # root Bubble Tea model, bubblezone manager
```

## 8. Build plan (phases)

**Phase 0 — Root resolution & CLI**
`cmd/hittable/main.go` resolves the working root from `os.Args` (optional path) or CWD,
validates it's a real directory, hands off to `scaffold` then launches the TUI. Uses
`tea.WithMouseAllMotion()` for true hover tracking.

**Phase 1 — Scaffolding**
`scaffold.Ensure(root)`: idempotent creation of `hittable/`, `testcollection/test.hit`,
`notes/sample.md`, `env.json` with the exact default content in §2. Unit tests: running
twice in a row produces no changes on the second run; running against a root that already
has a `hittable/` folder never touches existing files.

**Phase 2 — Data layer**
`hitfile`: struct + JSON marshal/unmarshal matching §3 exactly; round-trip test against
the sample payload (unmarshal → remarshal → structurally equal). `envfile`: flat map
load/save + `<<KEY>>` interpolation, unit tested against `url`, `headers`, `params`, and
`body` fields.

**Phase 3 — HTTP engine**
Execute a resolved request via `net/http`, capture timing (`durationMs`) via
`net/http/httptrace`, compute `sizeBytes`, and populate the exact `response` shape from
§3 (`data`, `status`, `statusText`, `ok`, `headers`, `cookies`, `durationMs`,
`sizeBytes`).

**Phase 4 — Document model & write-through**
Implement `document.Store`, `DocumentModel`, and the generation-guarded write queue from
§5. Explicit race test: fire two rapid `document.Update` calls on the same path before
the first debounce flushes; assert only the final content ever reaches disk, and that no
intermediate write occurs.

**Phase 5 — Explorer**
Whole-root recursive tree with real on-disk ordering, expand/collapse state per folder,
distinct icons per file kind, `/<root folder name>` header (literal leading slash, no
"Explorer:" label). Mouse click selects-and-opens a file or toggles a folder in one
action. Arrow-key (and `j`/`k`) navigation through the flattened visible-node list when
focused. `Enter` on a folder = accordion toggle, no focus change. `Enter` on a file =
open in main pane. `Ctrl+B` toggles focus into/out of the Explorer. Hover feedback on
all items. Context menu via `x` key or right-click.

**Phase 6 — Request editor + response panel**
URL bar with method dropdown (Enter to open, arrows to navigate, Enter to select, Esc to
close) and live `<<KEY>>` interpolation. Params/Headers/Body tabs. Send action (`Ctrl+Enter`).
Response panel with Chroma JSON highlighting and search overlay (`Ctrl+F`).

**Phase 7 — Generic text editor**
Plain-text buffer for any non-`.hit` file, same write-through autosave via
`document.Update`.

**Phase 8 — Polish & QA gate**
- `go build ./...` and `go test ./...` pass.
- All 11 maintenance items verified (see §9).

---

## 9. Keybinding reference (current, canonical)

All bindings use `Ctrl+<key>` for cross-platform compatibility. macOS terminals that
support the Kitty keyboard protocol may additionally receive `Cmd+<key>`, but only
`Ctrl+<key>` is guaranteed to work everywhere. Bubbletea v1.3.10 does not support the
Kitty keyboard protocol, so `Cmd+Enter` is not available — `Ctrl+R` is the guaranteed
send binding.

| Action                | Binding         | Context              |
|-----------------------|-----------------|----------------------|
| Quit                  | `ctrl+c`        | Global               |
| Help                  | `?` / `F1`; `↑↓`/wheel scroll it | Explorer / Global (full keyboard reference) |
| Toggle Explorer       | `ctrl+b`        | Global               |
| Send Request          | `ctrl+r` / `ctrl+⏎` | Global (.hit open) |
| Save now              | `ctrl+s`        | Global (autosave is always on) |
| Toggle Runner/Text    | `ctrl+t`        | Global (.hit open)   |
| Copy as curl / body   | `ctrl+y`        | Runner / Response    |
| Close File            | `esc`           | Main pane            |
| Next / Prev pane      | `tab` / `shift+tab` | Main pane        |
| Move Up / Down        | `↑`/`k`, `↓`/`j` | Explorer            |
| Top / Bottom          | `g` / `G`, `home` / `end` | Explorer, Response |
| Page Up / Down        | `pgup`/`ctrl+u`, `pgdown`/`ctrl+d` | Explorer, Response |
| Open / Expand         | `enter` / `l`   | Explorer             |
| Collapse / Parent     | `h`             | Explorer             |
| Context Menu          | `x` / right-click | Explorer           |
| New File / Folder     | `ctrl+n` / `ctrl+f` | Explorer         |
| Rename / Delete       | `ctrl+e` / `ctrl+d` | Explorer         |
| Refresh tree          | `r`             | Explorer             |
| Method picker         | `enter`         | URL bar focused      |
| Cycle method          | `ctrl+←` / `ctrl+→` | URL bar focused  |
| Pick method           | `←/→`, first letter, `enter` | Picker open |
| Switch tab            | `←/→`, `1-4`    | Tab bar focused (Params · Headers · Body · Capture) |
| Switch tab            | `alt+1-4`       | Editor focused       |
| Format body JSON      | `ctrl+l`        | Body tab focused     |
| Body type             | `alt+t` (`⌥t` sends `†`), click a name on the `type:` line | Body tab focused (json · text · form · multipart · file; sets Content-Type unless it is a custom one) |
| Attach file           | `alt+a` (`⌥a` sends `å`); in the palette `alt+a` again types a path; `⇥` completes | Body tab focused (find palette in a project, path prompt in single-file mode) |
| Search Response       | `ctrl+f`        | Runner view          |
| Search Next / Prev    | `enter`/`n`, `shift+enter`/`N` | Search |
| Response headers      | `h`             | Response focused     |
| Delete Confirm        | `y` / `n`       | Delete confirmation  |
| Editor: undo / redo   | `ctrl+z` / `ctrl+y` | Text editor      |
| Editor: find / next   | `ctrl+f`, then `⏎`/`↓` next, `↑` prev, `F3` | Text editor (every match highlighted, `n of m` count) |
| Editor: replace       | `⇥` (or `ctrl+f` again) in the find bar; `⏎` replace & next, `ctrl+a` replace all | Text editor (each is one undo step) |
| Editor: go to line    | `ctrl+g`        | Text editor          |
| Editor: word jump     | `ctrl+←/→`, `alt+←/→` | Text editor    |
| Editor: indent        | `tab` (2 spaces) | Text editor         |
| Editor: leave         | `shift+tab`     | Text editor → Explorer |
| Editor: fold          | `ctrl+o`, click `▾`/`▸` | Any editor (folds the innermost block at the cursor) |
| Editor: fold all      | `alt+o` (`⌥o` on macOS, which sends `ø`), click `[ ▾ Collapse ]` / `[ ▸ Expand ]` in the header | Text view (collapses every block, or expands them all when any is collapsed) |
| Editor: suggestions   | 2 typed chars or `ctrl+space`; `↑↓`/`ctrl+p/n` select, `⇥`/`⏎` accept, `esc` close | Any editor (buffer identifiers + language keywords; `.hit` files also get schema keys, HTTP verbs and header names) |
| Editor: wrap / h-scroll | `alt+z` (`⌥z` on macOS, which sends `Ω`), `shift+wheel`, wheel-left/right | Any editor |
| Editor: select        | drag, `shift+←→↑↓`, double-click word, `ctrl+a` | Any editor |
| Editor: copy/cut/paste| `ctrl+c` / `ctrl+x` / `ctrl+v` | Any editor (ctrl+c quits only without a selection) |
| Send (mouse)          | click `▶ Send`  | URL bar              |
| Terminal toggle/focus | `ctrl+j`, `ctrl+\``, click strip | Global (`ctrl+j` is the reliable one; ctrl+` only in terminals that emit NUL for it) |
| Terminal leave        | `ctrl+b`        | Terminal focused (all other keys go to the shell) |
| Terminal select/copy  | drag, then `ctrl+c` | Terminal focused (ctrl+c interrupts the shell only with no selection) |
| Terminal resize       | drag the `▸ TERMINAL` strip | Terminal open (a still click still toggles / focuses) |
| Git panel             | `ctrl+g` (outside editors), `alt+g`, `F5`, `g` in explorer, click `⎇ Git` | Global |
| Git: sections         | `1-5`, `h`/`l`, `←/→`, click | Git panel: Status · Commits · Branches · Stashes · Blame |
| Git: list ⇄ diff      | `tab`, click    | Moves the keyboard between the file list (left) and the diff (right); `esc` returns to the list |
| Git: diff lines       | `jk`/`↑↓`, `shift+↑↓`, `s`, `u`, `d`, click `[ ⟲ revert ]` / `[ + stage ]` / `[ − unstage ]` on a hunk header | Diff focused: move · select lines · stage / unstage-or-revert / revert the selection or the cursor's hunk (revert confirms) |
| Git: diff layout      | drag `│` (list width, split columns), drag `─` (list / graph), `z`/`alt+z`/`⌥z`, `v`, `w` | resize · wrap lines · inline⇄split · ignore whitespace |
| Git: whole file       | `F`, click `[full]` in the header; click or `⏎` on a `⋯ n unchanged lines` row | whole file ⇄ only the changes · show one folded run |
| Git: edit in split    | click the new (right) side of a split diff | the editor takes the right column at that line, the index side on the left. Live diff (`editdiff.go`): removed lines red on the left, added lines green in the editor, `⟲` / `+` per hunk in the 5-cell gutter between them (revert in the buffer, undoable · stage via `git apply --cached --unidiff-zero` without leaving the editor); `esc` saves and returns |
| Resize cursor         | hover any splitter | the splitter lights up; terminals that honour OSC 22 (kitty, Ghostty, WezTerm, foot, xterm) also show a resize pointer |
| Git: status           | `+`/`s` `−`/`u` `a` `A` `e` `v` `z` `d` `D` `c` `S` `p` `P` `f` `⏎` `/` | stage · unstage · stage all · unstage all · edit in preview · inline⇄split · wrap lines · discard · undo all · commit · stash · push · pull · fetch · open/collapse · filter |
| Git: commit type      | `←/→`, first letter, `⏎`, `esc` | Type picker (conventional repos only) |
| Git: compose message  | `ctrl+s` commit · `esc` cancel | Message editor (full text editor: undo, selection, folding) |
| Markdown view         | `ctrl+t` cycles Text → Preview → Split; click `[ Text | Preview | Split ]` | .md file open |
| Preview scroll        | `jk` `↑↓` `pgup/pgdown` `g/G`, wheel | Preview focused (tab ⇄ editor in split) |
| Find file             | `ctrl+p`, `/` in explorer, click `Find` | Global (fuzzy, skips node_modules etc.) |
| Extensions panel      | `alt+x` (`⌥x` sends `≈`), click `Extensions` in the navbar | Global. Left: search (`@installed` filters), list; ⏎ installs or opens the page, `tab` ⇄ page. Page: `jk` scroll, `1/2/3` `←/→` Details · Features · Changelog, `i` install, `u` uninstall, `e` enable/disable, `U` update; buttons click. `esc` clears the search, then closes |
| Command palette       | `alt+p` (`⌥p` sends `π`), `ctrl+shift+p` where the terminal reports it | Global: hittable's extension commands and every command enabled extensions contribute |
| Extensions: hover     | `alt+h` | Text editor (an extension's hover box at the cursor; any key closes it) |
| Extensions: navigate  | `F12` definition · `shift+F12` references · `F8` next problem | Text editor |
| Extensions: edit      | `F2` rename · `alt+.` quick fix · `alt+shift+f` (`⌥⇧f` sends `Ï`) format | Text editor |
| Extensions: pickers   | type to filter, `⇥` checks rows of a multi-select list, `⏎` choose, `esc` cancel | Palette list (extension quick picks, input boxes, message buttons) |
| Live grep             | `alt+f`, `tab` inside the palette | Global (ripgrep → git grep → walk) |
| Git: commits          | `f` `/` `y` `J/K` | file↔repo history · search · hash · scroll diff |
| Git: branches         | `⏎` `n` `d` `f` | checkout · new · delete · fetch |
| Git: stashes          | `⏎` `s` `d`     | pop · stash · drop |
| Git: blame            | `⏎` `b`         | go to line · toggle inline blame in editor |
| Git: command output   | `!`             | full output of the last git command; opens by itself when one fails (a hook refusing a commit). `jk` scroll · `y` copy all · `esc` back |
| Click                 | mouse left      | Everything: files, folders, tabs, toggle, method, URL cursor, editor cursor, response, body/headers label |
| Scroll                | wheel           | Explorer, editor, response |
| Select any text       | drag over it, then `ctrl+c` | Anywhere: explorer, response, preview, help, git lists; editors, the terminal panel and the git diff keep their own selections |
| Resize explorer       | drag `│`        | Separator (`ctrl+b` is the only keyboard toggle; arrows never leave the sidebar) |
| Resize runner split   | drag the border between the editor and response boxes | Runner view |
| Resize markdown split | drag the seam between editor and preview | Markdown split view |

## 10. Changelog

<<<<<<< Updated upstream
### v3.8 — `hittable mcp`
- `hittable mcp [path] [--allow-production]` (`cmd/hittable/mcp.go`) serves MCP over
  stdio with the official Go SDK (`modelcontextprotocol/go-sdk` v1.9, protocol
  2026-07-28 and older). Stdout carries only JSON-RPC; no TUI, update check, model or
  extension host starts.
- `internal/hitmcp`: six tools — `list_requests`, `get_request`, `get_environment`
  (readOnly), `set_variables`, `save_request` (idempotent, not destructive),
  `run_request` (destructive, openWorld) — with typed inputs, output schemas and tool
  errors as `isError` results. `tools.go` is the one list behind the tool descriptions,
  the handshake instructions and `hittable mcp -h`; a test checks all three against
  `tools/list`.
- Root: the path argument or the working directory, then up to the nearest folder
  holding `hittable/` (none: the start folder; `set_variables` / `save_request` create
  `hittable/`). Every tool path is cleaned, symlink-resolved (`hitrun.RealPath`, which
  resolves the existing prefix of a path that does not exist yet) and must stay under
  `<root>/hittable/`; files a folder run or listing walks into are checked again.
- `hitrun`: the `--json` result shape moved in (`Result.Body`, `Result.JSON`), so
  `hittable run --json` and MCP return the same objects. `Options.ConfineDir` refuses
  `@file` uploads outside the project (MCP sets it; `hittable run` does not).
  `Options.Confirm` lets a caller decide production sends; `Redactor(envPath)` is exported.
- Production: under protocol 2026-07-28 a server may not send elicitation while serving
  a call, so `run_request` returns an input-required result (SEP-2322) listing every
  guarded request *before anything is sent*, and the retried call reads the answer from
  `InputResponses` — a retry never sends a request twice. The SDK turns this into a
  plain `elicitation/create` for older clients. No elicitation support → refused;
  `--allow-production` (user-only) skips asking. `set_variables`, `vars` and capture
  cannot touch `HITTABLE_PRODUCTION`. `set_variables` never writes `env.local.json`, and
  notes when a key it set is shadowed there.
- `get_request` redacts the marshalled file as text, so a token in the saved response
  shows as `«KEY»`. `save_request` merges onto an existing file (keeps `response` and
  unknown keys), validates method, JSON bodies (with `<<VAR>>` stood in by `0`),
  `@file`/multipart syntax and capture rules, and refuses to overwrite a broken file.
- Release: `mcpb/pack.sh` builds `hittable_<tag>_<os>_<arch>.mcpb` (manifest 0.3, a
  required "Project folder" directory setting passed as the path); CI runs the binary
  inside the linux/amd64 one. The `registry` job publishes `mcpb/server.json`
  (`io.github.Pantho-Haque/hittable`, one `mcpb` package per asset with `fileSha256`)
  through `mcp-publisher login github-oidc` — only when the repository variable
  `MCP_REGISTRY_PUBLISH` is `true`.
- Tests: per tool over in-memory transports against an `httptest` API (collection build
  with capture, merge/validation, truncation, path / symlink / upload escapes, no secret
  in any result, production refused / declined / approved once / allowed), and the real
  binary over stdio (`TestMCPStdio`: every stdout line is JSON-RPC).

### v3.7 — Capture
- `.hit` files gain an optional `capture` object (§3): after a 2xx response each rule's
  value is merged into `env.local.json`, so a login request feeds `<<TOKEN>>` to every
  other request. Sources: `$.path` (`hitfile/jsonpath.go`, a port of the web app's
  `utils/jsonPath.ts` — parse and query, same errors), `header:Name` (any case),
  `cookie:name`. A path matching several values is refused rather than resolved by map
  order, which differs between Go and JS. Values: strings as-is, numbers and booleans as
  JS `String()`, objects/arrays as compact JSON. Names with `<`, `>` or spaces and
  `HITTABLE_PRODUCTION` are refused.
- `HitFile` has its own `MarshalJSON`/`UnmarshalJSON`: unknown keys survive in `Extra`
  and are written after the known ones, sorted; `capture` is omitted when empty, so
  existing files are byte-for-byte unchanged. Every `json.Unmarshal` into a `HitFile`
  (Text view, `sameRequest`, git) keeps them automatically; `currentHit` copies `Extra`
  across Runner edits.
- Runner: a fourth tab, **Capture** (`4`, `alt+4`, click), a `jsonTab` with its own hint.
  `responseMsg` carries the rules as sent; `applyCapture` runs even if the user switched
  files, writes through the document when `env.local.json` is open (generation + write
  queue, so the next autosave cannot undo it; `reloadEnv` layers that document's
  unflushed content), sets the values on `EnvData`, and reports `captured TOKEN` or the
  first warning in the status line. `MergeLocalEnv` adds `env.local.json` to
  `hittable/.gitignore` when missing and never replaces a broken file.
- `hittable run` applies capture after each request (`Result.Captured`,
  `CaptureWarnings`; `--json` `captured` / `captureWarnings`) and rebuilds the redactor,
  so the login response prints `«TOKEN»`.
- Web app: `parseHitFile` / `serializeHitFile` keep unknown keys and `capture` in the same
  order; a Capture tab (JSON and Table modes, count badge, explanation) in `TabEditor`;
  `UrlBar` applies capture after a 2xx and calls `saveCaptured` (workspace context: queued
  behind editor writes, merges, reloads env, updates an open `env.local.json`), with a
  notice naming what was captured. Extension cookies (`chrome.cookies` list) are read too.

### v3.6 — `hittable run`
- `hittable run <file | folder | pattern>...` sends requests without the UI
  (`cmd/hittable/run.go`) on top of `internal/hitrun`, which the MCP server will
  reuse. `hitrun.Collect` keeps argument order, walks folders in path order
  (hidden folders skipped), expands quoted globs and dedupes by absolute path;
  `hitrun.Run` resolves against `hitfile.FindEnv` (moved from `ui/screens`, which
  now calls it) + `env.local.json` + `--var`, refuses unsafe methods to a
  `HITTABLE_PRODUCTION` env without `--yes`, and only writes the response back
  with `--save`.
- Every `env.local.json` value of 4+ characters is replaced with `«KEY»` in what
  is printed (URL, headers, body, errors), longest first — the output is meant to
  be read by CI logs and AI agents.
- Output: a status line per request (`✓`/`✗`, status, ms, size), the indented
  body cut at `--max-body` (16000 bytes, cut on a rune boundary), unknown
  variables, a summary. `--json` is NDJSON: `type: result` per request and
  `type: summary`. Exit status 0 / 1 (failed or skipped by `--bail`) / 2 (usage);
  `main` exits with an `exitCode` error's code without printing `error:`.
=======
### v3.8 — No model in the app (for now)
- The AI features and model management moved to `/modellab` at the repo root while the
  model is built. The app has no model code: `internal/llm`, `llmhost`, `codecomplete`,
  `reqassist`, `agent` and `appconfig` are gone, as are `hittable model …`, `hittable agent`,
  the `HITTABLE_AI*` variables, inline suggestions (`texteditor/ghost.go`, `tab`/`alt+→`),
  `.hit` help (`alt+w` / `alt+y`), and the model rows on the welcome screen and in help.
- The Git panel keeps its heuristic commit draft: `c` opens the type picker, then the
  editor on `commitmsg.Generate`'s draft; `ctrl+s` commits through `Repair`, `esc` keeps
  the draft. The streamed model draft, `ctrl+r` redraft, `gitpanel.Drafter` and the
  prompt / grammar / echo / grounding code in `commitmsg` (`Draft`, `BuildRequest`,
  `Pack`, `spec.go`, `Source`) are removed.
- The download helpers the extension and Node.js installers share moved from `llmhost`
  to `internal/download`: `Verified` (was `DownloadVerified`), `ExtractArchive`,
  `FreeDisk`, `ProcessAlive`, `Progress`, `ErrChecksum`, `ErrUnsafeArchive`, with their tests.
  `hithome` lost the runtime / models / run / config.json paths only the model used.

### v3.7.1 — Body drafts that finish; extension hosts that exit
- **Body drafts.**
  - **Repeat penalty:** `llm.Request.DRY` sends llama.cpp's `dry_multiplier`, at 0.8 on body
    drafts. A small model repeating a key or a nested object until `max_tokens` used to cut
    the JSON off.
  - **Rescue:** `reqassist.ParseBody` rescues a reply cut off mid-list (`closeCutOff`). It keeps
    everything up to the last complete member or element and closes the brackets, so the user
    gets an editable body instead of an error.
  - **Telling them apart:** `BodyComplete` distinguishes a whole reply from a rescued one.
    `trainds hit-accept` never trains on a rescued one, and aieval reports
    `body · finished (not cut off)`.
- **Commit drafts:** `ground` now counts the hunks a small change's prompt includes
  (`spec.Shown`, set in `draft`) as shown to the model. A correct bullet naming a file or an
  identifier from them used to be rejected as invented, and the draft fell back to the
  heuristic.
- **Extension host:** `host.js` exits when its stdout breaks. Before, with stdin still open (macOS
  has no parent-death signal), logging the EPIPE wrote to stdout again and spun one core
  forever in the uncaught-exception handler. Orphans of `TestExtensionThroughRealTerminal` did
  this. Covered by `TestHostExitsWhenStdoutBreaks`.

### v3.7 — `hittable agent`
- `internal/agent`: a coding agent on the local model, over OpenAI tool calling
  (`llm.Request.Tools`, `Response.ToolCalls`, `RoleTool` messages; arguments read as a
  string or an object).
  - **Tools:** `list_dir`, `read_file` (numbered lines, ranges), `search` (regex or literal;
    skips .git/node_modules/secrets), `edit_file` (exact, unique `old_text`, with a diff),
    `write_file`, `run_command` (`sh -c` in the folder, timeout, head+tail output).
  - **Confinement:** every path is resolved inside the root, with `..`, absolute paths and
    symlinks out refused, and `.git` never written.
  - **Approvals:** edits, writes, commands and reading secret-looking files go through
    `Approve`; nil denies.
  - **History:** cut to a byte budget, oldest tool output elided first.
  - **Small-model fallback:** `<tool_call>` JSON written as text is read back.
  - **Limits:** a step limit (`ErrStepLimit`).
  - The system prompt and tool names are the training format.
- `hittable agent [PROMPT]`: a REPL (`/yes`, `/ask`, `/changed`, `/clear`, `/exit`; ctrl+c
  stops a task) or one task, with flags `--gguf`, `--endpoint --model`, `--yes`,
  `--max-steps`, `--ctx 16384` (`Supervisor.SetContextSize`) and `--save`. Diffs are shown
  for approval. Without a terminal nothing is approved unless `--yes`.
- modellab:
  - an `agent` eval task (`evalsets/agent`, `eval.AgentCase` with file / answer / unchanged
    / `command_ok` checks, run in throwaway folders with commands limited to
    `eval.AgentCommands`), and `aieval validate`;
  - gates and report rows for the agent;
  - `trainds agent`, where the teacher solves teacher-written tasks in the real harness and
    only passing trajectories are kept;
  - `train.py` trains every assistant turn of a trajectory.
  - Claude-written eval cases are marked evaluation-only and refused as training input.

### v3.6.1 — hittable's own model; run it yourself
- The Qwen2.5-Coder-3B pin is gone. `artifacts.go` pins `Pantho-Haque/hittable-0.8b-GGUF` /
  `hittable-0.8b-q4_k_m.gguf` (Qwen3.5-0.8B fine-tune, Apache-2.0), with `ModelRevision`,
  `ModelDownloadBytes` and `ModelSHA256` left empty until `modellab/finetune/publish.sh`
  uploads it and `go run ./modellab/cmd/pin` writes them from the Hugging Face API (it
  refuses a private or gated repo).
- `llmhost.ModelPublished()` gates the download. Unpublished, `Preview` shows `not published
  yet` and counts no model bytes; `Install` fetches the runtime alone (`installer.noModel`);
  `model enable` explains how to run a file instead. The stale-pin cleanup removes the old
  GGUF on the next install. `TestArtifactTableIsWellFormed` accepts either a fully empty or
  a fully pinned model, never half of each.
- `hittable model test | ask | serve`, with `--gguf FILE`. They fall back to
  `HITTABLE_AI_GGUF`, then the installed published model.
  - `test` runs the app's own commit / completion / body / explain prompts once each, and
    reports times and resident memory. The commit check uses the staged changes, or a
    built-in sample repository.
  - `serve` keeps a private server on 127.0.0.1:8090 (`llmhost.NewPrivateOn`, a fixed-port
    private server) and prints curl lines.
- `ModelRAMBytes` is an estimate (1.1 GB) until the published file is measured; `pin --ram`
  records it.

### v3.6 — modellab, and the model's three jobs
- **`shellapp/modellab/`** holds the replacement of the local model: the plan, a dated
  `JOURNAL.md`, `models.json` (candidates pinned to a Hugging Face commit + SHA-256),
  eval sets, saved results, `cmd/aieval` (tests any GGUF the way the app runs it:
  `run`, `compare` with ship gates, `try commit|fim|body|explain`, `build`),
  `cmd/trainds` (the training set in the app's exact prompt formats; labels kept only
  when the app's own checks accept them) and `finetune/` (teacher labels via vLLM,
  Unsloth bf16 LoRA on Qwen3.5-0.8B, merge, GGUF export). Nothing in it ships.
  The goal is one Apache-2.0 0.8B GGUF (~0.53 GB) for every job; the pinned
  Qwen2.5-Coder-3B is under the Qwen Research licence.
- `HITTABLE_AI_GGUF` runs a candidate GGUF in the real app (`model status` shows it;
  installs still fetch the pinned file). `llmhost.NewPrivate` starts a server that is
  never shared; private servers (and the install smoke test, which used to) no longer
  write the shared run file, so another window can no longer adopt a server about to
  be stopped. An install now removes runtimes and GGUFs that are no longer pinned.
- `internal/llm`: an `/infill` route (`InputPrefix` / `InputSuffix` / `InputExtra`,
  `cache_prompt`), `NoThinking` (`chat_template_kwargs.enable_thinking=false`), and
  `Config.Model` stamped on requests that name none.
- Config keys that were documented but ignored now work: `ai.model` (sent only to a
  configured endpoint; the default is now empty), `maxPromptBytes`, `idleMinutes`,
  `temperature`. New: `ai.completion`, `ai.assist` (+ `HITTABLE_AI_COMPLETION`,
  `HITTABLE_AI_ASSIST`), both off until a model passes its gate.
- Commit drafts: the repository's commitlint config is read, not run
  (`commitmsg.LoadRules`: `type-enum`, `scope-enum`, `header-max-length`, from
  `commitlint.config.*`, `.commitlintrc*` or package.json, stopping at the repo root);
  a scope outside `scope-enum` is rejected and dropped by `Repair`. Five recent
  subjects are shown as style examples (`Digest.Recent`). Thinking is off. A streamed
  draft that is rejected now gets the same one re-ask as `Draft`, rather than going
  straight to the heuristic.
- **Inline suggestions** (`texteditor/ghost.go`, `screens/ai_assist.go`): 300 ms after
  typing stops with only closing punctuation after the cursor, the screen sends
  `codecomplete.Request` off the UI goroutine; the answer shows dimmed at the cursor
  only if the buffer revision and cursor still match. `tab` accepts as one undo step,
  `alt+→` one word, `esc` dismisses (`PromptOpen` covers it, so esc never closes the
  file), any other key drops it. Secret-looking files are never sent.
- **.hit help** (`internal/reqassist`): `alt+w` asks for one line and drafts the body
  as JSON (`response_format: json_object`, `<<KEY>>` placeholders from env key names
  only), applied as one undo step; `alt+y` explains the response in the palette.
  Credential headers are redacted; a secrets canary test proves no value leaks. esc on
  the spinner drops the answer.
>>>>>>> Stashed changes

### v3.5.7 — Precise scrolling
- Scrolling overshot: Bubble Tea v1 builds a frame after every message, and a
  trackpad sends wheel events faster than a frame was built on a big file (6.6 ms
  per tick in the editor at 160×40), so they queued and the view kept moving after
  the hand stopped. Two fixes:
  - `ui/app.go` coalesces frames: wheel and pointer-motion events are applied as
    they arrive, but within 16 ms of the last frame `View` returns that frame and
    one `frameMsg` tick draws the latest state. Keys, clicks and every other
    message draw at once.
  - The editor no longer splits the whole buffer on every frame. The textarea
    stamps a content revision (`Model.Rev`, unique across copies) in every
    mutating entry point, and `TextEditor.derive` caches the lines, the longest
    line and the fold regions per revision. A wheel tick in the editor is now
    ~2 ms including the frame, its update ~0.1 µs (`BenchmarkWheelEditor`).
- Every pane scrolls one row per wheel event; the Extensions panel moved 3.

### v3.5.6 — Whole-file diffs with folds
- A changed file's diff now carries the whole file (`gitx.DiffFull`, `--unified=1000000`),
  and `regroup` (`gitpanel/fold.go`) splits git's single full-context hunk back into
  one hunk per change group (changes within 6 unchanged lines stay together). Each
  hunk starts 3 lines above its change; the first keeps the lines above it and the
  last the lines below, so every line is in exactly one hunk and the hunk buttons,
  `s`/`u`/`d` and `SubPatchLines` still act on one change.
- Runs of unchanged lines draw as one `⋯ n unchanged lines` row (3 lines kept beside
  each change, at least 3 hidden). Rendering goes through `visibleDetail` (a NUL-prefixed
  stand-in per closed fold) and maps rows back to detail indexes, so selection, line ops
  and line numbers are unchanged; split view advances its numbers past a fold. Click
  or `⏎` opens one fold, `F` / `[full]` shows the whole file or folds it all again,
  keeping the top line in view. Open folds reset when another file loads.

### v3.5.5 — Current VS Code API, Install anyway
- `extensions.APIVersion` was 1.105.0, a year behind VS Code (1.144), so extensions
  whose every build needs a newer engine (Thunder Client: `^1.107.0`) could not be
  installed at all. It now tracks the current VS Code release, as other VS
  Code-compatible editors do; engines.vscode is the newest API an extension may use,
  and the host logs any API it lacks when called.
- `extensions.InstallAnyway` / `hittable ext install --anyway` / the page's
  **Install anyway** button take the newest build regardless (`ErrEngine` marks the
  refusal). A failed install's reason shows on the extension's page with
  **Try again**, instead of only in the footer.

### v3.5.4 — Git command output
- A failed git command (a commit a pre-commit / commit-msg hook refused, a rejected
  push, a pull that stops) opens its full output in the Git panel's detail pane:
  `✖ commit failed (exit 1)`, the command (`git commit -m <message>`), a one-line hint
  naming the hook, then every line it printed — stdout and stderr interleaved in the
  order they came (`gitx.CmdError.Output`, collected through one locked buffer) —
  wrapped to the pane, with error / warning / ok lines tinted. It scrolls, selects and
  copies like a diff (`y` copies all of it); `esc` or a click in the list goes back,
  `!` toggles it, and successful commands keep their output for `!` without opening.
  The footer's one-line reason names the first reported error (`CommitFailure`).
- A refused commit keeps its message: the next `c` reopens it as written.
- The web app's ESLint ignores `shellapp/`: lint-staged linted the extension host's
  CommonJS (`require()`) with the Next.js rules and failed every commit that touched it.

### v3.5.3 — Sharp icons, smooth list scrolling
- In kitty and Ghostty (`TERM_PROGRAM=ghostty`, `KITTY_WINDOW_ID`, `TERM=xterm-kitty`;
  not under tmux/screen), icons go through the kitty graphics protocol
  (`extpanel/kitty.go`): each (icon, size) is uploaded once as a PNG of at most 128 px
  with a virtual placement in cells (`a=T,U=1,c,r,q=2` — `q=2` so the terminal never
  answers into stdin), in 4 KB chunks, and drawn with Unicode placeholders (U+10EEEE plus
  the row/column diacritics, foreground = the 24-bit image id). The upload is prefixed to
  the panel's frame for a second after it is first needed, so a dropped frame cannot lose
  it and the renderer's line diff keeps it from being written twice; a resize or
  reopening the panel sends it again; quitting deletes the images. Half blocks remain the
  fallback; `HITTABLE_IMAGES=blocks|kitty` overrides detection.
- The list draws only the rows inside its window (a frame is ~1 ms with 40 entries,
  `BenchmarkScrollFrame`), and a wheel notch moves one entry (3 lines) in the list, 3
  lines on the page.

### v3.5.2 — Icons, accordion, hover focus, the machine's Node
- The panel draws each extension's real icon with half blocks (`extpanel/icon.go`): a
  6×6-pixel picture per list entry and 12×12 on the page, box-filtered from the PNG,
  composited over the row's background (fully transparent cells keep the terminal's).
  Icons are fetched with at most four downloads at once, cached in
  `~/.hittable/extdata/icons`, decoded once and rendered once per size and background;
  the initials tile shows until one arrives, and for SVG icons.
- The list is collapsible sections (`▾ INSTALLED  n`, `▾ POPULAR ON OPEN VSX  n`,
  `▾ OPEN VSX  n`): ⏎ or a click on a header folds it, `←/→` fold and open. Entries are
  three lines: name with ✓ / ⏸ and version; description; publisher, installs, rating.
- The pane under the pointer takes the keyboard, rows highlight on hover, and the wheel
  scrolls the pane it is over — the list by line without moving the selection (so no
  page reloads while scrolling), the page two lines per notch.
- The page has a Setup checklist from "downloaded · signature verified" through Node.js,
  folder trust and the extension host to Active, each step done / in progress / waiting
  on a button / failed with what to do. The host reports `ext/activating`,
  `ext/activated` and `ext/failed` per extension for it; a Node install streams each
  line of its output into the Node step.
- The README tab runs through `CleanMarkdown` before the Markdown preview: badges and
  images go, inline HTML (`<h2>`, `<a>`, `<b>`, `<br>`, lists, tables) becomes Markdown,
  HTML-indented text loses the indentation that made it look like code, blank runs
  collapse; fenced code is left alone.
- `noderuntime` now uses the Node on the machine (`Find`: HITTABLE_NODE, PATH, nvm, fnm,
  Volta, asdf, mise, Homebrew, the standard locations, then older hittable installs;
  Node 20+, newest first, `--version` cached per binary and the answer for 5 s). With
  none, `InstallGlobal` installs Node for the account: `brew install|upgrade node`,
  `winget install OpenJS.NodeJS.LTS`, or the official build (SHA-256) in
  `~/.local/lib/nodejs` with node/npm/npx/corepack linked into `~/.local/bin` (an
  existing file there that is not its own link is left alone). No sudo. `Remove` only
  deletes what it installed. The private `~/.hittable/node` download is gone.

### v3.5.1 — Extensions panel
- `ui/components/extpanel`: VS Code's Extensions view in the main pane (`alt+x`, a
  navbar button). Left: a search box (debounced 300 ms; `@installed` filters what is
  installed) over sections — Installed, Popular on Open VSX (the registry's most
  installed, loaded once), or the results. Right: the selected extension's page — an
  initials tile (a terminal cannot show its PNG icon), name, version, publisher with the
  verified mark, installs, rating, licence, update date, then buttons (Install ·
  Uninstall · Enable/Disable · Update to x · Set Color Theme) and one banner for what
  stands between it and running (Trust this folder, Download Node.js with live
  progress, what the terminal cannot show). Tabs: Details (README, glamour), Features
  (commands, settings, languages, themes, snippets, keys, views, activation, built
  from the manifest — local when installed, the registry's otherwise), Changelog.
  Installed extensions show their local README at once.
- Nothing blanks while loading: a search keeps the previous list under a spinner line,
  a page keeps its cover while the registry and README load, and an install turns the
  button into a spinner with its percentage. Background results arrive as
  `extpanel.Msg`; the spinner runs while `Panel.Busy()`.
- The palette has a loading state (`Items.Loading`): references, quick fixes, symbols,
  rename and tree views show a spinner in the open palette until the answer replaces
  it, instead of the palette closing and the list popping up later. Esc cancels; an
  answer that arrives after that is dropped.
- `extensions.Details` / `FetchText` / `FetchManifest` / `LocalDoc`, and
  `Install("id@latest")` re-resolves an installed extension (the Update button).

### v3.5 — VS Code extensions
- Extensions install from Open VSX (`internal/extensions`): `Resolve` queries the
  target-platform and universal builds, newest first, and takes the newest stable one
  whose `engines.vscode` accepts `APIVersion` (pre-release only when nothing stable
  fits). Downloads go through `llmhost.DownloadVerified` (resume, retry) against the
  registry's SHA-256, then the `.sigzip`'s Ed25519 signature over the raw `.vsix` bytes
  is checked with the publisher key the registry names. A refused install leaves
  nothing behind; staging folders are `.tmp-*` and swept. Dependencies install first,
  pack members best-effort; proposed APIs, Microsoft-licensed ids and a registry that
  serves a different id are refused. `extensions.json` is written atomically under an
  O_EXCL lock shared by every window and the CLI. Trust (`Trust`/`Trusted`) is per
  folder, with symlinks resolved.
- Themes, snippets and contributed languages work without Node: `ThemeChoice.ChromaStyle`
  maps TextMate scopes to Chroma tokens (most specific prefix rule wins, includes
  followed), `ExpandSnippet` resolves tabstops/placeholders/choices/variables, and
  `LanguageID` puts contributed languages ahead of the built-in table.
- Extensions with code run in `internal/exthost`: Node runs the embedded `js/host.js`,
  which provides the `vscode` module (CommonJS via `Module._load`, ES modules via
  `module.registerHooks` or `module.register`), a per-extension API (Proxy stubs log any
  API the host lacks instead of throwing at import), activation events (implicit ones
  from contributions included), configuration from `contributes.configuration` defaults
  + `~/.hittable/settings.json` + `.vscode/settings.json`, documents with incremental
  changes, diagnostics batched per tick, providers for completion/hover/definition/
  references/formatting/code actions/rename/signature help/symbols, tree views, webviews,
  mementos and secrets (a 0600 file). JSON-RPC is one object per line on stdin/stdout;
  the extensions' own stdout and console are captured as log messages so they cannot
  corrupt it. The host runs in its own process group and is killed with its children;
  it exits when its stdin closes.
- `internal/noderuntime` pins Node v24.22.2 with per-platform SHA-256 and sizes; it is
  downloaded only on request (`hittable ext node install`, or the prompt after installing
  an extension with code). `HITTABLE_NODE` overrides it (Node 20+). musl and glibc < 2.28
  are detected before downloading; Rosetta gets the arm64 build.
- UI (`ui/screens/ext*.go`): positions cross the RPC boundary in UTF-16 (`exthost.ToUTF16`
  / `FromUTF16`). Every edit, open, save and disk reload is forwarded (`extChanged` is a
  no-op when the text is unchanged, so it runs after every key). Host requests become
  palette lists (`palette.ShowItems`, queued so two prompts never fight), workspace edits
  go through the document store and the editor's undo, status items and progress fill the
  right of the footer, diagnostics become editor `Mark`s (underline, tinted line number,
  message in the status row). Extension completions merge into the existing popup:
  cached per word start and re-asked only when the start moves, on ctrl+space, after a
  trigger character, or every key when the server said the list is incomplete. Webview
  panels open in the browser from `exthost.WebviewServer` (127.0.0.1, random token,
  Host-header check, `localResourceRoots` enforced with symlinks resolved, CSP widened by
  the bridge script's hash and a connect-src). The host restarts after a crash, stops
  after three in a minute.
- `hittable ext list|search|install|uninstall|enable|disable|trust|node`.
- Tests: `internal/extensions` against a fake Open VSX (signature, tampering, versions,
  platforms, dependencies, refusals, exec bits); `internal/exthost` with a fixture
  extension and real Node; `HITTABLE_EXT_E2E=1` installs Red Hat YAML, Dracula and
  Prettier from Open VSX and drives them; `ui/e2e` runs a `.vsix` through the real
  terminal (status item, diagnostics, palette command, message box, completion, format).

### v3.4 — File uploads
- A `.hit` body can send files, with the web app's format (`docs/file-uploads.md`):
  `@path` alone is a binary body, and a `multipart/form-data` body is a JSON object
  whose `"@path"` values are file parts. `hitfile.ParseFileRefs` passes the shared
  golden table; members come out in `Object.entries` order (first slot, last value,
  array-index keys first) so both apps send the same parts.
- Sending (`request.go`): variables resolve first, so `@<<DIR>>/a.png` works. Every
  file is opened before the request starts — a missing one fails with its path and
  nothing reaches the server. Multipart streams through `io.Pipe`, binary bodies send
  with a `Content-Length`. Uploads drop the 30 s whole-request timeout (a big file
  takes as long as it takes) and keep a 30 s response-header timeout; esc cancels.
  `ExecuteAndCaptureContext` takes the `.hit` folder as `baseDir`.
- Copy as curl emits `-F 'f=@path;type=…'` (`--form-string` for text that curl would
  misread), `--data-binary @path` with the Content-Type the send would use, and
  `--data-raw` for a body starting with `@`.
- Body tab: a `type:` line above the editor (`alt+t` / click) mirrors the web's
  `inferBodyType` / `headersForBodyType`. `alt+a` attaches a file through the find
  palette (a flag on the screen routes its `OnOpen`, reset whenever the palette opens
  normally), or a one-line path prompt with Tab completion
  (`ui/components/pathprompt`). Files under the `.hit` folder or the project are
  stored relative, others absolute. Under the editor each referenced file shows
  `✓ path size` or `✗ path missing`. Not `ctrl+t` / `ctrl+o`: those are Runner/Text
  and fold.
- Import: Postman formdata gets `Content-Type: multipart/form-data` (Postman always
  sends it multipart), keeps field order, maps `contentType` to `;type=` and escapes
  text values starting with `@`; Postman `file` mode and Insomnia binary bodies become
  `@path`; Insomnia multipart params set their mime type. Form bodies are written
  without HTML escaping, so imported `<<KEY>>` values resolve.
- Export: a multipart body becomes Postman `formdata` (text rows, `type: "file"` rows
  with `src` and `contentType`) or Insomnia multipart `params` (`type: "file"`,
  `fileName`), without the multipart header the tool writes itself; a binary body
  becomes Postman `file` mode or an Insomnia `fileName` body (`application/octet-stream`,
  which import reads as the binary marker, not a header). Round-trip tested. Neither
  tool has a filename field, Insomnia has no per-file type, and Postman `file` mode has
  no type, so a binary `;type=` exports as the Content-Type header.

### v3.3 — Parity with the web app's request upgrade
- **Esc cancels a request in flight** (`hitfile.ExecuteAndCaptureContext`); the
  footer says so while sending, and esc closes nothing else while a request runs.
- **Unknown variables are named**: a `<<KEY>>` that env does not define goes out
  as written, and the status line now says `unknown <<KEY>> sent as written`.
- **Copy as curl is shell-safe**: values are single-quoted with `'` escaped as
  `'\''` (a body with `O'Brien` used to produce a command that did not run), and
  headers come out sorted so the same request always copies the same text.
- **`env.local.json`** next to `env.json` is layered on top of it
  (`hitfile.LoadEnv`) for values that must stay out of git; `hittable init` writes
  `hittable/.gitignore` listing it. The web app reads the same layering and adds
  the same line when it opens a folder.
- **Production guard**: an env with `HITTABLE_PRODUCTION=true` (the web app's
  variable) makes ctrl+r arm a state-changing send — "PRODUCTION — press ctrl+r
  again to send POST to host" — and a second ctrl+r within 4 s sends. GET, HEAD and
  OPTIONS go straight out.

### v3.2 — Single-file mode, find & replace
- `hittable <file>` opens one file on its own. `MainScreen.SingleFile` gates the
  chokepoints rather than each caller: `explorerHidden()` is always true,
  `toggleGit` / `openPalette` / `toggleExplorer` / `closeFile` do nothing, git
  is never polled (the tick still reloads external edits), and
  `setExplorerFocused(true)` hands the keyboard back to the file — so `ctrl+b`,
  leaving the terminal and `tab` all land on the file. The top bar shows the
  file name, Terminal and Help only.
- The editor's find bar (`texteditor/find.go`) highlights every match, shows
  `n of m`, moves with `⏎`/`↓`/`↑`, and has a replace field (`⇥`): `⏎` replaces
  the match under the cursor and moves on (first press only moves there),
  `ctrl+a` replaces all. Case-insensitive and literal like the response search;
  matches are non-overlapping and cached on (query, content) since View runs
  every frame. Not `ctrl+h` for replace: the textarea treats it as backspace,
  which some terminals send.

### v3.1 — Resizable panes, Git side-by-side, line-level revert
- Every pane drags. The `▸ TERMINAL` strip resizes the panel (a still click
  still toggles it, as before); the runner's editor / response border and the
  Markdown editor / preview seam drag too. Each remembers its size for the
  session (`TermRows`, `EditorRows`, `MdSplitLeft`; 0 = the old default) and
  `SetSize` keeps clamping, so a drag can never produce a layout the frame
  tests reject. All splitters share one `dragKind` in the screen.
- Any text on screen selects. A drag that starts outside a pane with its own
  selection (editors, terminal panel, git diff, palette) selects a block of the
  rendered frame — `OverlaySelection` highlights it after bubblezone's Scan, so
  the cells are exactly the ones drawn — and keeps it highlighted on release. Block, not
  reading order: the frame is panes side by side, and a linear sweep would drag
  the sidebar into every copy. Any key drops it; `ctrl+c` copies it instead of
  quitting while it shows.
- Terminal copy is explicit. Releasing a drag keeps the selection and the
  footer says `ctrl+c copies the selection`; `ctrl+c` copies it (and only
  interrupts the shell with nothing selected). Copy-on-release overwrote the
  clipboard on every accidental drag.
- The sidebar is left only with `ctrl+b` (or `tab`): `→` in the explorer no
  longer jumps to the main pane.
- Git panel is two columns, like the VS Code SCM view: the section list on
  the left with a commit graph (`git log --graph --oneline`) of the checked-out
  branch under it — the branch under the cursor in the Branches section — and
  the diff on the right at full height. The column divider and the list / graph
  rule drag. `tab` moves the keyboard into the diff, where `jk` move a cursor,
  `shift+↑↓` select rows, and `s` / `u` / `d` stage, unstage-or-revert, or
  revert the selection or the cursor's hunk; every hunk header carries
  `[ ⟲ revert ] [ + stage ]` (or `[ − unstage ]`) buttons. `gitx.SubPatchLines`
  builds the partial patch the way `git add -p` does — unselected lines become
  context or are dropped depending on which side is on disk — and
  `Repo.Apply` runs `git apply --recount [--cached] [--reverse]`. Untracked
  files and `-w` diffs are excluded, since neither patch applies. The `e`
  edit-in-place mode is unchanged and now has the whole right column.

### v1.0 — Initial build (all phases 0–8)
- Built from scratch: CLI, scaffolding, data layer, HTTP engine, document model,
  explorer, request editor, response viewer, text editor.
- `go build`, `go test`, `go vet` all pass.
- Scaffold idempotency verified.
- `.hit` JSON round-trip verified.
- Write-queue race condition tested.

### v1.1 — Maintenance & upgrade pass (11 items)
1. **Enter key fix**: cursor always initialized to valid index; single cursor state for
   both keyboard and mouse.
2. **Mouse click accuracy**: single `y - 1 + scrollStart` mapping for click, hover, and
   renderer. Draggable `│` separator for explorer width.
3. **Hover feedback**: switched to `tea.WithMouseAllMotion()` for true hover tracking.
   `HoverStyle` background on hovered items.
4. **Improved icons**: `📂`/`📁` folders, `⚡` .hit files, `📝` .md, `🔧` env.json,
   `📋` .json, `📄` generic.
5. **Context menu**: `x` key or right-click → New File, New Folder, Rename, Delete.
   Inline confirmations. New .hit files get default scaffold shape.
6. **File path breadcrumb**: `BreadcrumbStyle` shows relative path at top of Runner and
   Text mode.
7. **Runner ↔ Text toggle**: `Ctrl+T` flips `ViewMode`. Content serialized/deserialized
   on mode switch.
8. **Centralized keymap**: all bindings in `ui/keymap/keymap.go`. Send is `Ctrl+Enter`.
   Footer shows `ctrl+` notation. *(Superseded — see v3.0.1. The package was never
   imported and `ctrl+enter` is not deliverable; §9 is the binding reference.)*
9. **Response search**: `Ctrl+F` opens overlay. Live match highlighting. Next/prev
   navigation. Match counter.
10. **Method dropdown**: `Enter` on URL bar opens GET/POST/PUT/PATCH/DELETE/HEAD/OPTIONS.
    Arrow keys navigate, Enter selects, Esc closes.
11. **Mouse support audit**: all clickable elements support mouse. Hover styling via
    shared `HoverStyle`.

### v1.2 — Restructure & feature pass
1. **Module restructure**: all files over 200 lines split by responsibility into
   `<name>_model.go`, `<name>_update.go`, `<name>_view.go`, `<name>_helpers.go`.
   Explorer split into model/update/view/hover/contextmenu. Response viewer split into
   model/search/view.
2. **Text editor**: replaced bubbles/textarea with vimtea (Vim-style modal editor).
   Status bar shows mode (NORMAL/INSERT/VISUAL). App-level shortcuts (ctrl+b, ctrl+t,
   ctrl+s, ctrl+r, ctrl+f) pass through in normal mode but not in insert mode.
3. **Text editor scroll indicator**: "Ln X/Y" position indicator at bottom of editor.
4. **Explorer icons via go-devicons**: Nerd Font glyphs for file types with fallback to
   emoji. Custom icons for `.hit` (⚡) and `env.json` (🔧). Folder open/closed
   chevrons (📂/📁) preserved.
5. **Right-click context menu**: `tea.MouseRight` triggers context menu at click position.
   Same menu as `x` key — New File, New Folder, Rename, Delete.
6. **Send binding**: both `ctrl+enter` and `ctrl+r` trigger send. Footer updated to show
   `ctrl+r send`.

### v1.3 — Mouse control & Esc behavior
1. **Hit region system**: new `ui/hitregion/` package with shared registry for clickable
   UI regions. Components register bounding boxes during View(), main screen dispatches
   mouse clicks during Update().
2. **Clickable tab bar**: Params/Headers/Body tabs now respond to mouse clicks with hover
   highlighting.
3. **Clickable Runner/Text toggle**: click "Runner" or "Text" to switch directly (not just
   toggle). Active mode highlighted, hover feedback on both.
4. **Clickable method badge**: click the method badge (e.g. "GET ▾") to open the method
   dropdown, same as Enter on URL bar.
5. **Hover highlighting**: all clickable elements show HoverStyle on mouse hover.
6. **Esc to close file**: Esc closes the open file and returns focus to Explorer. Respects
   vimtea modal state — Esc in INSERT/VISUAL mode only drops to NORMAL, doesn't close file.
   Esc also closes context menus, dropdowns, search overlays before closing files (innermost
   layer first).
7. **Cmd+Enter note**: Bubbletea v1.3.10 has no Kitty keyboard protocol support, so
   Cmd+Enter is not distinguishable from Enter. Ctrl+R remains the guaranteed send binding.
   Footer and spec doc updated to reflect this.

### v1.4 — Search fix, method dropdown, live edits, search icon
1. **Search highlighting fix**: Rewrote search highlight compositing to find all matches
   in raw text first (line, col, length), then apply highlights at correct visual
   positions in ANSI-escaped output. Prevents offset mismatches between Chroma escape
   codes and raw text coordinates.
2. **Method dropdown clickable**: Each method option (GET/POST/PUT/PATCH/DELETE/HEAD/OPTIONS)
   is now registered as a hitregion. Clicking a method selects it and closes the dropdown.
   Dropdown regions are deregistered when closed.
3. **Live document updates**: Params/Headers/Body tab edits now trigger debounced
   `saveAndEnqueue` on every keystroke, ensuring the DocumentModel stays in sync without
   requiring Ctrl+R. 300ms debounce prevents excessive disk writes.
4. **Response search icon**: 🔍 glyph rendered in the response panel header row, opening
   the same search overlay as Ctrl+F.
5. **Text editor improvements**: Added `GetCursorRow()` helper. vimtea mode tracking
   (InInsert/InVisual) preserved for Esc precedence logic.
6. **Tests added**: methodSelectMsg, searchIconClickMsg, debounceSaveMsg, search highlight
   correctness (verifies "ve" matches "veniam" not "title").

### v1.5 — BubbleZone, JSON params/headers, persistence fix
1. **BubbleZone migration**: Replaced hand-rolled `ui/hitregion/` registry with
   `github.com/lrstanley/bubblezone`. Each component marks its rendered output with
   `z.Mark(id, content)` (instance method, not global). Mouse click/hover detection uses
   `z.Get(id).InBounds(msg)`. Deleted the old hitregion package entirely. Fixed initial
   panic caused by calling global `zone.Mark` instead of the manager instance.
2. **Params/Headers JSON format**: Tabs now edit content as raw JSON (`{"key": "value"}`)
   instead of key=value lines. Added `InvalidJSON` indicator (⚠ invalid JSON) shown when
   the buffer contains invalid JSON. Pretty-printed on load. No validation-blocking on
   keystrokes — invalid JSON is kept in the buffer but not written to DocumentModel.
3. **Persistence fix**: `saveAndEnqueue` now reads directly from textarea components'
   `GetContent()` methods on every debounced save. Params/Headers `GetContent()` returns
   `nil` when JSON is invalid (preventing broken writes). Body tab passes through raw
   content. Integration tests verify disk content matches what was typed.
4. **Tests added**: JSON round-trip, invalid JSON indicator, pretty-print validation,
   live persist for params/headers/body (type → save → read disk → assert).

### v1.6 — Bug-fix pass
1. **Templates preserved**: `<<KEY>>` values are no longer interpolated into the
   editor widgets and written back to disk; resolution happens only at send time.
   `.hit` files are written without HTML escaping (`<<` stays `<<`, not `\u003c`).
2. **No lost edits**: the outgoing file is committed before any file switch, close,
   delete, rename, or quit. Re-opening a path reuses the in-memory document instead
   of re-reading disk. Pending writes are cancelled on delete / flushed before rename.
3. **Explorer**: directories load lazily on expand (startup no longer walks
   `node_modules`/`.git`); folders toggle on single click; rename actually renames
   and "new folder" makes a directory (both used to create an empty file); `x` /
   right-click open a working context menu; rows are width-clamped.
4. **Mouse**: separator drag works; clicking the URL bar / editor / response focuses
   it and drops explorer focus; wheel scrolls the response and text editor.
5. **Layout**: frame is exactly terminal height at any size; footer truncates.
6. **Status bar**: send errors, "Saved", copy-as-curl, and file-op failures are now
   shown in the footer. `ctrl+y` copies the curl command to the clipboard.
7. **env.json** is edited as raw JSON (no lossy `KEY=value` transform); `EnvData`
   refreshes on save.
8. Query params are URL-encoded; response for a file that was switched away from is
   dropped instead of written into the wrong file.

### v1.7 — Production polish
1. **Performance**: response highlighting is computed once per response (was on
   every frame, including every mouse move); bodies over 256KB render plain so a
   1MB response lands in ~30ms. Frame render is ~1ms.
2. **Navigation**: `ctrl+r/s/t/y` and `F1` work from any focus. `alt+1/2/3` jump to
   Params/Headers/Body; `ctrl+←/→` cycle the method; `g/G`, `pgup/pgdown` in the
   explorer and response; `h` toggles response headers; `r` refreshes the tree;
   `?`/`F1` open a keyboard reference overlay. Footer hints are per-focus.
3. **Visuals**: method badge coloured per verb; status coloured 2xx/3xx/4xx+;
   response shows size, scroll percentage and body/headers mode; the method picker
   renders inline (no layout shift); the tab bar shows a focus marker and a ⚠ on
   tabs with invalid JSON; explorer cursor is bright when focused and dim otherwise;
   folders/.hit files are tinted; text editor has line numbers, cursor-line
   highlight and a Ln/Col indicator; a spinner shows while sending.
4. **Editing**: Params/Headers keep a fixed status row (invalid JSON never changes
   the layout, and the last valid value is kept); `ctrl+l` formats the body; the
   text editor scrolls with the mouse wheel; the URL bar accepts long URLs.
5. **Sending**: env.json is re-read before each send if not open in-app; URLs
   without a scheme get `http://`; double-send is guarded; duration includes the
   body read; non-JSON responses (HTML, text) display verbatim; the search overlay
   scrolls to the current match.

### v1.8 — VS Code-style editor, Dracula theme, floating menu
1. **Context menu** is a floating box anchored under the cursor row (above it near
   the bottom), composited over the tree instead of pushing rows down. Mouse hover
   moves the highlight; click selects; click elsewhere closes.
2. **Code editor** (`ui/components/texteditor`): bubbles/textarea remains the editing
   buffer, but the view is rendered by the package: Chroma syntax highlighting by
   file extension (`.hit` as JSON) with the Dracula style, line-number gutter with
   active-line emphasis, horizontal scroll instead of soft wrap, block cursor,
   click-to-position, wheel scroll, undo/redo (`ctrl+z`/`ctrl+y`, 200 steps), find
   (`ctrl+f`, `⏎` next, `F3`), go-to-line (`ctrl+g`), `tab` inserts two spaces,
   `ctrl+←/→` word jumps, status row `Ln, Col · language`. Per-line highlight cache
   keeps rendering O(visible lines).
3. **Dracula palette** across the app (`ui/theme`), response highlighting uses
   Chroma's `dracula` style.
4. Explorer hides `.git`, `.svn`, `.hg`, `.DS_Store` like VS Code's `files.exclude`.
5. Fira Code is a terminal font setting, not something the app can pick; set it in
   the terminal profile (see README note in v1.8 delivery).

### v1.9 — Mouse everywhere
1. **Runner tabs** (Params / Headers / Body) are now instances of the code editor:
   click-to-position, drag selection, wheel scroll, JSON highlighting, undo/redo,
   find, go-to-line. Validity hint lives in the editor's status row.
2. **Selection**: drag, shift+arrows, double-click word, `ctrl+a`; typing replaces
   the selection (one undo step); `ctrl+c` copies when a selection exists (otherwise
   quits, as before), `ctrl+x` cuts, `ctrl+v` pastes.
3. **URL bar**: clicking places the input cursor; a `▶ Send` button sends.
4. **Response**: the `body` / `headers` label is clickable.
5. Drag detection: bubbletea reports a drag as a left-button event with a motion
   action; the screen now distinguishes press vs. drag, which also makes the
   explorer separator drag work in real terminals.

### v2.0 — Integrated terminal + zone fix
1. **Root-cause fix for main-pane mouse**: `ui.App.Update` returned the inner
   `MainScreen` as the model, so bubbletea bypassed `App.View` (and its bubblezone
   `Scan`) after the first message — no main-pane zone ever registered in the real
   program. The App now returns itself. The explorer's hand-rolled hit-testing was a
   workaround for this same bug.
2. **End-to-end harness** (`ui/e2e`): runs the real program with piped input and a
   vt10x emulator on its output, injecting SGR mouse sequences and asserting on the
   rendered screen. Covers explorer clicks, editor click-to-position, tab clicks,
   and the terminal panel.
3. **Integrated terminal** (`ui/components/terminal`): `$SHELL -l` on a PTY
   (`creack/pty`), parsed by `hinshun/vt10x`, rendered with 16/256/true-colour and
   bold/italic/underline/reverse. A one-row `▸ TERMINAL` strip sits under the main
   pane; click it (or press ctrl+`) to open + focus, click again while focused to
   hide, click the panel to focus it. While focused every key goes to the shell
   (`ctrl+c` included); `ctrl+b` returns to the explorer; clicking the editor leaves.
   The panel takes a third of the height; the main pane shrinks accordingly. The
   shell is killed on quit; if it exits, any key restarts it. `ctrl+v` pastes.

### v2.1 — Icon pack
1. Explorer icons come from `go-devicons` (nvim-web-devicons port): Nerd Font glyph
   + colour per file name/extension, folder glyphs closed/open, `.hit` = bolt (cyan),
   `env.json` = cog (orange). Highlighted rows render as one styled run so the row
   background stays unbroken; plain rows colour the icon per type.
2. `--icons emoji` restores the emoji set for terminals without a Nerd Font.
   README documents installing FiraCode Nerd Font.

### v2.2 — Brand mark
1. `ui/theme/brand.go`: the web app's logo (rounded dark tile, bold italic "H") as a
   block-art tile, the `H I T T A B L E` wordmark in brand cyan `#00e5cc`, and the
   tagline. Shown centred on the welcome screen (wordmark-only on tiny terminals)
   and as the help overlay title.
2. `.hit` files use a one-cell "H" chip (white on the tile colour) as their icon in
   nerd mode, matching the web app's file identity.

### v2.2.1
- `ctrl+j` toggles the terminal (VS Code panel binding) — ctrl+` is not delivered
  by every macOS terminal. `HITTABLE_KEYLOG=<path>` logs delivered key names.

### v2.3 — Git (GitLens-style)
1. **Top navbar** (row 0): brand, root name, `⎇ Git`, `▤ Terminal`, `? Help` buttons
   and a branch badge (`⎇ main ●3 ↑1 ↓0`). Explorer and main column shift down one row.
2. **`internal/gitx`**: git CLI wrapper (status v2 with branch/ahead/behind, stage,
   unstage, discard, commit, push/pull/fetch, diff, show, log, blame porcelain,
   branches, checkout/create/delete, stashes push/pop/drop/show). Handles roots that
   are sub-directories and macOS symlinked paths via `--show-prefix`.
3. **`ui/components/gitpanel`**: main-pane panel with Status / Commits (repo or
   file history, search) / Branches / Stashes / Blame lists plus a detail pane
   (coloured unified diff, stash, or a commit as a VS Code-style accordion:
   `commitview.go` splits `git show -p` into per-file sections with `+n −m`
   headers that fold on click / ⏎; folds persist per path). The commit graph
   under the list is clickable (selects that commit into the detail pane,
   `graphSel`) and doubles its history when scrolled to the end. Wheel
   scrolling everywhere in the app moves one row per event.
   Prompts for commit message, branch name, stash message, filter; y/n confirms for
   discard, delete, drop, pop. Network ops run async with a busy indicator. Mouse:
   tabs, rows (click selects, click again acts), wheel on list or detail.
4. **Explorer decorations**: VS Code-style status colours and M/A/D/U/! badges on
   files, `●` on folders containing changes. Refreshed on open, save (rate-limited),
   explorer `r`, and after every git action.
5. **Blame**: the left column lists the commits that wrote the file (grouped from
   `git blame`, newest first, with line counts); the right column is the annotated
   source — hash, author, age and line number in front of every line, the selected
   commit's lines marked. The sidebar stays beside the panel, and clicking a file
   there re-blames it without leaving the tab. `⏎` opens the editor at the commit's
   first line (or the cursor line after `tab`). `b` toggles a GitLens-style gutter
   annotation per line and a current-line blame note in the status row.
6. Not included (GitLens features without a terminal equivalent here): commit graph,
   worktrees, GitHub/GitLab integrations, interactive rebase editor, line history,
   compare refs, launchpad.

### v2.4 — Navbar, status groups, split diff, edit-in-preview, find/grep
1. **Navbar** restyled: brand block `H HITTABLE › project`, pill buttons (Git · Find ·
   Terminal · Help) with hover and active states, branch pill on the right with
   changed-file count and ahead/behind. Nerd Font icons in nerd mode, text fallback.
2. **Status section**: two collapsible groups — `▾ Staged Changes` and `▾ Changes`
   (untracked included). Each header has a right-hand `[ + stage all ]` /
   `[ − unstage all ]` button; every file row has `[ + ]` / `[ − ]`. One click (or
   `+`/`−`/`s`/`u`) moves the file; `⏎` on a header collapses it.
3. **Inline ⇄ side-by-side diff**: `v` or the `[inline split]` toggle in the panel
   header. Split view pairs removed/added runs with old/new line numbers.
4. **Edit in preview**: `e` on an unstaged, non-conflicting file replaces the diff
   pane with the code editor on the working copy; edits autosave through the
   document store (so an open editor tab stays in sync); `esc` returns to the diff.
   Staged or conflicted files refuse, matching the request.
5. **Find palette** (`ui/components/palette`): `ctrl+p` / `/` fuzzy file finder over
   the tree (skips node_modules, .git, .next, dist, build, vendor, target); `alt+f`
   live grep (ripgrep, then git grep, then a Go walk) with `path:line` results;
   `⏎` opens the file at the line; `tab` flips modes; results are async and stale
   queries are dropped.
6. Undo: verified through the real-terminal harness that `ctrl+z` (0x1a) undoes.
   `cmd+z` never reaches a terminal program on macOS unless the terminal maps it
   (iTerm2: Keys → Key Bindings → map ⌘Z to "Send Hex Codes: 0x1a").

### v2.5 — Terminal scrollback & paste, realtime git
1. **Scrollback**: the emulator only holds the visible screen, so rows are now
   captured as they scroll off (output is fed line by line; a screen shift is
   detected by comparing the new grid with the previous one, excluding the cursor
   row; alternate-screen apps are never captured). Wheel over the panel or
   `shift+↑/↓` / `shift+pgup/pgdown` scroll back (5000 lines); any key returns.
   The strip shows `↑ scrollback n/m` while scrolled.
2. **Paste**: writes to the PTY go through a dedicated writer goroutine (a large
   paste used to block the UI on the tty input buffer). Pasted text (terminal
   bracketed paste or `ctrl+v`) is sent as one bracketed block when the shell has
   enabled mode 2004 (zsh/bash do), so multi-line pastes are inserted, not executed
   line by line; newlines are normalised to CR.
3. **Realtime git**: a 2s tick runs `git status` off the UI goroutine; when the
   fingerprint changes the explorer badges, tree, top-bar badge, blame overlay and
   the open Git panel refresh. Covers changes made in the integrated terminal or
   outside the app.

### v2.7 — Markdown preview
1. **`ui/components/mdpreview`**: glamour (Dracula style, word-wrapped to the pane)
   renders headings, emphasis, lists, task lists, tables, block quotes, links and
   fenced code with syntax highlighting. ```mermaid fences are converted to
   box-drawing diagrams with `mermaid-ascii` (flowchart/graph TD·LR, sequence and
   ER diagrams); unsupported or broken diagrams fall back to the source block and a
   renderer panic is recovered. Output is cached per (content, width).
2. **Modes** for `.md` files: Text (editor), Preview (rendered, scrollable), Split
   (editor left, live preview right that follows the cursor while typing). `ctrl+t`
   cycles; the header toggle is clickable; the choice is remembered across files.
3. Dependencies added: `charmbracelet/glamour`, `AlexanderGrooff/mermaid-ascii`
   (only its `pkg/render` + `pkg/diagram` packages are compiled in).

### v2.8 — CLI helpers: init / import / export / uninstall
1. Scaffolding is opt-in via `hittable init`; opening a directory no longer creates
   `hittable/`. The welcome screen lists the shell commands and notes when no
   `hittable/` folder exists.
2. `internal/collection`: Postman v2.1 and Insomnia v4 importers/exporters mirroring
   the web app's mapping (`{{var}}` / `{{ _.var }}` ⇄ `<<var>>`, url.query ⇄ params,
   raw/urlencoded/formdata bodies, bearer/basic/apikey auth with inheritance and
   `noauth` opt-out, collection/folder/environment variables → env.json without
   overwriting, dropped features reported). Export walks `hittable/` recursively.
   Round-trip tested.
3. `hittable -i <file>` prints the report, sets it as the initial status and opens
   the TUI; `hittable -e` writes `<folder>.postman_collection.json` (or
   `.insomnia.json`) and exits.
4. `hittable uninstall` checks `pgrep -x hittable` for other instances (refuses with
   their pids), else deletes this executable and every `hittable` on PATH,
   `~/.local/bin`, `~/go/bin`. Project files are untouched.

### v2.8.1
- git: all invocations serialised behind a mutex, status polled with
  `--no-optional-locks`, transient `index.lock` collisions retried — fixes
  "Unable to create .git/index.lock" on discard/stage while the poll ran.
- diff: tabs expanded to spaces, trailing spaces as `·` (a tab→space reindent is no
  longer an invisible all-red/all-green diff); `w` toggles `-w` (ignore whitespace).
- git pane: drag selects detail lines, `ctrl+c` copies them (quits only with no
  selection). Help/README export wording made consistent (`-e postman`, `-e insomnia`).

### v3.0 — Commit messages, and the seam for a local model
- `c` in the Git panel no longer opens an empty one-line prompt. It reads the
  staged changes, offers a conventional-commit type with the likely one already
  selected, and opens a full editor over the detail pane pre-filled with a
  drafted message — subject, and a body listing what moved and by how much. The
  editor is a `texteditor`, so it arrives with undo/redo, selection, mouse,
  folding and autocompletion; `ctrl+s` commits, `esc` keeps the draft for the
  next `c`. `Repo.Commit` already passes one `-m`, which git splits into
  subject and body, so nothing in `gitx` had to change for a multi-line message.
- A repo whose history is not conventional does not get one imposed on it: the
  picker is skipped and the type requirement is dropped from the rules, so
  neither the draft nor the commit-time repair invents a `chore:` prefix.
- `internal/commitmsg` is one body of code doing three jobs rather than a
  heuristic that gets abandoned once a model exists. A `Digest` of the staged
  changes is (a) the draft when nothing is installed, (b) the packed prompt for
  a model, and (c) the validator that repairs a model's output against
  `commitlint.config.js`. Sensitive-looking files (`.env*`, `*.pem`, `*.key`,
  `id_rsa*`, `*credential*`) are listed by name and their contents are never
  packed — a canary test drives a real repo end to end to prove it.
- `hittable model enable` downloads a pinned llama-server and a 3B model after
  showing what it costs in disk and memory; `model disable` stops the server and
  gives the memory back while keeping the files, so re-enabling is free;
  `model delete` reclaims the disk. Stopping and deleting are deliberately
  separate verbs: conflating them charges a two-gigabyte download to anyone who
  only wanted their RAM back.
- `internal/llm` is the reusable client for a local OpenAI-compatible server,
  speaking chat and raw completion through one request type, with streaming, cancellation that preserves partial text, and a
  cached health probe that is never called at startup. `internal/appconfig` and
  `internal/hithome` define the app's first user-level config and state
  directory. Nothing is wired into the UI yet and no model ships: `Drafter` is
  nil, every path falls back to the draft, and the test suite passes with no
  network and nothing downloaded. Still stdlib-only — no new dependency, no
  cgo, no build tags, and the binary is the same size.

### v3.0.2 — Keyboard-protocol probes no longer teleport the cursor
- Typing into a full-screen TUI in the integrated terminal put the characters
  in the middle of the program's own output instead of its input box. vt10x
  dispatches a CSI sequence on its final byte without understanding the
  private-parameter prefix — it recognises only `?`, and checks for it in just
  one place (DECSTBM). So the keyboard-protocol sequences a modern TUI probes
  with are executed as unrelated cursor commands: `\x1b[?u`, `\x1b[<u` and
  `\x1b[>5u` (kitty keyboard query, pop, push) all run as DECRC, `\x1b[?1049s`
  (XTSAVE) as DECSC, and `\x1b[>4;2m` (XTMODKEYS) as an argument-less SGR, which
  resets every attribute mid-frame. Claude Code saves the cursor at startup and
  sends `\x1b[?u` on every keystroke, so each character was drawn back at the
  startup position — right under the shell command that launched it.
- `stripUnsupportedCSI` drops those sequences before the emulator parses them.
  `<` and `>` go wholesale, since vt10x implements none of them; `?` goes only
  for `u` and `s`, because `?…h` / `?…l` are genuine DECSET/DECRST it handles.
  The filter lives in `modeSniffer`, which already wrapped the PTY reader, and
  holds back a trailing partial sequence (up to `maxCarry`) so a probe split
  across two reads is not mistaken for literal text — the same hazard v2.8.3
  fixed on the input side. `Read` takes its headroom out of the read length, so
  a held-back fragment always fits back into the caller's buffer.
- `HITTABLE_PTYLOG=<path>` records the raw byte stream the child writes, before
  the emulator sees it — the counterpart to `HITTABLE_KEYLOG`, and how this was
  found. Both are the first thing to reach for when a program misrenders here.
- Verified by driving the real panel: Claude Code's banner, input box and status
  rows all render, and typed text lands in the box.

### v3.0.1 — Terminal answers device queries; dead keymap removed
- A full-screen TUI in the integrated terminal drew over its own output: the
  input line landed in the middle of text the program had already printed.
  `vt10x.New` defaults its reply writer to `io.Discard`, and the panel never
  passed `WithWriter`, so every device query the child sent was answered into
  nothing. A program that asks where the cursor is before its first inline
  redraw (Ink, and so Claude Code) got no cursor position report back, assumed
  a stale row, and composed its frame against it. `replyWriter` now carries
  vt10x's answers — cursor position from `\x1b[6n`, device status, and the OSC
  10/11 colour reports terminal themes are detected with — back through the
  existing serialised PTY writer, which is already non-blocking, so no new
  deadlock path between the reader and writer goroutines.
  `TestCursorPositionReport` runs `printf '\033[6n'` in a real shell on the
  panel and asserts the coordinates come back; it fails when the writer is
  unwired.
- `ui/keymap` is deleted. Nothing ever imported it, and the bindings it
  advertised were not the ones that run: `ctrl+shift+c`, `ctrl+shift+n` and
  `ctrl+enter` are not deliverable to a terminal program at all — a terminal
  sends `0x03` for `ctrl+c` and `ctrl+shift+c` alike, and plain CR for
  `ctrl+enter`, so shift is unencodable and the chords never arrive. The real
  bindings are `ctrl+y` (copy as curl), `ctrl+f` (new folder) and `ctrl+r`
  (send), aliased at each call site in `ui/screens/update_key.go`. §9 is the
  one binding reference; there is no second source of truth to drift from it.
- On `cmd` vs `ctrl` across macOS and Linux: there is nothing to add. macOS
  terminals bind `Cmd` at the emulator level and never forward it, and the
  legacy key encoding has no bits for it, so `msg.String()` cannot return
  `cmd+c`. `ctrl+c` is already the convention on both platforms. The mac
  difference that *is* real is Option sending a composed rune, handled by the
  `"alt+z", "Ω"` and `"alt+o", "ø"` aliases in `texteditor.go`.

### v2.9.1 — Collapse / expand all
- The text view header gained a `[ ▾ Collapse ]` / `[ ▸ Expand ]` toggle on the
  right, matching the web editor's button beside Wrap. It collapses every block,
  or expands them all when any is already collapsed, and relabels itself from the
  live fold state rather than a remembered flag. `alt+o` / `⌥o` (`ø`) does the
  same from the keyboard. Files with no collapsible block don't show it.
- `renderTextView` now shares one `renderEditorHeader` with the Markdown path, so
  a `.md` file shows both toggles. The header shrinks then drops them as the pane
  narrows — full → `[ T | P | S ]` → `[ ▾ ]` → fold dropped — keeping the
  Markdown switch longest, since it is the only mouse route out of Preview. A
  header wider than the pane would wrap and scroll the frame, so a test asserts
  the width at six terminal sizes for both file kinds.
- `FoldAll` collapses nested regions too and pulls the cursor to the outermost
  header when it would otherwise be left on a hidden row.

### v2.9 — Autocompletion in the editor
- Suggestions in every editor instance (file, body tab, params/headers, git
  edit-in-preview). They appear after two word characters, or on `ctrl+space`
  regardless of prefix; `↑↓` / `ctrl+p`/`ctrl+n` select, `⇥` or `⏎` accept as a
  single undo step, `esc` dismisses. Candidates are ranked in three tiers —
  request schema, language keywords, then identifiers already in the buffer —
  alphabetical within each, so the most specific help is always on top.
- `.hit` files complete their own schema, mirroring the web editor: the six
  top-level keys, the seven HTTP verbs on the `"method"` line, common header
  names inside the `"headers"` block, and content types after `Content-Type`.
  The enclosing object is found by walking brace depth upwards from the cursor.
- The popup is composited over the rendered rows like the explorer's context
  menu, anchored at the start of the word (not the cursor) and flipped above
  when there is no room below. Rows past the end of the file are empty strings
  in the frame, so the base row is padded before the cut — otherwise the box
  slid to column 0.
- `PromptOpen()` now also reports the popup, or the screen would treat `esc` as
  "close file" while suggestions were up. Any key the popup does not claim
  dismisses it, so `tab` still indents and `ctrl+z` still undoes.
- Identifiers are cached per buffer and rebuilt on edit; files over 512KB skip
  the word scan and fall back to keywords and schema only.
- The help overlay (`?`/`F1`) gained the suggestion keys, and the fold keys that
  v2.8.10 added but never documented there.

### v2.8.10
- Code folding in the editor: blocks come from indentation, the way VS Code
  folds a file with no folding provider — a line is a header when the next
  non-blank line is indented further, and the block runs to the last line still
  indented past it, so a blank line inside does not end it. ctrl+o folds the
  innermost block containing the cursor; the gutter gained a clickable
  arrow column and a collapsed header says what it hid. Clicks now map through
  the visual rows in every case, not only when wrapping is on: a collapsed
  block shifts the rows beneath it exactly as a wrapped line does. Two existing
  click tests hardcoded the old gutter width and now ask the editor for it.
- Push and pull show a live spinner. The tick loop ran only for request sends,
  so a git network operation sat on a frozen label; it now runs while anything
  is in flight, with the frame shown in the top-bar sync pill and the panel
  footer.

### v2.8.9
- Diff rows are tinted whole-width: theme.DiffAddLineStyle / DiffDelLineStyle
  add a background to added / removed lines in both inline and split view. The
  inline path pads each wrapped row with the row style so the tint reaches the
  right edge; the split path already padded inside the style. Kept separate
  from DiffAddStyle / DiffDelStyle, which also colour the stage / unstage
  buttons in the file list. Tune the two colours in ui/theme/theme.go.
- The detail pane now always reserves the scrollbar column in its text width,
  matching what detailWidth() already assumed, so a tinted row is exactly as
  wide as the content area whether or not a scrollbar is showing.

### v2.8.8
- Terminal selection never worked from the UI. Two causes, both outside the
  terminal package: focusedEditor() did not rule out the terminal, and
  focusTerminal leaves m.Focus on whatever was focused before — so with a file
  open a drag over the panel was handed to the editor. And Terminal.View()
  padded with empty lines, which put the panel's closing zone marker at column
  0 and left the registered zone with EndX < StartX; bubblezone rejects that,
  so no click or drag in the panel registered at all. Rows are now padded to
  the full width.

### v2.8.7
- Zoomed-in (small) terminals no longer scroll the frame. Three panes rendered
  taller or wider than the space they were given: the welcome screen's height
  fallbacks did not actually guarantee a fit, the markdown header put a
  fixed-width [ Text | Preview | Split ] toggle next to the breadcrumb, and the
  runner's `avail` floors broke its own 5+avail height identity. A wrapped or
  over-tall frame makes the terminal scroll, which pushes the navbar off screen
  and leaves every mouse coordinate out of step with the layout by the number
  of scrolled rows — that is why hover landed a row above the cursor.
- ui.App.View now clips the scanned frame to Width x Height as a backstop, so a
  future overflow is confined to the pane that caused it. Clipping runs after
  Zones.Scan so zone coordinates match what is drawn.
- Regression test renders every view (welcome, text, markdown preview/split,
  runner, git, palette, help, terminal, hidden sidebar) at seven sizes down to
  50x16 and asserts the frame is exactly the terminal's rows and columns.

### v2.8.6
- The document store no longer goes stale against disk. Discarding a file in
  the Git panel rewrote it on disk while the editor kept the old buffer — and
  the next autosave wrote that buffer back, silently undoing the discard.
  Open documents are now re-read when their mtime/size stops matching what the
  model last saw: immediately after any Git mutation (OnChanged), and on the
  existing 2s poll for changes made outside the app. Unflushed local edits are
  never overwritten, and a pending write is cancelled before adopting disk
  content. LastFlushed (previously dead) tracks the generation handed to the
  write queue.

### v2.8.5
- The find palette takes the full window width; the sidebar hides while it is
  open and returns when it closes. (The Git panel used to as well; since the
  Blame tab is fed from the explorer, it now keeps the sidebar.) Visibility is derived
  (explorerHidden() = user preference OR a panel is up) rather than saved and
  restored, so every close path restores it, and a sidebar the user hid stays
  hidden. The layout is recomputed once at the end of Update when that value
  changes instead of at each of the many places that flip the flags.

### v2.8.4
- macOS terminals send the composed rune `Ω` for ⌥z rather than a meta-modified
  key, so the wrap toggle accepts `alt+z`, `Ω` (and `z` in the Git panel).
- Help overlay (`?`/`F1`) now lists every shortcut — Editor and Terminal
  sections were missing entirely. It balances into as many columns as the pane
  fits and scrolls (`↑↓`, `pgup/pgdn`, `g/G`, wheel) when the reference
  outgrows the screen, instead of being silently clipped by MaxHeight. Help
  rows are built as single lines; the old fixed-width key style wrapped the
  longer chords and slid the columns out of step.

### v2.8.3
- input: mouse reports are no longer split across reads (`ui/input.go`).
  Bubble Tea carries a partial *key* sequence over to the next read but not a
  partial mouse one — its mouse branch falls through to key parsing, so a
  scroll burst that filled the 256-byte read buffer mid-report had the tail
  typed in as literal `[<66;51;23M` text (and flooded the 200-entry undo
  history, which is why ctrl+z stopped reaching real edits). The program's
  input is wrapped so a partial report is held back until the rest arrives.
  Covered by a unit test on the reader and an e2e scroll burst.

### v2.8.2
- Vertical scrollbars (`theme.VScrollbar`) on the editor, markdown preview, git
  detail pane and response viewer. Editor: `shift+wheel` / horizontal wheel scroll
  sideways, `alt+z` toggles word wrap, status row shows `⟷ col n` when lines are
  cut off. README explains cmd+c / cmd+z terminal remapping (ctrl+c copy verified
  end-to-end through a real terminal).
