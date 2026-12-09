# cmd/ — the Go programs the steps run

`./lab` builds and runs these for you; you rarely call them directly.

| Program | Used by | What it does |
|---|---|---|
| `model/` | `./lab setup`, `ask`, `test`, `serve`, `agent` | installs llama.cpp's server into `runtime/`, runs one model file, talks to it |
| `exam/` | `./lab exam`, `compare` | gives a model the exams in `exams/`, grades every answer, compares saved scores, applies the gates |
| `examples/` | `./lab examples …` | builds teaching examples in the app's exact prompt format, and keeps only those the app's checks accept |
| `pin/` | `./lab publish` | records a published model's exact commit, size and checksum in `models/models.json` |
