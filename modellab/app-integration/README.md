# app-integration/ — connecting the model to the app, later

The hittable app (`shellapp/`) has **no model code** right now: building and proving the model comes first. Everything
the app had for AI is kept here, so connecting the model later is one step rather than a rewrite.

`ai-in-the-app.patch` puts back, in one go (made on 5 November 2026, applies to the app as it was left that day):

| Area | What comes back |
|---|---|
| `internal/llm`, `internal/llmhost` | the model client, and downloading / starting / stopping llama-server |
| `internal/commitmsg` | the model-written commit message: prompt, re-ask, and the checks on every claim |
| `internal/codecomplete`, `ui/components/texteditor/ghost.go` | inline code suggestions (grey text, `tab` accepts) |
| `internal/reqassist`, `ui/screens/ai_assist.go` | `.hit` help: `alt+w` drafts a body, `alt+y` explains a response |
| `internal/agent`, `cmd/hittable/agent.go` | `hittable agent`, the coding agent |
| `cmd/hittable/model*.go`, `internal/appconfig` | `hittable model enable / status / test / ask / serve`, and the `ai.*` settings |
| `ui/components/gitpanel`, `ui/screens/*` | the wiring: the Git panel's model draft and `ctrl+r` redraft, model rows in help |
| `content/docs/`, `constants/docs.ts`, `README.md` | the AI documentation pages and links |

To try it (from the repository root, on a branch):

```
patch -p1 --dry-run < modellab/app-integration/ai-in-the-app.patch   # check first
patch -p1 < modellab/app-integration/ai-in-the-app.patch
cd shellapp && go build ./... && go test ./...
```

Before shipping it:

- **Prompt code may have moved on.** The model's prompt code now lives in `modellab/internal/jobs/` and is what the
  model was trained and tested with. If it changed after this patch was made, copy those versions over the app's
  (`commitmsg`, `codecomplete`, `reqassist`, `agent`) so the app asks exactly what the model learned.
- **Pin the published model.** `./lab publish VERSION` records the file's commit, size and checksum in
  `modellab/internal/runner/artifacts.go`; copy those constants into the app's `internal/llmhost/artifacts.go`.
- **The app's model folder is `~/.hittable/models/`**, and its installer removes model files it no longer pins there.
  That is right for the app and was wrong for modellab (it once deleted every trained version here), so modellab's
  copy no longer does it.
