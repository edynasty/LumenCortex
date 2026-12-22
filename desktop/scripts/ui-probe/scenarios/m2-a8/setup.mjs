// A2-8 (module-2-agents DESIGN §15): the session tab's Notebook view over the real Core. The host turns
// Core's execution runtimes on the way a user would (LCX_EVAL_ENABLED=1); which Python Core finds is the
// host's own resolution (PATH), reported here and again by Core in step 02.
export default async function setup({ sh }) {
  let python = "";
  try {
    python = sh("/usr/bin/env", ["python3", "--version"]).trim();
  } catch (err) {
    python = `not found: ${err.message ?? err}`;
  }
  return { appEnv: { LCX_EVAL_ENABLED: "1" }, pythonOnPath: python };
}
