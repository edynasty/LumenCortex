"""Offline, exact captured closing-SSE replay through unchanged Core CLI."""
import argparse
import hashlib
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import json
import os
from pathlib import Path
import subprocess
import tempfile
import threading

CASES = {"fix-git__dTSkRZh": 295, "tune-mjcf__76bQo8S": 841}


def main(args):
    args.output.mkdir(parents=True, exist_ok=False)
    records = []
    for trial, n in CASES.items():
        source = args.workspace / "bench/evidence/w13-lcpost-v41-20261031-214250/metering/bodies"
        request_path, response_path = source / f"{n:06}.req.json", source / f"{n:06}.resp.txt"
        request_bytes, raw = request_path.read_bytes(), response_path.read_bytes()
        request = json.loads(request_bytes)
        content, models, calls = [], set(), 0
        for line in raw.splitlines():
            if not line.startswith(b"data: ") or line == b"data: [DONE]":
                continue
            try:
                chunk = json.loads(line[6:])
            except ValueError:
                continue
            if chunk.get("model"):
                models.add(chunk["model"])
            for choice in chunk.get("choices", []):
                delta = choice.get("delta", {})
                content.append(delta.get("content") or "")
                calls += len(delta.get("tool_calls") or [])
        text = "".join(content)
        destination = args.output / trial
        destination.mkdir(mode=0o700)
        (destination / "original-response.sse").write_bytes(raw)
        os.chmod(destination / "original-response.sse", 0o600)
        attempts = []
        class Handler(BaseHTTPRequestHandler):
            def log_message(self, *args):
                pass
            def do_POST(self):
                data = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
                attempts.append({"model": data.get("model"), "tools": len(data.get("tools", []))})
                self.send_response(200)
                self.send_header("Content-Type", "text/event-stream")
                self.send_header("Content-Length", str(len(raw)))
                self.end_headers()
                self.wfile.write(raw)
        listener = ThreadingHTTPServer(("127.0.0.1", 0), Handler)
        thread = threading.Thread(target=listener.serve_forever, daemon=True)
        thread.start()
        try:
            with tempfile.TemporaryDirectory(prefix="lc-dsml-") as temp:
                home = Path(temp)
                work = home / "workspace"
                work.mkdir()
                config = home / "config/lumencortex"
                config.mkdir(parents=True)
                (config / "lumencortex.json").write_text(json.dumps({
                    "model": "replay/captured", "trustedWorkspaces": [str(work)],
                    "providers": {"replay": {"package": "openai-compatible",
                        "settings": {"baseURL": f"http://127.0.0.1:{listener.server_port}/v1", "apiKey": "{env:REPLAY_KEY}"},
                        "models": {"captured": {"modelID": request["model"], "limit": {"context": 600000}}}}}}))
                env = {"PATH": os.environ["PATH"], "HOME": temp, "TMPDIR": temp,
                    "XDG_CONFIG_HOME": str(home / "config"), "XDG_STATE_HOME": str(home / "state"),
                    "XDG_CACHE_HOME": str(home / "cache"), "REPLAY_KEY": "offline-not-a-secret",
                    "LCX_POLICY": "read-only", "LCX_MAX_MODEL_REQUESTS": "1", "LCX_DEADLINE": "30s", "LCX_DEADLINE_RESERVE": "1s"}
                run = subprocess.run([str(args.binary.resolve()), "agent", "Offline protocol regression: inspect captured response only; no task actions."],
                    cwd=work, env=env, capture_output=True, timeout=40)
                # No raw final text/reasoning enters the report or recovery artifacts.
                result = json.loads(run.stdout) if run.stdout.strip().startswith(b"{") else {}
                safe = {k: result.get(k) for k in ("status", "spend", "delivery") if k in result}
                safe["stderr"] = run.stderr.decode(errors="replace")
                safe["binary_sha256"] = hashlib.sha256(args.binary.read_bytes()).hexdigest()
                safe["replayed_sse_bytes"] = len(raw)
                if len(attempts) != 1 or not attempts[0]["tools"]:
                    raise RuntimeError("replay did not exercise exactly one tool-enabled provider request")
                if result.get("spend", {}).get("toolCalls", 0) != 0:
                    raise RuntimeError("unexpected structured tool execution")
                (destination / "cli-outcome.json").write_text(json.dumps(safe, indent=2))
                record = {"trial": trial, "n": n, "core": "937e16177b1e73334c0912199eb835703615aa91",
                    "source_request": str(request_path), "source_response": str(response_path),
                    "request_sha256": hashlib.sha256(request_bytes).hexdigest(), "sse_sha256": hashlib.sha256(raw).hexdigest(), "sse_bytes": len(raw),
                    "request_model": request["model"], "response_models": sorted(models),
                    "provider": "historical metering/Sub2API; actual supplier and checkpoint UNKNOWN",
                    "sampling": {k: request.get(k, "ABSENT / upstream default UNKNOWN") for k in ("temperature", "top_p", "top_k", "seed", "reasoning_effort", "max_tokens", "tool_choice")},
                    "dsml_content": "DSML" in text, "structured_tool_deltas": calls,
                    "cli_exit": run.returncode, "core_outcome": safe, "local_replay_requests": len(attempts),
                    "task_delivery": "NOT_REEXECUTED; no official verifier; historical Reward unchanged", "paid_requests": 0}
                records.append(record)
        finally:
            listener.shutdown()
            listener.server_close()
            thread.join()
    (args.output / "results.json").write_text(json.dumps(records, indent=2))
    print(json.dumps(records, indent=2))


if __name__ == "__main__":
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument("--workspace", type=Path, required=True)
    p.add_argument("--binary", type=Path, required=True)
    p.add_argument("--output", type=Path, required=True)
    main(p.parse_args())
