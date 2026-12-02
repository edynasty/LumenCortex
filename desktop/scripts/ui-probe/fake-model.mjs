// Local OpenAI-compatible chat-completions server for UI probe runs. No network, no paid model:
// the reply is chosen by the last user message. "[slow]" streams ~40 chunks 250 ms apart; "[fail]"
// answers 400 after 3 s (a request error the client does not retry, so the run fails while the probe
// looks elsewhere); "[tool]" answers with one read_file call of README.md (after "[slow]"'s text when
// both are given), and the request after its result with the usual reply; "[call <tool> <json>]", one
// or more, answers each request after the last user message with the next call in order (the probe's
// way to have the Agent use a tool, e.g. debug_start), then the usual reply. "[hold]" before a call
// keeps that answer back until `release()` (the runner's `release` host action; at most 120 s; `close()`
// drops it unanswered), so the run stays alive between two calls. "$debug_id" and "$epoch" in a call's arguments are the `id` and
// `epoch` of the newest tool result that has them. "[code]" streams a reply with fenced code blocks in
// several languages (the packaged-app check of the Shiki highlighter, DT-03b gate 4). Anything else
// streams three chunks at once.
// Requests are logged, never their content.
import http from "node:http";
import { appendFileSync } from "node:fs";

// Grammars whose compiled patterns use lookbehind, Unicode properties and the RegExp `v` flag.
const CODE_REPLY = [
  "Here is the change:\n\n",
  "```tsx\nimport { useState } from \"react\";\n\nexport function Counter({ label }: { label: string }) {\n  const [count, setCount] = useState(0);\n  return <button onClick={() => setCount((n) => n + 1)}>{`${label}: ${count}`}</button>;\n}\n```\n\n",
  "```go\npackage main\n\nimport \"fmt\"\n\nfunc main() {\n\tnames := []string{\"ä\", \"日本\"}\n\tfor i, n := range names {\n\t\tfmt.Printf(\"%d %s\\n\", i, n)\n\t}\n}\n```\n\n",
  "```css\n.card:has(> img) { color: color-mix(in oklch, var(--fg) 80%, transparent); }\n```\n\n",
  "```python\nfrom dataclasses import dataclass\n\n@dataclass\nclass Point:\n    x: float = 0.0\n\n    def norm(self) -> float:\n        return abs(self.x)  # Ünïcode comment\n```\n\n",
  "```bash\nset -euo pipefail\nfor f in \"$@\"; do echo \"${f%.go}\"; done\n```\n",
];

export function startFakeModel({ logFile }) {
  // Releases not yet taken by a held answer, and the held answers waiting for one. A held answer ends
  // "released", "timed out" or, when the server closes, "closed" (nothing then outlives the run).
  let released = 0;
  const waiting = [];
  const hold = () => new Promise((resolve) => {
    if (released > 0) {
      released -= 1;
      resolve("released");
      return;
    }
    const timer = setTimeout(() => {
      waiting.splice(waiting.indexOf(take), 1);
      resolve("timed out");
    }, 120_000);
    const take = (how) => { clearTimeout(timer); resolve(how); };
    waiting.push(take);
  });
  const server = http.createServer(async (req, res) => {
    let body = "";
    for await (const chunk of req) body += chunk;
    if (req.method !== "POST" || !req.url.endsWith("/chat/completions")) {
      res.writeHead(404).end();
      return;
    }
    const request = JSON.parse(body || "{}");
    const messages = request.messages ?? [];
    const last = [...messages].reverse().find((m) => m.role === "user");
    const text = typeof last?.content === "string"
      ? last.content
      : (last?.content ?? []).map((part) => part.text ?? "").join("");
    appendFileSync(logFile, `${new Date().toISOString()} model=${request.model} messages=${messages.length} stream=${Boolean(request.stream)}\n`);
    if (text.includes("[fail]")) {
      await new Promise((resolve) => setTimeout(resolve, 3000));
      if (res.destroyed) return;
      res.writeHead(400, { "content-type": "application/json" });
      res.end(JSON.stringify({ error: { message: "probe failure", type: "invalid_request_error", code: "probe_fail" } }));
      return;
    }
    const id = `chatcmpl-probe-${Date.now()}`;
    const chunk = (delta, finish = null) => ({
      id, object: "chat.completion.chunk", created: Math.floor(Date.now() / 1000), model: request.model,
      choices: [{ index: 0, delta, finish_reason: finish }],
    });
    if (!request.stream) {
      res.writeHead(200, { "content-type": "application/json" });
      res.end(JSON.stringify({
        id, object: "chat.completion", created: Math.floor(Date.now() / 1000), model: request.model,
        choices: [{ index: 0, message: { role: "assistant", content: "probe reply" }, finish_reason: "stop" }],
        usage: { prompt_tokens: 1, completion_tokens: 2, total_tokens: 3 },
      }));
      return;
    }
    res.writeHead(200, { "content-type": "text/event-stream", "cache-control": "no-cache" });
    res.write(`data: ${JSON.stringify(chunk({ role: "assistant", content: "" }))}\n\n`);
    // A tool result after the last user message means the call was made: this request gets the reply.
    const toolTurn = text.includes("[tool]") && messages.at(-1)?.role !== "tool";
    const userAt = messages.lastIndexOf(last);
    const results = messages.slice(userAt + 1).filter((m) => m.role === "tool");
    const calls = [...text.matchAll(/(\[hold\]\s*)?\[call ([a-z_]+) (\{.*?\})\]/gs)];
    const named = calls[results.length] ?? null;
    const slow = text.includes("[slow]") && messages.at(-1)?.role !== "tool";
    const pieces = slow ? Array.from({ length: 40 }, (_, i) => `part ${i} `)
      : toolTurn || named ? []
      : text.includes("[code]") ? CODE_REPLY
      : ["probe ", "reply ", "done."];
    if (named?.[1]) {
      // SSE comments keep the client's idle timer from ending the attempt; its whole-request cap
      // (timeoutSeconds, 30 s in the probe config) still applies, so a probe releases well before.
      const ping = setInterval(() => { if (!res.destroyed) res.write(": held\n\n"); }, 5000);
      const how = await hold();
      clearInterval(ping);
      appendFileSync(logFile, `${new Date().toISOString()} hold ${how} before ${named[2]}\n`);
      if (how === "closed") res.destroy();
      if (res.destroyed) return;
    }
    for (const piece of pieces) {
      if (slow) await new Promise((resolve) => setTimeout(resolve, 250));
      if (res.destroyed) return;
      res.write(`data: ${JSON.stringify(chunk({ content: piece }))}\n\n`);
    }
    if (toolTurn || named) {
      let fn = { name: "read_file", arguments: JSON.stringify({ path: "README.md" }) };
      if (named) {
        const newest = results.map((m) => { try { return JSON.parse(typeof m.content === "string" ? m.content : ""); } catch { return null; } })
          .reverse().find((value) => value && typeof value.id === "string" && Number.isInteger(value.epoch));
        const args = named[3].replaceAll('"$debug_id"', JSON.stringify(newest?.id ?? "")).replaceAll('"$epoch"', String(newest?.epoch ?? 0));
        fn = { name: named[2], arguments: args };
      }
      const call = { index: 0, id: `call_probe_${Date.now()}`, type: "function", function: fn };
      res.write(`data: ${JSON.stringify(chunk({ tool_calls: [call] }))}\n\n`);
      res.write(`data: ${JSON.stringify(chunk({}, "tool_calls"))}\n\n`);
      res.end("data: [DONE]\n\n");
      return;
    }
    res.write(`data: ${JSON.stringify(chunk({}, "stop"))}\n\n`);
    res.end("data: [DONE]\n\n");
  });
  return new Promise((resolve) => {
    server.listen(0, "127.0.0.1", () => {
      const { port } = server.address();
      resolve({
        port,
        // Held answers end unanswered with the server: their timers and connections never outlive it.
        close: () => new Promise((done) => {
          for (const take of waiting.splice(0)) take("closed");
          server.close(() => done());
          server.closeAllConnections();
        }),
        // Lets one held answer go (now, or the next one to be held).
        release: () => {
          const take = waiting.shift();
          if (take) take("released");
          else released += 1;
          return Boolean(take);
        },
      });
    });
  });
}
