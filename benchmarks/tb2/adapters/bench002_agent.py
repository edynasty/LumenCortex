"""BENCH-002 connection/deadline binding; frozen historical adapter is unchanged."""
from pathlib import Path
from urllib.parse import urlsplit

from lcx_agent import _Lcx, ROOT

MODEL = "deepseek-v4.1-flash-1017"


class LcxBench002(_Lcx):
    ARM = "BENCH002"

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
        await environment.upload_file(self.binary_path, f"{ROOT}/lcx-go")
        await environment.exec(command=f"chmod 755 {ROOT}/lcx-go", user="root")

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
        class DeadlineEnvironment:
            def __getattr__(self, key):
                return getattr(environment, key)

            async def exec(self, *args, **kwargs):
                env = kwargs.get("env")
                if env and env.get("LCX_POLICY"):
                    kwargs["env"] = {**env, "LCX_DEADLINE": "900s"}
                return await environment.exec(*args, **kwargs)

        await super().run(instruction, DeadlineEnvironment(), context)
