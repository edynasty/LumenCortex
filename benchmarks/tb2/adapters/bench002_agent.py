"""BENCH-002 connection/deadline binding; frozen historical adapter is unchanged."""
import json
import shlex
from pathlib import Path
from urllib.parse import urlsplit

from lcx_agent import _Lcx, MAX_STEPS, ROOT

MODEL = "deepseek-v4.1-flash-1017"


class LcxBench002(_Lcx):
    ARM = "BENCH002"
    CLI = f"{ROOT}/lcx"

    @staticmethod
    def name() -> str:
        return "lcx"

    def __init__(self, *args, binary_path, proxy_url, run_id, **kwargs):
        super().__init__(*args, **kwargs)
        self.binary_path = Path(binary_path)
        parsed = urlsplit(proxy_url)
        if (parsed.scheme != "http" or parsed.hostname != "host.docker.internal"
                or not parsed.port or parsed.path != "/v1" or parsed.query
                or parsed.username or parsed.password or parsed.fragment):
            raise ValueError("BENCH002 requires the dedicated host proxy /v1 endpoint")
        self.proxy_url = proxy_url
        self.run_id = run_id

    async def setup(self, environment):
        if not self.binary_path.is_file():
            raise FileNotFoundError("candidate binary missing")
        await environment.exec(
            command=f"mkdir -p {ROOT}/xdg/lumencortex {ROOT}/state && chmod -R 777 {ROOT}",
            user="root")
        await environment.upload_file(self.binary_path, self.CLI)
        await environment.exec(command=f"chmod 755 {self.CLI}", user="root")

    def _config(self, workspace):
        config = super()._config(workspace)
        provider = config["providers"]["local"]
        old = next(iter(provider["models"].values()))
        old["modelID"] = MODEL
        provider["models"] = {MODEL: old}
        provider["settings"]["baseURL"] = self.proxy_url
        provider["settings"]["headers"] = {
            "X-Exp-Tag": self.logs_dir.parent.name, "X-Bench-Run": self.run_id,
            "X-Bench-Trial": self.logs_dir.parent.name,
        }
        config["model"] = f"local/{MODEL}"
        return config

    async def run(self, instruction, environment, context):
        # The preregistered _Lcx.run hard-codes the historical executable.
        # Keep its config and collection contracts, but launch the staged CLI directly.
        workspace = await self._workspace(environment)
        local = self.logs_dir
        local.mkdir(parents=True, exist_ok=True)
        config = local / "lumencortex.json"
        prompt = local / "instruction.md"
        config.write_text(json.dumps(self._config(workspace), indent=1))
        prompt.write_text(instruction)
        await environment.upload_file(config, f"{ROOT}/xdg/lumencortex/lumencortex.json")
        await environment.upload_file(prompt, f"{ROOT}/instruction.md")
        await environment.exec(command=f"chmod -R a+rwX {ROOT}", user="root")
        env = {
            "XDG_CONFIG_HOME": f"{ROOT}/xdg",
            "XDG_STATE_HOME": f"{ROOT}/state",
            "XDG_CACHE_HOME": f"{ROOT}/cache",
            "LCX_EXP_KEY": "dummy-exp-key",
            "LCX_POLICY": "full",
            "LCX_MAX_STEPS": str(MAX_STEPS),
            "LCX_DEADLINE": "900s",
        }
        command = (
            f"cd {shlex.quote(workspace)} && "
            f'{self.CLI} agent "$(cat {ROOT}/instruction.md)" '
            f'> {ROOT}/result.json 2> {ROOT}/stderr.txt; echo "exit=$?" > {ROOT}/exit.txt'
        )
        try:
            await environment.exec(command=command, env=env)
        finally:
            await self._collect(environment, context)
