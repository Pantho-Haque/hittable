# models/ — every model file

| File | What it is |
|---|---|
| `qwen3.5-0.8b.gguf` | the base model, untouched (downloaded by `./lab setup`) |
| `hittable-0.8b-v1-q4_k_m.gguf` | version 1, 4-bit |
| `hittable-0.8b-v1-q8_0.gguf` | version 1, 8-bit (a size experiment) |
| `hittable-0.8b-v1-ck1556-…`, `-ck2334-…` | version 1 halfway and three quarters through training (an experiment) |
| `hittable-0.8b-v2-q4_k_m.gguf` | **version 2, the current best** |

`./lab package NAME` adds files here; nothing is ever overwritten. `.gguf` files are not in git (500 MB+ each).
`models.json` lists the models that can be downloaded, each pinned to an exact file and checksum.
