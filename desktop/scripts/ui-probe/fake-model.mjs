// Local OpenAI-compatible chat-completions server for UI probe runs. No network, no paid model:
// the reply is chosen by the last user message. "[slow]" streams ~40 chunks 250 ms apart; "[fail]"
// answers 400 after 3 s (a request error the client does not retry, so the run fails while the probe
// looks elsewhere); "[tool]" answers with one read_file call of README.md (after "[slow]"'s text when
// both are given), and the request after its result with the usual reply; anything else streams three
// chunks at once. Requests are logged, never their content.
import http from "node:http";
import { appendFileSync } from "node:fs";

export function startFakeModel({ logFile }) {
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
    const slow = text.includes("[slow]") && messages.at(-1)?.role !== "tool";
    const pieces = slow ? Array.from({ length: 40 }, (_, i) => `part ${i} `) : toolTurn ? [] : ["probe ", "reply ", "done."];
    for (const piece of pieces) {
      if (slow) await new Promise((resolve) => setTimeout(resolve, 250));
      if (res.destroyed) return;
      res.write(`data: ${JSON.stringify(chunk({ content: piece }))}\n\n`);
    }
    if (toolTurn) {
      const call = { index: 0, id: `call_probe_${Date.now()}`, type: "function", function: { name: "read_file", arguments: JSON.stringify({ path: "README.md" }) } };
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
      resolve({ port, close: () => new Promise((done) => server.close(() => done())) });
    });
  });
}
