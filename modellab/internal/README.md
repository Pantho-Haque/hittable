# internal/ — Go code shared by the programs in cmd/

| Package | What it is |
|---|---|
| `jobs/commitmsg` | the commit-message job: reads staged changes, builds the prompt, checks the answer (copied from the app) |
| `jobs/codecomplete` | the code-completion job: the request and the cleanup of what comes back |
| `jobs/reqassist` | the two `.hit` jobs: drafting a body, explaining a response |
| `jobs/agent` | the coding agent: its tools (read, search, edit, run) and safety limits |
| `exam` | the graders and score tables for every job |
| `runner` | downloads llama.cpp, starts and stops its server, one model at a time |
| `llm` | talks to a running model server over HTTP |
| `labhome` | where everything lives on disk (inside this folder) |
| `gitx`, `hitfile`, `appconfig` | helpers: git, the `.hit` file format, optional settings |

The `jobs/` packages started as copies of the app's AI code. When the model is connected to the app, these are what
the app will use again (see `app-integration/`).
