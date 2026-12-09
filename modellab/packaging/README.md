# packaging/ — from a trained layer to a model file (step 5)

| File | What it does |
|---|---|
| `package.sh` | `./lab package NAME [8bit]`: merge → convert to `.gguf` → compress → `models/NAME-q4_k_m.gguf` |
| `merge.py` | folds the trained layer into the weights and proves the result answers exactly like before |
| `MODEL_CARD.md` | the description published with the model (sources, licence, scores) |
| `publish.sh` | `./lab publish VERSION`: uploads to Hugging Face (asks first), then records the checksum |
