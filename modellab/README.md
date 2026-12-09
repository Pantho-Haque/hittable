# modellab: building hittable's own small AI model

This folder builds one small AI model that will later help inside the hittable app with four jobs:

| Job | What the model does |
|---|---|
| **commit** | writes a commit message for your staged changes |
| **completion** | finishes the line of code you are typing |
| **body** | drafts the JSON body of a request in a `.hit` file |
| **explain** | explains an HTTP response in two or three sentences |

The app does **not** use the model yet. Building and proving it comes first; connecting it to the app is a later step
(`app-integration/` keeps those pieces). Everything here (code, data, the model files, the program that runs them)
lives inside this folder.

New to this? Read this page, then [GLOSSARY.md](GLOSSARY.md) for the words, then open `results/report.html` for the
whole story with pictures.

## The idea in six steps

We take a small free model that knows a bit of everything, and teach it our four jobs by showing it many examples of
"question → right answer". Exams before and after tell us whether it really learned.

| Step | What happens | Command | Where |
|---|---|---|---|
| 1 · get the model | download Qwen3.5-0.8B (0.5 GB, Apache-2.0 licence) and the program that runs it | `./lab setup` | `models/`, `data/base-model/`, `runtime/` |
| 2 · exam first | 728 test cases; the model answers each one exactly as the app would ask, and is graded | `./lab exam qwen3.5-0.8b` | `exams/`, `scoring/`, `results/` |
| 3 · make examples | pairs of question → right answer, built with the app's own prompt code; checks throw out bad ones | `./lab examples code` / `v2` | `teaching/`, `data/examples-*/` |
| 4 · practise | the model answers each example, compares with the right answer, adjusts a thin extra layer | `./lab train NAME --data DIR` | `training/`, `runs/NAME/` |
| 5 · package | fold that layer into the model, save it as one `.gguf` file, compress it to 4 bits | `./lab package NAME` | `packaging/`, `models/` |
| 6 · exam again | the same 728 cases, so the scores compare honestly | `./lab exam NAME`, `./lab compare A B` | `results/` |

`./lab help` lists every command. Try any model by hand with `./lab ask NAME "question"` or `./lab test NAME`.

## Where things are

```
modellab/
├── lab              the one command for every step
├── README.md        this page
├── GLOSSARY.md      every word explained
├── JOURNAL.md       a dated diary of every run, number and decision
│
├── exams/           the test cases, one folder per job           (never used for training)
├── teaching/        making examples: who writes them, how they are checked
│   └── claude-written/   the .hit examples and commit reviews Claude wrote for v2
├── training/        the practice itself (train.py), and the memory fix that makes it fit on a Mac
│   └── gpu/         the same on a rented Nvidia GPU, with a big open teacher
├── packaging/       merge → .gguf → compress; the model card; publishing
├── scoring/         giving a model the exams; measuring its speed and memory
├── models/          every model file: the base and each version we made (+ models.json)
├── results/         every exam score, speed test, and report.html
│
├── cmd/  internal/  the Go code the steps run (see their README.md)
├── app-integration/ the app-side AI pieces, kept for when we connect the model
│
└── (made by the steps, not in git)
    data/            base-model/ weights · code-sources/ · teacher-models/ · examples-v1/ v2/ · work/
    runs/            one folder per trained version: the layer, checkpoints, merged weights, train.log
    runtime/         the llama.cpp server program            tools/  llama.cpp's converter
    logs/  .state/   server logs; run files and built tools
```

## Where it stands (5 November 2026)

| | base | v1 | **v2** |
|---|---|---|---|
| commit message usable as written | 42% | 74% | **86%** |
| completion: first line right | 0% | 20% | **21%** |
| body: the fields that were asked for | 5% | 14% | **76%** |
| explanation covers the key points | 91% | 79% | **93%** |
| file size · memory | 508 MiB · 1.0 GB | 505 MiB · 1.0 GB | 505 MiB · 1.0 GB |

v2 (`models/hittable-0.8b-v2-q4_k_m.gguf`) passes the quality bar for all four jobs. Still to do: score the coding
agent (you run it: `./lab agent hittable-0.8b-v2`), and publish (`./lab publish hittable-0.8b-v2`). The whole history,
with charts, is in `results/report.html`.

## Rules we keep

- **One model at a time.** Two servers slow each other down and make timings meaningless.
- **Every version gets a new name** (`hittable-0.8b-v1`, `-v2`, …). Nothing is overwritten; the base stays for comparison.
- **Exams are never training material.** Otherwise the model could memorise the answers and the score would mean nothing.
- **Every example passes the app's own checks**, the same ones the app uses on real answers.
- **The app is untouched.** Nothing in `shellapp/` refers to this folder.





