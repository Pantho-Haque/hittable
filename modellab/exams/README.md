# exams/ — the test cases (steps 2 and 6)

One folder per job. Each `.jsonl` file holds one case per line: the question exactly as the app would ask it, and what a
right answer must contain. `./lab exam NAME` gives a model every case and saves its score in `results/`.

| Folder | Cases | Each case has |
|---|---|---|
| `commit/` | 322 | a real commit's changes and the developer's own message (`chronicle.jsonl` is downloaded, `local.jsonl` is this repo's history) |
| `fim/` | 200 | code with a gap, and what was really in the gap |
| `body/` | 120 | a request (method, URL, env keys) and the fields the body must have |
| `explain/` | 84 | an HTTP response and the facts a good explanation must mention |
| `agent/` | 61 | a small coding task in a throwaway folder, and the checks that prove it was done |

Files named `claude.jsonl` were written by Claude for testing only. **Nothing in this folder is ever used for training**;
`cmd/examples` refuses to read from here, and `teaching/build_v2_examples.py` removes any example too close to a case.
