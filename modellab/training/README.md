# training/ — the practice (step 4)

| File | What it does |
|---|---|
| `train.py` | trains one version on a Mac: `./lab train NAME --data data/examples-v2 [--from OLD]`. The top of the file explains each stage. |
| `memory_fix.py` | makes training fit in 16 GB (one part of the maths done in chunks). `python training/memory_fix.py` checks it. |
| `requirements-mac.txt` | the Python tools, installed into `.venv/` by `./lab setup` |
| `gpu/` | the same on a rented Nvidia GPU, with a big open teacher writing examples for every job (`whole_pipeline_gpu.sh`) |

Output goes to `runs/NAME/`: the trained layer (`adapters.safetensors`), checkpoints, settings and `train.log`.
Then `./lab package NAME`.
