# scoring/ — how well, how fast (steps 2 and 6)

| File | What it does |
|---|---|
| `exam.sh` | `./lab exam NAME`: starts the model alone, gives it every case in `exams/`, saves the score in `results/` |
| `speed_test.py` | `./lab speed NAME`: start-up time, memory, words per second → `results/NAME-bench.json` |

Compare saved scores with `./lab compare qwen3.5-0.8b-base hittable-0.8b-v1 hittable-0.8b-v2`.
The grading itself is Go code in `internal/exam/`.
