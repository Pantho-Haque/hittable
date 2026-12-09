#!/usr/bin/env python3
"""STEP 3 · Check a file of .hit teaching examples: one {"task": {...}, "answer": "..."} per line.
  python3 teaching/check_hit_examples.py teaching/claude-written/hit-examples-1.jsonl
  -> prints every problem, exits 1 if any.

The rules: a body is the JSON only (never wrapped in {"headers":..,"body":..}), at most ~20 lines,
placeholders only from the listed envKeys; an explanation is 2-3 plain sentences, 40-450 characters."""
import json, re, sys

PH = re.compile(r"<<([A-Za-z0-9_.-]+)>>")
bad = 0
n = {"body": 0, "explain": 0}
for i, line in enumerate(open(sys.argv[1]), 1):
    if not line.strip():
        continue
    def err(msg):
        global bad
        bad += 1
        print(f"line {i}: {msg}")
    try:
        row = json.loads(line)
    except ValueError as e:
        err(f"not JSON: {e}"); continue
    t, a = row.get("task") or {}, row.get("answer")
    kind = t.get("kind")
    if kind not in n or not isinstance(a, str) or not a.strip():
        err("task.kind must be body|explain and answer a non-empty string"); continue
    n[kind] += 1
    if kind == "body":
        for k in ("instruction", "method", "url", "envKeys"):
            if not t.get(k):
                err(f"body task lacks {k}")
        try:
            v = json.loads(a)
        except ValueError as e:
            err(f"answer is not JSON: {e}"); continue
        if not isinstance(v, (dict, list)):
            err("answer must be a JSON object or array")
        if isinstance(v, dict) and ("headers" in v or "request" in v or ("body" in v and len(v) <= 3)):
            err(f"answer looks wrapped in request structure: keys {sorted(v)}")
        listed = set(t.get("envKeys") or [])
        for m in PH.findall(a):
            if m not in listed:
                err(f"placeholder <<{m}>> is not in envKeys")
        if a.count("\n") > 30 or len(a) > 1400:
            err("answer is too long (keep bodies under ~20 lines)")
    else:
        for k in ("method", "url", "status", "statusText"):
            if t.get(k) in (None, ""):
                err(f"explain task lacks {k}")
        s = a.strip()
        if len(s) < 40 or len(s) > 450:
            err(f"explanation is {len(s)} chars (40-450)")
        if "```" in s or s.startswith("- ") or "\n- " in s or "\n" in s or "**" in s:
            err("explanation must be plain sentences: no lists, fences, markdown or line breaks")
        sentences = len(re.findall(r"[.!?](\s|$)", s))
        if not 2 <= sentences <= 3:
            err(f"explanation has {sentences} sentences (2-3)")
print(f"{n['body']} body, {n['explain']} explain, {bad} problems")
sys.exit(1 if bad else 0)
