"""Actual future adapter/Core CLI in official task Sandbox; local SSE only."""
import argparse
import asyncio
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import json
from pathlib import Path
import threading
import tomllib

from harbor.models.agent.context import AgentContext
from harbor.models.task.config import EnvironmentConfig
from harbor.models.trial.paths import TrialPaths
from benchmark_agent import LcxBenchmark
from secure_docker import SecureDocker


async def main(args):
    args.output.mkdir(parents=True, exist_ok=False)
    requests = []
    class Handler(BaseHTTPRequestHandler):
        def log_message(self, *args):
            pass
        def do_POST(self):
            body = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
            requests.append({"path": self.path, "model": body.get("model")})
            response = 'data: ' + json.dumps({"choices": [{"delta": {"content": "Offline network integration complete."}, "finish_reason": "stop"}]}) + '\n\ndata: [DONE]\n\n'
            self.send_response(200)
            self.send_header("Content-Type", "text/event-stream")
            self.end_headers()
            self.wfile.write(response.encode())
    listener = ThreadingHTTPServer(("0.0.0.0", 18180), Handler)
    thread = threading.Thread(target=listener.serve_forever, daemon=True)
    thread.start()
    paths = TrialPaths(trial_dir=args.output)
    env = SecureDocker(environment_dir=args.task / "environment", environment_name="lc-tb2-adapter-smoke",
        session_id="lc-tb2-adapter-" + args.output.name, trial_paths=paths,
        task_env_config=EnvironmentConfig.model_validate(tomllib.loads((args.task / "task.toml").read_text())["environment"]))
    try:
        await env.start(False)
        agent = LcxBenchmark(logs_dir=paths.agent_dir, binary_path=args.binary,
            proxy_url="http://host.docker.internal:18180/v1", run_id="offline-sandbox-integration")
        await agent.setup(env)
        context = AgentContext()
        await agent.run("Reply with a short offline acknowledgement; do not execute task actions.", env, context)
        result = json.loads((paths.agent_dir / "result.json").read_text())
        record = {"status": result.get("status"), "model_requests": requests,
            "metadata": context.metadata, "paid_requests": 0, "official_verifier_executed": False}
        (args.output / "smoke-result.json").write_text(json.dumps(record, indent=2))
        print(json.dumps(record, indent=2))
        if result.get("status") != "completed" or len(requests) != 1:
            raise RuntimeError("future adapter did not complete exactly one offline request")
    finally:
        await env.stop(True)
        listener.shutdown()
        listener.server_close()
        thread.join()


from admission import launch_scope


if __name__ == "__main__":
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument("--task", type=Path, required=True)
    p.add_argument("--binary", type=Path, required=True)
    p.add_argument("--output", type=Path, required=True)
    with launch_scope("environment-acceptance", {"scenario": "original-adapter-smoke"}):
        asyncio.run(main(p.parse_args()))
