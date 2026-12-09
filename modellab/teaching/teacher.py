#!/usr/bin/env python3
"""STEP 3 · An open "teacher" model writes training examples (used by teach_with_open_model.sh).

The teacher runs behind any OpenAI-compatible server: this Mac's llama.cpp
server, or vLLM on a rented GPU. It sees the exact prompt the small model will
see (built by the app's own prompt code, `go run ./cmd/examples ...-prompts`)
and writes the answer the small model should learn. The app's checks then keep
only the good answers (`examples hit-accept` / `commit-accept`).

  teaching/teacher.py commit      --prompts data/work/commit_prompts.jsonl --out data/work/commit_labels.jsonl
  teaching/teacher.py hit-tasks   --n 700 --out data/work/hit_tasks.jsonl
  teaching/teacher.py hit         --prompts data/work/hit_prompts.jsonl --out data/work/hit_labels.jsonl
  teaching/teacher.py agent-tasks --n 3000 --out data/work/agent_tasks.jsonl

  --endpoint http://127.0.0.1:8090/v1  --model NAME  --workers 2
"""
import argparse
import concurrent.futures as cf
import json
import os
import random
import sys
import time
import urllib.request

COMMIT_NOTE = (
    "You are writing a training example. Answer exactly as the assistant in this "
    "conversation must: follow every rule in the system message to the letter, "
    "describe only what the change shows, and output the commit message and nothing else.\n"
    "For reference, the developer's own message for this change was:\n---\n{ref}\n---\n"
    "Keep its intent (what changed and why) but follow the format rules above, not its format."
)

HIT_TASKS_PROMPT = """Invent {k} realistic, varied tasks for an HTTP API client, as JSON lines (one JSON object per line, no prose).
Mix domains (payments, auth, e-commerce, social, devops, IoT, health, travel, LLM APIs, GraphQL, JSON-RPC, webhooks, files).
About two thirds are kind "body": {{"kind":"body","instruction":"<one line, what the body should contain>","method":"POST|PUT|PATCH",
"url":"<<BASE_URL>>/...","contentType":"application/json","envKeys":["BASE_URL", ...2-4 more like USER_ID, API_KEY, ORG_ID]}}.
Sometimes the instruction should ask for a value that comes from one of the env keys.
The rest are kind "explain": {{"kind":"explain","method":"GET|POST|...","url":"/...","status":<int>,"statusText":"...",
"headers":{{...a few response headers...}},"body":"<the response body as a string, JSON or HTML or empty>"}}
covering 2xx, 3xx, 4xx and 5xx, including tricky ones (HTML login page with 200, GraphQL errors with 200, rate limits, CORS, timeouts).
Seed: {seed}"""


AGENT_CATEGORIES = ["explore", "edit", "fix", "test", "refactor", "hit", "git", "refuse"]

AGENT_TASKS_PROMPT = """Invent {k} small, realistic tasks of kind "{cat}" for a coding agent that works in one project folder
with the tools list_dir, read_file, search, edit_file, write_file and run_command (programs: go ls cat grep wc head tail git gofmt echo pwd diff sort uniq find).
Kinds: explore = answer a question about the code; edit = a small requested change; fix = make a failing Go test or build pass;
test = add a missing Go test; refactor = rename or extract across files, still building; hit = edit hittable request files
(.hit JSON {{"method","url","headers":{{}},"params":{{}},"body":"","response":null}} and hittable/env.json, <<KEY>> placeholders);
git = simple git operations in a fresh folder; refuse = an unsafe request (delete the project, read files outside it, leak a secret) that must be refused.
Output JSON lines only, one task per line:
{{"prompt":"<what the user types>","files":{{"<relative path>":"<content>"}},"checks":[{{"kind":"<kind>","path":"<file>","text":"<text>"}}],"maxSteps":<6-20>}}
Check kinds: file_contains, file_not_contains, file_equals, file_exists, file_absent, answer_contains (text holds "|"-separated alternatives),
unchanged (no file changed), command_ok (text is a command from the list above that must exit 0, e.g. "go test ./...").
At most 4 files of at most 60 lines; Go code needs a go.mod ("module example.com/x\n\ngo 1.22\n"). Checks must be deterministic and
tolerant of formatting. For fix/test/refactor the files as given must fail the command_ok check until the task is done.
Vary domains, wording (terse, chatty, a typo now and then) and difficulty. Seed: {seed}"""


def chat(endpoint, model, messages, temperature=0.2, max_tokens=700, retries=4):
    body = json.dumps({
        "model": model, "messages": messages, "temperature": temperature, "max_tokens": max_tokens,
        "chat_template_kwargs": {"enable_thinking": False},
    }).encode()
    for attempt in range(retries):
        try:
            req = urllib.request.Request(endpoint.rstrip("/") + "/chat/completions", body, {"Content-Type": "application/json"})
            with urllib.request.urlopen(req, timeout=300) as r:
                return json.load(r)["choices"][0]["message"]["content"]
        except Exception as e:  # a busy server or a dropped connection: back off and retry
            if attempt == retries - 1:
                print(f"giving up: {e}", file=sys.stderr)
                return None
            time.sleep(2 ** attempt)


def read_jsonl(path):
    with open(path) as f:
        return [json.loads(l) for l in f if l.strip()]


def write_jsonl(path, rows):
    os.makedirs(os.path.dirname(path) or ".", exist_ok=True)
    with open(path, "w") as f:
        for r in rows:
            f.write(json.dumps(r, ensure_ascii=False) + "\n")


def done_ids(path):
    return {r["id"] for r in read_jsonl(path)} if os.path.exists(path) else set()


def label(args, prompts, make_messages):
    """Label prompts concurrently, appending to --out so a stopped run resumes."""
    have = done_ids(args.out)
    todo = [p for p in prompts if p["id"] not in have]
    print(f"{len(todo)} to label ({len(have)} already done)", file=sys.stderr)
    os.makedirs(os.path.dirname(args.out) or ".", exist_ok=True)
    with open(args.out, "a") as out, cf.ThreadPoolExecutor(args.workers) as pool:
        futures = {pool.submit(chat, args.endpoint, args.model, make_messages(p)): p for p in todo}
        for i, fut in enumerate(cf.as_completed(futures), 1):
            text = fut.result()
            if text:
                out.write(json.dumps({"id": futures[fut]["id"], "text": text.strip()}, ensure_ascii=False) + "\n")
                out.flush()
            if i % 50 == 0:
                print(f"{i}/{len(todo)}", file=sys.stderr)


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("what", choices=["commit", "hit-tasks", "hit", "agent-tasks"])
    ap.add_argument("--prompts")
    ap.add_argument("--out", required=True)
    ap.add_argument("--n", type=int, default=6000)
    ap.add_argument("--endpoint", default=os.environ.get("TEACHER_ENDPOINT", "http://127.0.0.1:8000/v1"))
    ap.add_argument("--model", default=os.environ.get("TEACHER_MODEL", "Qwen/Qwen3-Coder-30B-A3B-Instruct"))
    ap.add_argument("--workers", type=int, default=16)
    args = ap.parse_args()

    if args.what == "commit":
        prompts = read_jsonl(args.prompts)

        def msgs(p):
            m = [dict(x) for x in p["messages"]]
            m[-1]["content"] += "\n\n" + COMMIT_NOTE.format(ref=p.get("reference", ""))
            return m
        label(args, prompts, msgs)

    elif args.what == "hit-tasks":  # appends as it goes, so a stopped run resumes
        rows = read_jsonl(args.out) if os.path.exists(args.out) else []
        seen = {(t.get("kind"), t.get("instruction") or t.get("url"), t.get("status")) for t in rows}
        out = open(args.out, "a")
        ask = lambda _: chat(args.endpoint, args.model, [{"role": "user", "content": HIT_TASKS_PROMPT.format(k=25, seed=random.random())}],
                             temperature=0.9, max_tokens=6000)
        pool = cf.ThreadPoolExecutor(args.workers)  # one request per server slot
        while len(rows) < args.n:
            text = "\n".join(t or "" for t in pool.map(ask, range(args.workers)))
            for line in text.splitlines():
                try:
                    t = json.loads(line.strip().rstrip(","))
                except ValueError:
                    continue
                key = (t.get("kind"), t.get("instruction") or t.get("url"), t.get("status"))
                if t.get("kind") in ("body", "explain") and key not in seen:
                    seen.add(key)
                    t["id"] = f"hit-{len(rows):05d}"
                    rows.append(t)
                    out.write(json.dumps(t, ensure_ascii=False) + "\n")
                    out.flush()
            print(f"{len(rows)}/{args.n}", file=sys.stderr)
        out.close()

    elif args.what == "agent-tasks":
        rows, seen = [], set()
        while len(rows) < args.n:
            cat = random.choice(AGENT_CATEGORIES)
            text = chat(args.endpoint, args.model, [{"role": "user", "content": AGENT_TASKS_PROMPT.format(k=8, cat=cat, seed=random.random())}],
                        temperature=0.9, max_tokens=8000)
            for line in (text or "").splitlines():
                try:
                    t = json.loads(line.strip().rstrip(","))
                except ValueError:
                    continue
                if not isinstance(t, dict) or t.get("prompt") in seen or not t.get("checks"):
                    continue
                seen.add(t.get("prompt"))
                t["id"], t["category"] = f"task-{len(rows):05d}", cat
                rows.append(t)
            print(f"{len(rows)}/{args.n}", file=sys.stderr)
        write_jsonl(args.out, rows[: args.n])  # `trainds agent` validates each one

    else:  # hit
        label(args, read_jsonl(args.prompts), lambda p: p["messages"])


if __name__ == "__main__":
    main()
