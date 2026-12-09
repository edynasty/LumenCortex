# D5 F4-R2 proposed scoped CI and local verification

This independent **local harness/evidence** lives outside the immutable production checkout. Test subject: `3ff6cc881249d32097a5b91af4a3216881539df5`, tree `281975a82689d56e4f30358c18847358b51bb946`. The prior evidence commit `67c2957903f8bca983f52d549d845f9d2f25a325` is unchanged. No active GitHub workflow was added or modified.

1. Read **TRIGGER_AUDIT.md** for the positive reason there was no remote action.
2. **harness/ALLOWLIST.json** pins the exact 40 Darwin / 39 Linux top-level tests from the previous reviewed, benign Normal and Race transcripts. It includes named subtests and their package ownership. All six packages are named literally.
3. **harness/run_scoped.py** verifies the exact Git commit **and** tree and rejects any untracked or ignored checkout files before execution. The fixed package+test regex has no broad or fallback mode. A clean checkout is checked again after each successful run.
4. **harness/d5-f4-r2-specialized-exact.proposed.yml** is an inert manual-only draft, outside `.github/workflows`. Never register it by changing main under this authorization. The official checkout/setup-go actions, the precise driver bytes and the allowlist all have immutable pins. The draft grants read-only contents, never dispatches another workflow, never pushes/tags, opens a PR, uploads a paid artifact or invokes any model.
5. **LOCAL_SCOPED_VERIFICATION.json** lists the actual observations, failures and gaps. **HOSTED_CI_RECEIPT.json** intentionally contains no run ID, URL or checkout. A local run, even in Linux, is not a GitHub-hosted run.

The frozen production and original full-repository gates are unchanged. No new F4 readiness/acceptance, deployment grant or overall partial-to-full upgrade is implied. Full Normal/Race suite, Windows runtime and historical 030/031 remain NOT_RUN. No external reviewer was dispatched.
