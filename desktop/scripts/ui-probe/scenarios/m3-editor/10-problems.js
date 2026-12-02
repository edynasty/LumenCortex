// @timeout 30000
// Core's reasons, through the packaged adapter: a 5 MB file, a binary file, a state file an earlier build
// kept in .lumencortex (refused; .lumencortex/mcp.json beside it stays readable, as in Core's
// workspace_file_test), a directory, a missing file, a path outside the checkout. The project read goes
// through the Host, which refuses a protected path and a path out of the checkout with one generic answer
// (DT04-CR-06). Then a real ⌘P with the keyboard in the editor.
const id = await probe.api.TerminalStart(__PROJECT__, 100, 24);
await probe.api.TerminalWrite(id, "head -c 5000000 /dev/zero | tr '\\0' a > big.txt; printf '\\000\\001\\002PNG' > bin.dat; mkdir -p .lumencortex/backups; printf STATE > .lumencortex/backups/old.sql; printf '{}\\n' > .lumencortex/mcp.json\r");
await probe.wait(async () => (await probe.api.ReadWorkspaceFile("big.txt")).problem === "too_large", { timeout: 10000, label: "big.txt written" });
await probe.wait(async () => (await probe.api.ReadWorkspaceFile("bin.dat")).file?.binary === true, { timeout: 10000, label: "bin.dat written" });
await probe.wait(async () => (await probe.api.ReadWorkspaceFile(".lumencortex/mcp.json")).file?.content === "{}\n", { timeout: 10000, label: "mcp.json written" });
await probe.api.TerminalClose(id);
const answer = async (path) => {
  try {
    const read = await probe.api.ReadWorkspaceFile(path);
    return read.problem ?? (read.file ? (read.file.binary ? "binary" : "text") : "empty");
  } catch (err) {
    return `error: ${String(err).slice(0, 120)}`;
  }
};
const answers = {
  "big.txt": await answer("big.txt"),
  "bin.dat": await answer("bin.dat"),
  ".lumencortex/backups/old.sql": await answer(".lumencortex/backups/old.sql"),
  ".lumencortex/mcp.json": await answer(".lumencortex/mcp.json"),
  "src": await answer("src"),
  "missing.txt": await answer("missing.txt"),
  "../outside.txt": await answer("../outside.txt"),
};
return {
  answers,
  focusInEditor: Boolean(document.activeElement?.closest(".code-view-host")),
  native: [{ action: "key", key: "p", modifiers: ["cmd"] }],
  pass: answers["big.txt"] === "too_large" && answers["bin.dat"] === "binary" && answers[".lumencortex/backups/old.sql"] === "refused"
    && answers[".lumencortex/mcp.json"] === "text"
    && answers.src === "not_regular" && answers["missing.txt"] === "not_found" && answers["../outside.txt"] === "refused",
};
