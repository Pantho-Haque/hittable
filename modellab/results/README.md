# results/ — scores

- `DATE-NAME.json` / `.md`: one exam run (`./lab exam NAME`): every score, plus the settings it ran with.
- `DATE-NAME-cases.jsonl`: every answer the model gave in that run (not in git: it quotes exam data).
- `NAME-bench.json`: one speed and memory test (`./lab speed NAME`).
- `report.html`: the whole story, explained, with charts. Open it in a browser (`./lab report`).

Runs named `…-body` or `…-commit` re-scored one job after an app fix, so every model is compared under the same rules.
