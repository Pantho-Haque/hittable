#!/usr/bin/env python3
"""STEP 6 · How much one model costs to run: start-up time, memory, speed.

Starts the model alone on llama.cpp's server, waits until it answers, then
asks the same fixed question 6 times (the first is a warm-up and is not
counted) and records:

  cold start     seconds from launch until the server answers
  memory         resident memory of the server, idle and after answering
  prompt speed   tokens per second while reading the question
  answer speed   tokens per second while writing 128 tokens
  wall time      seconds for one 128-token answer

Writes results/NAME-bench.json and stops the server.

  ./lab speed hittable-0.8b-v2      (the usual way)
"""
import argparse, json, os, signal, statistics, subprocess, time, urllib.request
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
QUESTION = ("<|im_start|>user\nExplain what an HTTP 409 Conflict response means and give two "
            "common causes in a REST API.<|im_end|>\n<|im_start|>assistant\n")


def post(url, body):
    req = urllib.request.Request(url, json.dumps(body).encode(), {"Content-Type": "application/json"})
    with urllib.request.urlopen(req, timeout=120) as r:
        return json.load(r)


def server_memory(port):
    """Resident bytes of the llama-server listening on this port."""
    pids = subprocess.run(["pgrep", "-f", f"llama-server.*--port {port}"], capture_output=True, text=True).stdout.split()
    total = 0
    for pid in pids:
        kb = subprocess.run(["ps", "-o", "rss=", "-p", pid], capture_output=True, text=True).stdout.strip()
        total += int(kb or 0) * 1024
    return total


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--name", required=True, help="what to call this model in the results")
    ap.add_argument("--gguf", required=True, help="the model file")
    ap.add_argument("--model-tool", required=True, help="the modellab `model` program (./lab passes it)")
    ap.add_argument("--port", type=int, default=8090)
    ap.add_argument("--runs", type=int, default=5)
    a = ap.parse_args()
    url = f"http://127.0.0.1:{a.port}"
    if subprocess.run(["pgrep", "-f", f"llama-server.*--port {a.port}"], capture_output=True).stdout:
        raise SystemExit(f"a model server is already running on port {a.port}: stop it first (one model at a time)")

    started = time.time()
    server = subprocess.Popen([a.model_tool, "serve", "--gguf", a.gguf, "--port", str(a.port), "--ctx", "16384"],
                              stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, env={**os.environ, "MODELLAB_DIR": str(ROOT)})
    try:
        while True:
            try:
                if json.load(urllib.request.urlopen(url + "/health", timeout=2)).get("status") == "ok":
                    break
            except Exception:
                pass
            if time.time() - started > 180:
                raise SystemExit("the server did not start within 180 s")
            time.sleep(0.2)
        cold = time.time() - started
        idle = server_memory(a.port)
        read, write, wall = [], [], []
        for i in range(a.runs + 1):  # run 0 warms up and is not counted
            t = time.time()
            r = post(url + "/completion", {"prompt": QUESTION, "n_predict": 128, "temperature": 0, "cache_prompt": False,
                                           "ignore_eos": True, "seed": 1})
            if i:
                read.append(r["timings"]["prompt_per_second"]); write.append(r["timings"]["predicted_per_second"])
                wall.append(time.time() - t)
        out = {"name": a.name, "gguf": os.path.basename(a.gguf), "fileBytes": os.path.getsize(a.gguf),
               "coldStartS": round(cold, 2), "rssIdleBytes": idle, "rssAfterBytes": server_memory(a.port),
               "promptTokPerS": round(statistics.median(read), 1), "genTokPerS": round(statistics.median(write), 1),
               "wall128S": round(statistics.median(wall), 2), "runs": a.runs}
        print(json.dumps(out, indent=2))
        (ROOT / "results" / f"{a.name}-bench.json").write_text(json.dumps(out, indent=2))
    finally:
        server.send_signal(signal.SIGINT)  # ctrl+c: `model serve` stops llama-server; a plain kill would leave it running
        try:
            server.wait(10)
        except subprocess.TimeoutExpired:
            server.kill()
        subprocess.run(["pkill", "-f", f"llama-server.*--port {a.port}"])  # never leave a second model running


if __name__ == "__main__":
    main()
