"""Thin BENCH005 binding: official-prompt file contracts; no task solving or scoring."""
import json
from bench002_agent import LcxBench002, ROOT


class LcxBench005(LcxBench002):
    ARM = "BENCH005"

    def __init__(self, *args, delivery=None, **kwargs):
        super().__init__(*args, **kwargs)
        self.delivery = delivery

    async def run(self, instruction, environment, context):
        contract = self.delivery
        if contract:
            path = self.logs_dir / "delivery.json"
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_text(json.dumps(contract))
            await environment.upload_file(path, f"{ROOT}/delivery.json")

        class DeliveryEnvironment:
            def __getattr__(self, name):
                return getattr(environment, name)

            async def exec(self, *args, **kwargs):
                env = kwargs.get("env")
                if contract and env and env.get("LCX_POLICY"):
                    kwargs["env"] = {**env, "LCX_DELIVERY": f"{ROOT}/delivery.json"}
                return await environment.exec(*args, **kwargs)

        await super().run(instruction, DeliveryEnvironment(), context)
