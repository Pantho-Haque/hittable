# teaching/ — making the teaching examples (step 3)

A teaching example is one question with its right answer, in exactly the form the app asks it. Every example must pass
the app's own checks before it is used.

| File | What it does | Run it with |
|---|---|---|
| `make_code_examples.sh` | hides pieces of real open-source code; the hidden piece is the answer (completion) | `./lab examples code` |
| `code-sources.txt` | the open-source projects used, with their licences | |
| `build_v2_examples.py` | builds v2's set from `claude-written/`, removes anything close to an exam case, applies the app's checks | `./lab examples v2` |
| `claude-written/` | the 301 `.hit` examples and the reviews of all 395 commit examples Claude wrote for v2 | |
| `check_hit_examples.py` | checks a `.hit` examples file against the rules (body only, field names, length…) | |
| `teach_with_open_model.sh` | an open model (Qwen3.5-4B) writes `.hit` examples instead, on this Mac | `./lab examples teacher` |
| `teacher.py` | talks to that open model (also used by the GPU route) | |

The prompts themselves come from `internal/jobs/` (the same code the app's AI pieces use), through `cmd/examples`.
