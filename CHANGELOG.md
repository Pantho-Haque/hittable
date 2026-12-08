# Changelog

All notable changes to Hittable will be documented in this file.

## [Unreleased]

### v3.7 — Capture, in the terminal app, the web app and `hittable run` (see content/docs/project-format.md)
- **Log in once:** a new **Capture** tab (next to Params, Headers, Body) saves values from a 2xx response — `$.data.token`, `header:Name` or `cookie:name` — into `hittable/env.local.json`, so every request can use `<<TOKEN>>`. A failed response never replaces a working token.
- **Same result everywhere:** the terminal app, the web app (local folder and GitHub repository) and `hittable run` apply the same rules, checked by one shared set of test cases. `hittable run hittable/auth/login.hit hittable/users/` logs in, then runs the rest.
- **Secrets stay private:** captured values live only in `env.local.json` (never committed); notices and `hittable run` output name what was captured, never the value.
- **Future-proof files:** both apps now keep `.hit` keys they do not know instead of dropping them on save.

### v3.6 — `hittable run` (see content/docs/shellapp-cli.md)
- **Send requests from the command line:** `hittable run <file | folder | pattern>...` runs one `.hit`, every `.hit` in a folder (path order), or a pattern, one at a time, and prints each response and a summary.
- **For scripts, CI and AI agents:** `--json` prints one JSON object per request plus a summary; exit status 0 when every request returns 2xx, 1 when any fails, 2 when nothing matched.
- **Safe to share output:** values from `env.local.json` print as `«KEY»`; production environments refuse state-changing requests without `--yes`; `.hit` files are only updated with `--save`.
- `--var KEY=VALUE`, `--headers`, `--max-body`, `--bail`.

### v3.5 — VS Code extensions in the terminal app (see content/docs/shellapp-extensions.md)
- **Extensions panel** (`alt+x`): search Open VSX, install with dependencies (SHA-256 and Ed25519 signature checked, the newest stable build that fits this platform and API), update, enable/disable, uninstall. Each extension's page has its icon (a real image in kitty and Ghostty), installs, rating, licence, a live setup checklist, and Details (README) / Features / Changelog tabs. Sections fold; the pane under the pointer takes the keys.
- **Extensions run in the editor:** diagnostics, completions, hover, go to definition and references, rename, quick fixes, formatting, signature help, symbols, commands (`alt+p`), status bar items, progress, tree views, and HTML panels in the browser. Themes and snippets apply without Node.
- **Node.js:** the one on the machine is used (`PATH`, Homebrew, nvm, fnm, Volta, …, or `HITTABLE_NODE`); when there is none, one click installs it for the account (Homebrew, winget, or the official build in `~/.local`, never sudo). Extension code runs only in trusted folders.
- **`hittable ext list|search|install|uninstall|enable|disable|trust|node`.**
- **Git panel:** a failed command shows its full output (hooks, rejected pushes) with errors in red, `!` reopens it, and a refused commit keeps its message.
- **Fix:** the web app's ESLint no longer lints `shellapp/`, so lint-staged stops refusing commits that touch the terminal app's JavaScript.

### v3.3 — File uploads, web and terminal (see docs/file-uploads.md)
- **`.hit` files can send files** with curl's `@` convention, no new keys: a `multipart/form-data` body is a JSON object whose `@path` values are files; a body that is exactly `@path` sends that file as the whole body. Paths are relative to the `.hit` file; `<<KEY>>`, `;type=` and `;filename=` work; `@@` escapes. Both apps test the parser against one shared table of cases.
- **Web:** Body types **Multipart** (Text/File rows) and **File**. Choose a file from the computer (or drop it) and it is copied into `hittable/files/`; or pick any workspace file. Missing files are marked and block the send with their path.
- **Web proxy:** uploads go to `/api/proxy` as a multipart envelope (no base64), guarded by `X-Hittable`; 4 MB limit (`PROXY_MAX_REQUEST_BYTES`), with a clear message over it.
- **GitHub repositories:** binary files in the working copy (IndexedDB), shown as **binary** in Source Control with a size-only diff, sent before committing, kept on reload, committed as base64 on both the branch and pull-request paths, compared by SHA for remote changes, movable. Files up to 3 MB so they fit in one commit; oversized commits are refused before sending.
- **Extension 1.1.0:** carries upload bodies to localhost (base64 over the JSON message channel) and announces `capabilities: ["binary"]`; older extensions get an update message.
- **Copy as / curl import:** `curl -F` / `--form-string` / `--data-binary @file`, fetch `FormData` + `openAsBlob`, Python `files=`, HTTPie `--form`; pasting `-F`, `--form-string`, `--data-binary @file` or `-T file` imports the upload. Share links keep paths, never bytes, and say so.
- **Terminal:** the Body tab has a type line (`alt+t` cycles json · text · form · multipart · file), `alt+a` attaches a file from the find palette or a path prompt with Tab completion, and referenced files are listed with ✓ or missing. Uploads stream from disk (no size limit, no overall timeout). The Postman/Insomnia importer and exporter carry form-data and file bodies both ways (paths, never bytes).

### v3.2 — Request form
- **One-row URL bar**: method and URL are a single field with one focus ring; Send, Save and Copy as sit on the same row (they wrapped to a second line). No corner brackets or glow. <kbd>Enter</kbd> in the URL sends; the URL no longer takes line breaks. Save shows a dot when there are unsaved changes.
- **Params / Body / Headers**: tabs show counts (and a dot for a body); JSON / Table is a labelled toggle and Beautify is a **Format** button; key/value rows are a table with column headings; the body type is a segmented control.
- **Open folder**: a second click while the folder picker is open is ignored (it raised "File picker already active"), and a refused or failed pick shows a message on the page instead of a console error.

### v3.1 — Adjustable layout, a working HTML preview, a readable source (see docs/web-ux-requirements.md, "v3.1")
- **Every divider moves**: explorer, source control, request/response, preview/source. Drag to resize (mouse, pen or touch). Drag past the minimum to collapse; a **Show …** bar restores. Double-click resets. Keyboard: arrows, Shift, Home/End, Enter. All remembered per browser.
- **Response beside or below the request**, and **source beside or below the preview**: toggles in the toolbar and the preview header. Phones always stack.
- **The HTML preview renders real pages.**
  - Relative CSS, images and scripts resolve against the final URL after redirects; the proxy now returns `url`.
  - Page scripts run in an opaque-origin sandbox that can never reach the app.
  - **Scripts off** blocks them with a CSP.
  - Links open in a new tab, with **Open in browser** for pages that refuse frames.
  - Unstyled pages render light.
  - `<header>` is no longer mistaken for `<head>`.
- **Inspect** works with scrolling and with scripts on or off, and marks the right line (it was looked up in the raw HTML but shown in the formatted).
- **The source view** is a read-only CodeMirror editor:
  - One scroll area, no scrollbar per line, and only the visible lines drawn.
  - Tag folding and collapse/expand all.
  - Wrap and pretty/as-received toggles, both remembered.
  - Search, and go-to-line (<kbd>Ctrl/Cmd+Alt+G</kbd>).
- The request editor fills its pane (it was capped at 60% of the screen).
- Tests: `E2E_PORT` overrides the e2e server port.

### v3 — GitHub workspaces (see docs/github-workspace-requirements.md)
- **Removed: Local mode.** The browser-storage collections (sidebar, history, notes modal, web import/export, auth presets, Info and Environment dialogs) are gone, with their code, tests and docs. A one-time banner on `/hittable` offers to download old collections as Postman v2.1 files (secrets never included).
- **Sign in with GitHub** (OAuth App, `repo read:user`): hand-rolled OAuth with `state` + PKCE S256; the token lives only in an AES-256-GCM encrypted httpOnly cookie and every GitHub call goes through allow-listed `/api/github/*` routes (CSRF: Origin check + `X-Hittable` header). Sign-out revokes the grant.
- **`/hittable` launcher**: open a local folder (Chrome/Edge) or pick a GitHub repository; folder workspace at `/hittable/folder`.
- **GitHub repository workspace** (`/hittable/gh/{owner}/{repo}`): repo picker (search, owner filter, recent, Private/Fork/Archived/Read-only badges, org-access hint); branch switcher with "create branch from current"; every edit autosaves to a working copy in IndexedDB that survives reloads; M/A/D/C decorations; a Source Control panel with diffs (`@codemirror/merge`, inline or side by side), per-file and all discard, prefilled commit messages, **Commit to branch** via `createCommitOnBranch` (optimistic locking) or **new branch + pull request**; protected branches fall back to the PR path. Remote changes are polled with ETags: non-overlapping ones advance quietly, overlapping files are marked conflict with Keep mine / Take theirs / Compare. "Initialize Hittable here" for repos without `hittable/`. `hittable/env.local.json` stays local and is never committed; `.github/workflows/*`, binaries, LFS pointers and files over 4 MB are read-only. A send does not write its response into a repository file (no accidental commits of response data); local folders keep saving the last response. Signing out with uncommitted changes asks whether to keep or discard them.
- **Share links** opened with nothing open are remembered for the tab and come back once a folder or repository opens; the preview can open a local folder directly.
- Fixed: Ctrl/Cmd+Enter with focus in the file tree reopened the file and aborted the request instead of sending.
- **Workspace layer** is storage-agnostic (`services/workspace/backend.ts`), shared by folders and repositories; the Runner takes a lean `DataSource` (no global data context). Folder mode now blocks Send on JSON errors and no longer always reports headers as unsaved.
- **New theme and landing page**: near-black base, one signal-cyan accent kept apart from method and git colours, "request ↔ commit" motif; method colours and the editor theme follow the tokens.
- Removed unused dependencies (`@radix-ui/react-accordion`, `@tanstack/eslint-plugin-query`) and the résumé fetch on the home page.

### UX upgrade — Round 2: beyond the alternatives
- **JSONPath filter** on JSON responses (`$.items[*].id`, `$..id`, slices, negative indexes), with invalid / no-result feedback; search and copy use the filtered result.
- **Compare** with the previous response for the same request (the saved one, the last send, or history): added / removed / changed paths with before → after, changed headers, and an ignore list for paths and header names. Rare elsewhere, paid in Kreya.
- **Share links with no server** — Copy as → Share link puts the request in the URL fragment (never sent to any server). Credentials in headers, URL userinfo and query parameters like `api_key` become `<<VARIABLES>>`; opening a link previews it, never sends it, and Import adds it to a Shared collection (or `hittable/shared/`). Fragments are size-capped and schema-checked as untrusted input.
- **Production guard** — `HITTABLE_PRODUCTION=true` (an Environment toggle, or the variable in env.json) shows a red PRODUCTION badge and confirms any state-changing send, naming the host. The terminal app honours the same variable with a second ctrl+r.
- **Git-safe secrets** — `hittable/env.local.json` is layered over `env.json` in both apps and listed in `hittable/.gitignore` (the web app appends it when it opens a folder; `hittable init` writes it).
- Terminal app parity: Esc cancels an in-flight request, unknown `<<KEY>>`s are named after sending, and copy-as-curl is shell-safe (single quotes escaped, headers in a stable order).

### UX upgrade — Round 1 (see docs/web-ux-requirements.md)
- **Command palette (Ctrl/Cmd+K)** — fuzzy search over every request, folder-mode file and action (Environment, Import, Export, History, Notes, Auth, Copy as cURL, switch Local/Folder…), recent items first, shortcut hints on each row. A "Search… ⌘K" button sits in the top bar.
- **One shortcut registry** drives the palette, a new `?` / Ctrl/Cmd+/ cheatsheet, the Info dialog and the landing page. Beautify moved from Ctrl/Cmd+J (the browser's Downloads) to **Shift+Alt+F**.
- **Body types** — None, JSON, Text and Form (URL-encoded rows). The type is inferred from the body and Content-Type, never stored, so files and collections are unchanged; invalid JSON blocks Send only for a JSON body.
- **OPTIONS** can be sent.
- **Cancel** — Send turns into Cancel while a request is in flight (Esc in the URL bar too); a 65 s client backstop behind the proxy's own timeout.
- **Variables** — `<<KEY>>` in the URL is teal when defined and red when not, with a note naming unknown variables and an Open Environment link. Values are never shown.
- **Curl paste** fills the form at once (no 1 s raw flash) with an Undo toast.
- **Copy as** cURL, JavaScript fetch, Python requests or HTTPie, variables filled in.
- **Response status** coloured by class (2xx success, 1xx/3xx info, 4xx warning, 5xx danger) with the reason phrase filled in for HTTP/2; size is the bytes received, reported by the proxy.
- **Extension** — the "No Extension Found" dialog no longer opens on every visit. A status button explains on demand, and a localhost send without it shows an inline message with an Install button.
- **Folder mode** asks before deleting from disk, naming the item (and saying a folder goes with everything in it).
- **Toasts** use the app's dark surface (the class-concatenation bug that dropped their colours is fixed), are announced (`status` / `alert`) and can carry an action.
- **Readability and access** — no text below 11px, dim text raised to WCAG AA contrast, colours from design tokens (`--surface-*`, `--success/--info/--warning/--danger`), real tabs (`role="tab"`, arrow keys), focusable sidebar rows, labelled icon buttons, a focus trap in the Environment dialog. The axe suite now checks colour contrast.
- Removed the unused `@tanstack/react-query`.

### Security
- **Unused JSON highlighter removed** — `SyntaxHighlighter` wrote response bodies into the page unescaped; it was never rendered anywhere, so it was deleted rather than kept around as a trap.
- **Notes XSS** — markdown notes, which can arrive from a shared folder or an import, are sanitized with DOMPurify before rendering.
- **Proxy hardening** — `/api/proxy` refuses loopback, private, link-local (cloud metadata) and other reserved addresses, checked at connect time so DNS rebinding and redirects are covered; adds a per-client rate limit, a 30 s upstream timeout, request and response size caps, and rejects `CONNECT`/`TRACE` and malformed headers. Errors carry real HTTP statuses (400/403/413/429/502/504). Tunable via `PROXY_*` env vars (see `.env.example`).
- **Asset proxy removed** — `GET /api/proxy/asset` was unused and served any URL's content, HTML included, from the app's origin with `Access-Control-Allow-Origin: *`.
- **Extension messaging** — requests carry an id so concurrent replies cannot swap; messages are posted to the page's origin instead of `*`; the service worker refuses non-localhost URLs. Extension 1.0.1.
- **Security headers** — `X-Content-Type-Options`, `X-Frame-Options`, CSP `frame-ancestors`, `Referrer-Policy`, `Permissions-Policy`, HSTS; `X-Powered-By` dropped.

### Fixed (opening files — web and terminal now behave the same)
- **Images and binaries were opened as text in the web app** — a PNG showed as garbage in the code editor, and the next keystroke autosaved the garbage over it. Images now show as a picture with type, size and dimensions; other binaries and text over 1 MiB show a notice; none of them is ever written back. The terminal app shows the same labels ("PNG image · 3 × 2 · 73 B").
- **SVG** opens as code in both apps; the web app adds a picture Preview (drawn through `<img>`, so an SVG's scripts never run).
- **.hit files open in the Runner** in the web app too, as in the terminal; invalid files still open in Text.
- **Half-typed Params/Headers JSON in the web Runner was saved as `{}`**, wiping them on disk and in Text view. The last valid value is kept, and the tab is no longer reformatted under the cursor after each save.
- **Opening a .hit rewrote it** (reformatted JSON, noise in git) in both apps; a file is now only written when the request changes.
- **Web saves coalesce** — a burst of typing writes the latest text once instead of the whole file per keystroke (a 5,000-line file was rewritten ~200 KB per key).

### Fixed (edge-case users)
- **Blocked storage** — with cookies/storage disabled, reading localStorage threw on startup and the whole app failed to render. It now runs without persistence.
- **Safari: HTML preview Inspect** never worked — WebKit runs no event listeners inside a script-less sandboxed iframe. Inspect now works from a layer over the preview using `elementFromPoint`; the highlight also tracks the preview's own scroll and survives a new response.
- **Safari: dialogs leaked keyboard focus** — Safari's default Tab skips buttons and jumped out of the dialog. Dialogs now move focus themselves (editors that indent with Tab are left alone).
- **Reduced motion** — the OS "reduce motion" setting now turns off transitions and toast animations.
- **Docs for keyboard users** — wide code blocks and tables are focusable so they can be scrolled without a mouse.

### Removed
- Dead code and files nothing loads: `AppHeader`, `EnvFileEditor`, unused `DirectoryService` helpers and types, an icon font and Roboto/Titillium fonts from an old template, an unused Bootstrap-style CSS kit, unused images, a stale `browserExtension.crx`, a 21.8 MB macOS binary committed in `hittable/`, and the dependencies `axios`, `class-variance-authority`, `js-beautify`, `tw-animate-css` and `@bany/curl-to-json`.
- Shell app: the `internal/envfile`, `internal/explorer` and `internal/httpclient` packages, which nothing imported.
- Out-of-date planning notes: `PROJECT_SUMMARY.md`, `NEW_FEATURE_IDEAS.md`, `UX_PLAN.md`, `shellapp/docs/`.
- The home page photo is now served from the app (`public/assets/images/avatar.png`, resized to 162 KB) instead of hotlinked; the résumé fetch times out after 3s and is cached, so a slow portfolio API no longer hangs the home page.

### Added
- Vitest unit/component suite and Playwright end-to-end suite (`pnpm test`, `pnpm test:e2e`); CI workflow running lint, typecheck, tests, build and E2E for the web app and vet/race tests for the shell app on every push and PR.
- Production `Dockerfile` (standalone server, non-root, health check).

### Fixed
- **HTML preview asset loading** — Assets (images, CSS) now load correctly in HTML preview. Added `<base href>` injection using the original request URL's origin and directory path, so relative URLs resolve against the source server. Same-origin assets are rewritten to route through `/api/proxy/asset` endpoint to bypass CORS restrictions. Cross-origin assets still subject to browser CORS rules.
- **HTML preview inspect mode** — Inspect Element mode now works correctly. Removed the injected-script approach (which couldn't run without `allow-scripts`) and replaced with direct DOM access via `iframe.contentDocument`. Hover highlights elements with a cyan overlay; click captures tag name, attributes, and outer HTML.
- **HTML source view readability** — Minified HTML source now displays properly formatted with line numbers. Added `js-beautify` for HTML/CSS/JS reformatting, ensuring minified inline `<script>` and `<style>` blocks are expanded into readable multi-line format. Line numbers and fold indicators now correspond to meaningful, readable lines.
- **Asset proxy endpoint** — New GET `/api/proxy/asset` route for fetching HTML sub-resources (images, CSS) through the server to bypass CORS. Returns assets with proper Content-Type headers and cache headers.
- **Auto-set Content-Type header** — When switching body type (JSON, form-urlencoded, text, multipart), the corresponding Content-Type header is automatically set/updated. Manual overrides are preserved — only auto-set values are replaced. Multipart Content-Type is left to fetch/proxy to set with proper boundary.
- **File row compact chip UI** — File rows now display selected files as compact chips (paperclip icon + filename, truncated at 160px max) with an × button to remove individual files. An "+ Add file" button appears below chips for adding more files. Cleaner visual hierarchy than the previous full-width button.

### Fixed
- **Multipart body not persisted correctly after save** — Root cause: `bodyType` and `multipartFileKeys` were stored in `formInput` but NOT persisted in the collection's stored data (only the curl string was saved, which doesn't encode these fields). After reload, the route was loaded without `bodyType`/`multipartFileKeys`, so the reconstruction logic fell through and didn't rebuild multipart rows. Fix: added `bodyType` and `multipartFileKeys` fields to `THittableCurl` type, persisted them via `updateCurl`, and merged them back when loading routes in Selector.
- **Table/JSON view inconsistency after save** — Same root cause as above: Table view derived from `multipartRows` (empty after reload due to missing persistence), while JSON view showed `formInput.body` (which was correct). Now both views show consistent data because the multipart rows are correctly reconstructed from persisted data.
- **Text field values lost in multipart after save/reload** — Text fields in multipart bodies were serialized to `formInput.body` correctly but the reconstruction logic couldn't identify them without `multipartFileKeys` being persisted. Now fixed with the same persistence fix.

### Changed
- **Multi-file per field** — File rows now support multiple files per field (via `files: File[]` instead of `file?: File`). Each file gets its own chip with individual remove. Standard multipart behavior: multiple files under the same field name are sent as separate parts.
- **File input re-pick after remove** — Fixed classic browser bug where clearing file state didn't reset the `<input type="file">` DOM value. Now resets input value on every removal, so re-picking always works.
- **Icon-only Auth and History buttons** — Auth and History buttons now use icon-only format with tooltips, matching the existing `modal-button-mini` convention used by Import, Notes, and Info buttons
- **Markdown notes editor** — Notes now support Markdown with 3-way view toggle (Edit/Split/Preview); Split mode shows side-by-side raw editor + live preview (stacked on mobile); preview renders headings, lists, code blocks, blockquotes, tables, links; uses `marked` library
- **Notes list UX upgrade** — NotePills now show content preview snippet, FileText icon per note, cyan accent on selected note, improved hover/active states, search icon in search field, empty state with icon
- **Table mode for Body/Headers/Params** — TabEditor now has JSON/Table mode toggle (Braces/Table2 icons); Table mode provides key-value row-based input with add/remove rows; both modes stay in sync with the underlying JSON state
- **Notes modal redesign** — Notebook modal now uses 95vw/85vh sizing (max 1100px), custom modal markup with corner brackets, dark theme, spacious layout with word count footer; replaces generic ModalShell for this flagship feature
- **Info modal expanded** — Added sections for How the Proxy Works, Environment Variables syntax (`<<KEY>>`), and Data & Privacy (everything stays local); Escape keybinding documented
- **Notes unsaved-changes protection** — Closing the Notes modal with unsaved edits now shows a confirmation dialog with Save & Close / Discard / Cancel options; Discard reverts to last-saved state
- **Body content type selector** — TabEditor Body tab now has a content-type dropdown supporting raw/JSON, x-www-form-urlencoded, raw/Text, and multipart/form-data; each type sets the correct Content-Type header when sending; form types use table mode with key-value pairs; text type uses raw textarea without JSON validation
- **Breadcrumb-based route switching** — Clicking collection or route names in the RequestForm breadcrumb now opens a dropdown menu listing all collections/routes; selecting one navigates to it via URL params; works without opening the sidebar

### Fixed
- **Left sidebar collapse missing tools** — Collapsed left sidebar now shows Auth and History buttons (matching the right sidebar's tool set); previously these were missing when the sidebar was collapsed via Ctrl/Cmd+B
- **Mobile responsive layout** — Sidebar auto-collapses on screens < 768px; expanded sidebar shows as overlay with backdrop on mobile; right sidebar hidden on mobile (tools available in collapsed left sidebar); modal sizes use `max-width` to fit small viewports; touch targets increased to 44px minimum on mobile for buttons, tabs, and method selector
- **History not realtime** — History modal now updates live when requests are sent; history state lifted to DataContext so UrlBar writes propagate to HistoryPanel immediately
- **Table mode add row broken** — New empty rows (["", ""]) no longer get silently dropped during JSON serialization; table entries are now maintained as independent state per tab, synced from JSON on mode/tab switch
- **Right sidebar icon sizing** — Sidebar tool icons rebalanced (consistent 14px icons, tighter padding, rounded-lg containers); History count badge now visible with cyan background and proper top-right positioning
- **Cmd/Ctrl+S saves notes** — Note modal now intercepts Cmd/Cmd+S to save the current note, preventing the UrlBar save-collection handler from firing while the notebook is open
- **Add row button visibility** — Table mode add-row buttons now have visible border, background, and proper sizing so they read clearly as actionable buttons
- **Response panel buttons on Headers tab** — Search now filters response headers; Copy button copies all headers as JSON; Raw view toggle hidden on Headers tab (not applicable)
- **Body content type header sync** — Content-Type header is now automatically set based on the selected body type (JSON/form-urlencoded/text/multipart) when sending requests; user-set Content-Type in Headers tab takes precedence
- **Breadcrumb navigation full page reload** — Collection/route dropdown switching in RequestForm breadcrumb now uses `router.push()` for client-side navigation, matching the Selector sidebar's behavior exactly (zero page reload)
- **Sidebar state not persisting** — Sidebar collapsed/expanded state now persists to localStorage and restores on page load; toggling via Ctrl/Cmd+B saves the state immediately
- **Removed debug `console.log` statements** from `app/page.tsx`, `ResponsePanel.tsx`, and `NoteModal.tsx`
- **Crash on corrupted localStorage** — `GetHittableCollections` now catches `JSON.parse` errors and falls back to defaults
- **Set-Cookie parsing** — cookies whose `Expires` date contains a comma were split apart; every `Set-Cookie` header is now read separately.
- **Crash on network errors in proxy route** — `app/api/proxy/route.ts` now wraps upstream `fetch` in try/catch and returns structured error responses
- **Crash on malformed request body** — `req.json()` in proxy route now has try/catch
- **Crash on non-JSON proxy errors** — `fetchViaProxy` in `hittableProxy.ts` now handles non-JSON responses gracefully
- **Crash on malformed headers** — `JSON.parse(headers)` in `hittableProxy.ts` now has try/catch
- **Crash on malformed import data** — `ImportModal` now validates decompressed data and shows error messages
- **Crash on malformed export data** — `ExportModal` now handles JSON.parse failures gracefully
- **Stack overflow on large exports** — `compressString` now uses loop instead of spread syntax
- **Silent data loss on storage full** — `localStorage.setItem` calls now catch `QuotaExceededError`
- **Unsaved changes lost on close** — Added `beforeunload` warning when there are unsaved changes
- **Windows line endings break curl** — `curlConverter` now normalizes `\r\n` to `\n` before parsing
- **URL params not encoded** — `modifyUrlForNewParams` now uses `encodeURIComponent` for proper encoding
- **Fragment identifiers in URL params** — `getParamsfromUrl` now strips `#fragment` before parsing
- **Duplicate import names** — `ImportModal` now loops to find truly unique names (e.g., "Collection - 1", "Collection - 2")
- **Curl body with single quotes** — `jsonToCurl` now escapes single quotes in body
- **Curl headers with double quotes** — `jsonToCurl` now escapes double quotes in header values
- **Nested objects in curl headers** — `cleanObj` in `curlConverter` now handles non-string values
- **Loose equality** — Changed `==` to `===` in `renameCurlName` and `deleteCurlName`
- **`isAlreadyExists` undefined return** — Now always returns `boolean` instead of `undefined`

### Added
- **ARIA attributes on modals** — `ModalShell` now has `role="dialog"`, `aria-modal`, `aria-labelledby`, focus trap, and focus restoration
- **`aria-label` on modal inputs** — `ModalInput` now accepts and applies `ariaLabel` prop
- **`aria-label` on modal buttons** — Cancel and confirm buttons now have accessible labels
- **`aria-live` on response status** — Response panel status badge now announces changes to screen readers
- **`aria-hidden` on decorative elements** — Corner bracket decorations in modals are now hidden from assistive tech
- **Focus management** — Modals now trap focus and restore previous focus on close
- **Error feedback in modals** — Import and Export modals now show error messages to users
- **`GetResume` error handling** — Landing page gracefully handles resume API failures
