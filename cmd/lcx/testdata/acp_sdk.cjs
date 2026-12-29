'use strict';

const assert = require('node:assert/strict');
const { spawn } = require('node:child_process');
const { once } = require('node:events');
const { createRequire } = require('node:module');
const path = require('node:path');
const { Readable, Writable } = require('node:stream');

const {
  LCX_SDK_ROOT: root, LCX_SDK_BIN: bin, LCX_SDK_WORKSPACE: cwd,
  LCX_SDK_ACK: ackURL, LCX_SDK_THOUGHT: thought, LCX_SDK_PNG: png,
  LCX_SDK_PASEO_URL: paseoURL, LCX_SDK_ROUTING: routing,
  LCX_SDK_MAINTENANCE: maintenance, LCX_SDK_FAST: fastMode,
  ELECTRON_RUN_AS_NODE, ...env
} = process.env;
const paseo = createRequire(root + '/node_modules/@getpaseo/cli/dist/index.js');
const name = '@agentclientprotocol/sdk';
let entry;
try {
  entry = paseo.resolve(name);
} catch (err) {
  if (err.code === 'MODULE_NOT_FOUND') process.exit(77);
  throw err;
}
const sdk = paseo(name);
const builtinCommands = ['fast', 'debug', 'review', 'compact', 'space'];
// SDK 0.17.1 validates inbound requests and notifications, but returns raw
// JSON-RPC results. Apply its own response schemas on that side, too.
const schema = paseo(path.join(path.dirname(entry), 'schema/zod.gen.js'));

function checkTier({ configOptions }, model, expected) {
  assert(!configOptions.some(option => option.id === 'source'));
  assert.equal(configOptions.find(option => option.id === 'model').currentValue, model);
  const tier = configOptions.find(option => option.id === 'service_tier');
  assert.equal(tier.type, 'select');
  assert.equal(tier.category, 'model_config');
  assert.equal(tier.currentValue, expected);
  const choices = model.startsWith('messages/')
    ? ['none', 'priority']
    : ['auto', 'default', 'flex', 'scale', 'priority', 'ultrafast', 'none'];
  assert.deepEqual(tier.options.map(option => option.value).sort(), choices.sort());
}

async function exercise(child) {
  const updates = [];
  const permissions = [];
  const chunks = kind => updates.filter(u => u.sessionUpdate === kind).map(u => u.content.text).join('');
  let acknowledged = false;
  const title = maintenance && Promise.withResolvers();
  const client = new sdk.ClientSideConnection(() => ({
    async sessionUpdate({ sessionId, update }) {
      updates.push(update);
      if (title && update.sessionUpdate === 'session_info_update' && update.title === 'SDK archive audit') {
        title.resolve({ sessionId, update });
      }
      if (!acknowledged && chunks('agent_thought_chunk') === thought && chunks('agent_message_chunk') === 'Checking') {
        acknowledged = true;
        await fetch(ackURL, { method: 'POST' });
      }
    },
    async requestPermission(request) {
      permissions.push(request);
      assert.equal(request.toolCall.kind, 'execute');
      assert.equal(request.toolCall.rawInput.command, 'cat sdk-proof.txt');
      return { outcome: { outcome: 'selected', optionId: 'allow-once' } };
    },
  }), sdk.ndJsonStream(Writable.toWeb(child.stdin), Readable.toWeb(child.stdout)));

  const init = schema.zInitializeResponse.parse(await client.initialize({ protocolVersion: 1, clientCapabilities: {} }));
  assert.equal(init.protocolVersion, 1);
  assert.equal(init.agentCapabilities.mcpCapabilities.http, true);
  assert.equal(init.agentCapabilities.mcpCapabilities.sse, true);
  if (!routing) assert.equal(init.agentCapabilities.promptCapabilities.image, true);
  const session = schema.zNewSessionResponse.parse(await client.newSession({ cwd, mcpServers: [] }));
  const { sessionId } = session;
  assert.equal(session.modes.currentModeId, 'workspace');
  async function select(configId, value) {
    return schema.zSetSessionConfigOptionResponse.parse(
      await client.setSessionConfigOption({ sessionId, configId, value }));
  }

  async function prompt(text, ...extra) {
    updates.length = 0;
    const result = await client.prompt({ sessionId, prompt: [{ type: 'text', text }, ...extra] });
    const response = schema.zPromptResponse.parse(result);
    assert.equal(response.stopReason, 'end_turn');
    return response.usage;
  }
  if (maintenance) {
    await prompt('Check the archive.');
    assert.equal(chunks('agent_message_chunk'), 'Archive ready.');
    assert.equal(chunks('agent_thought_chunk'), `Public SDK ${thought}summary.`);
    assert(!JSON.stringify(updates).includes(`enc-${thought}`));
    assert(updates.some(u => u.sessionUpdate === 'session_info_update' && u.title === 'Check the archive.'));
    assert.equal((await fetch(ackURL, { method: 'POST' })).status, 204);
    const generated = await title.promise;
    assert.equal(generated.sessionId, sessionId);
    assert(Number.isFinite(Date.parse(generated.update.updatedAt)));

    async function replay() {
      updates.length = 0;
      schema.zLoadSessionResponse.parse(await client.loadSession({ sessionId, cwd, mcpServers: [] }));
      assert.equal(chunks('agent_thought_chunk'), 'Public SDK summary.');
      assert(!JSON.stringify(updates).includes(thought));
      assert(chunks('agent_message_chunk').startsWith('Archive ready.'));
    }
    async function compact(command, expected) {
      assert.equal(await prompt(`/compact ${command}`), undefined);
      const report = chunks('agent_message_chunk');
      const [, before, after] = report.match(/\((\d+) -> (\d+) tokens of \d+\)/);
      if (expected === 'unsupported') {
        assert.match(report, /Remote compaction is not supported\. No changes made\./);
        assert.equal(after, before);
      } else {
        assert(report.includes(`Method: ${expected}.`), report);
        assert(Number(before) > Number(after), report);
      }
      assert.equal(updates.find(u => u.sessionUpdate === 'usage_update').used, Number(after));
      assert.equal(chunks('agent_thought_chunk'), '');
    }
    await replay();
    await select('model', 'local/main');
    const passage = ' ordinary archive passage.'.repeat(520);
    await prompt('Summary source.' + passage);
    assert(updates.some(u => u.sessionUpdate === 'tool_call_update' && u.toolCallId === 'archive_read' && u.status === 'completed'));
    // Keep the receipt outside the 512-token suffix even after it shrinks to metadata.
    await prompt('Additional finding.' + passage);
    await compact('shake', 'shake');
    await prompt('Latest checkpoint.');
    await compact('summary focus on API changes', 'summary');
    await prompt('Remote source.' + passage);
    await prompt('Remote checkpoint.');
    await compact('remote', 'unsupported');
    await prompt('Trim source.' + passage);
    await prompt('Trim checkpoint.');
    await compact('trim', 'trim');
    await prompt('Verify the suffix.');
    assert.equal(chunks('agent_message_chunk'), 'Noted.');
    await replay();
    assert(chunks('user_message_chunk').includes('Summary source.'));
    await client.unstable_closeSession({ sessionId });
    return;
  }
  const changed = () => updates.find(u => u.sessionUpdate === 'config_option_update');
  if (routing) {
    checkTier(session, 'local/first', 'none');
    assert.equal(session.configOptions.find(o => o.id === 'thought_level').currentValue, 'low');
    assert.equal(await prompt('/fast on'), undefined);
    checkTier(changed(), 'local/first', 'priority');
    await prompt('Check the file.');
    assert.equal(chunks('agent_message_chunk'), 'Routed.');
    assert(updates.some(u => u.sessionUpdate === 'tool_call_update' && u.toolCallId === 'route_read' && u.status === 'completed'));
    const backup = await select('model', 'local/second');
    assert.equal(backup.configOptions.find(o => o.id === 'thought_level').currentValue, 'high');
    await prompt('Follow up.');
    assert.equal(chunks('agent_message_chunk'), 'Routed.');
    await client.unstable_closeSession({ sessionId });
    return;
  }
  checkTier(session, 'local/red', 'none');
  checkTier(await select('model', 'local/blue'), 'local/blue', 'none');
  checkTier(await select('service_tier', 'default'), 'local/blue', 'default');
  const commands = updates.find(u => u.sessionUpdate === 'available_commands_update').availableCommands;
  assert.deepEqual(commands.map(c => c.name), builtinCommands);
  assert.equal(commands[0].input.hint, '[on|off|flex|default|status]');
  assert.equal(commands[3].input.hint, '[shake|summary|remote|trim] [focus]');
  assert.equal(commands[4].input.hint, '[status|<tokens>|auto|reset]');
  assert.equal(await prompt('/space 272k'), undefined);
  assert.equal(await prompt('/space status'), undefined);
  assert.match(chunks('agent_message_chunk'), /Space: 272000 tokens/);
  assert.equal(await prompt('/space auto'), undefined);
  assert.match(chunks('agent_message_chunk'), /Space: auto/);
  const windows = () => updates.filter(u => u.sessionUpdate === 'usage_update');
  function checkWindow(update, used, microUSD) {
    assert.equal(update.used, used);
    if (microUSD === null) {
      assert.equal(update.cost, undefined, 'unpriced tier reported an exact cumulative cost');
      return;
    }
    assert.equal(update.cost.currency, 'USD');
    assert(Math.abs(update.cost.amount * 1e6 - microUSD) < 1e-7, JSON.stringify(update.cost));
  }
  const first = await prompt('Check this image and the file.', { type: 'image', mimeType: 'image/png', data: png });
  assert.deepEqual(schema.zUsage.parse(first), {
    inputTokens: 300, outputTokens: 30, totalTokens: 330, cachedReadTokens: 130, thoughtTokens: 11,
  });
  assert.equal(windows().length, 2);
  const info = updates.find(u => u.sessionUpdate === 'session_info_update');
  assert(info.title.includes('Check this image'));
  assert(Number.isFinite(Date.parse(info.updatedAt)));
  checkWindow(windows()[0], 100, 230);
  checkWindow(windows()[1], 200, 710);
  assert(acknowledged);
  assert.equal(chunks('agent_thought_chunk'), thought);
  assert.equal(chunks('agent_message_chunk'), 'Checking.Verified.');
  assert.equal(permissions.length, 1);
  assert.equal(permissions[0].sessionId, sessionId);
  assert.deepEqual(Object.fromEntries(permissions[0].options.map(o => [o.optionId, o.kind])), {
    'allow-once': 'allow_once', 'allow-always': 'allow_always', 'reject-once': 'reject_once',
  });
  assert(updates.some(u => u.sessionUpdate === 'tool_call_update' && u.toolCallId === 'sdk_bash' && u.status === 'completed'));

  checkTier(await select('model', 'local/red'), 'local/red', 'default');
  assert.equal(await prompt('/fast off'), undefined);
  checkTier(changed(), 'local/red', 'none');
  assert.deepEqual(await prompt('Continue here.'), {
    inputTokens: 300, outputTokens: 17, totalTokens: 317, cachedReadTokens: 0, thoughtTokens: 0,
  });
  checkWindow(windows().at(-1), 300, 2046);
  assert.equal(chunks('agent_message_chunk'), 'Switched.');
  assert.equal(chunks('agent_thought_chunk'), '');

  updates.length = 0;
  schema.zLoadSessionResponse.parse(await client.loadSession({ sessionId, cwd, mcpServers: [] }));
  assert.equal(chunks('agent_message_chunk'), 'Checking.Verified.Switched.');
  assert(!updates.some(u => u.sessionUpdate === 'agent_thought_chunk'));
  assert(!JSON.stringify(updates).includes(thought));

  assert.equal(await prompt('/fast flex'), undefined);
  checkTier(changed(), 'local/red', 'flex');
  checkTier(await select('model', 'messages/cache'), 'messages/cache', 'none');
  await assert.rejects(select('service_tier', 'flex'), err => err.code === -32602);
  const fast = fastMode === 'true';
  if (fast) {
    assert.equal(await prompt('/fast on'), undefined);
    checkTier(changed(), 'messages/cache', 'priority');
  }
  assert.deepEqual(await prompt('Archive this passage. ' + 'ordinary context words. '.repeat(3200)), {
    inputTokens: 26500, outputTokens: 17, totalTokens: 26517, cachedReadTokens: 1000, cachedWriteTokens: 500,
  });
  checkWindow(windows().at(-1), 26500, fast ? null : 55131);
  assert.deepEqual(await prompt('Keep this turn.'), {
    inputTokens: 28500, outputTokens: 6, totalTokens: 28506, cachedReadTokens: 26500, cachedWriteTokens: 0,
  });
  const before = windows().at(-1);
  checkWindow(before, 28500, fast ? null : 85661);
  assert.equal(await prompt('/compact'), undefined);
  assert.match(chunks('agent_message_chunk'), /\d(?:\.\d+)?%.*\d(?:\.\d+)?%/);
  const after = windows().at(-1);
  assert.equal(after.size, 64000);
  assert(after.used > 0 && after.used < before.used, `compact: ${before.used} -> ${after.used}`);
  assert.deepEqual(after.cost, before.cost);

  const native = await select('model', 'native/coder');
  checkTier(native, 'native/coder', fast ? 'priority' : 'none');
  if (fast) checkTier(await select('service_tier', 'flex'), 'native/coder', 'flex');
  assert.equal(windows().at(-1).size, 128000);
  assert.deepEqual(native.configOptions.find(o => o.id === 'thought_level').options.map(o => o.value),
    ['auto', 'minimal', 'low', 'medium', 'high', 'xhigh', 'max']);
  await select('thought_level', 'xhigh');
  assert.deepEqual(await prompt('Read it again.', {type: 'image', mimeType: 'image/png', data: png}), {
    inputTokens: 2200, outputTokens: 84, totalTokens: 2284, cachedReadTokens: 2000, thoughtTokens: 60,
  });
  assert.equal(chunks('agent_thought_chunk'), thought);
  assert.equal(chunks('agent_message_chunk'), 'Confirmed.');
  assert.equal(windows().length, 2);
  checkWindow(windows().at(-1), 1100, fast ? null : 88481);
  assert(updates.some(u => u.sessionUpdate === 'tool_call_update' && u.toolCallId === 'call_sdk' && u.status === 'completed'));
  assert.deepEqual(await prompt('Check isolation.'), {
    inputTokens: 1100, outputTokens: 42, totalTokens: 1142, cachedReadTokens: 1000, thoughtTokens: 30,
  });
  assert.equal(chunks('agent_thought_chunk'), '');
  assert.equal(chunks('agent_message_chunk'), 'Confirmed.');
  updates.length = 0;
  schema.zLoadSessionResponse.parse(await client.loadSession({ sessionId, cwd, mcpServers: [] }));
  assert(!JSON.stringify(updates).includes(thought));
  assert(!updates.some(u => u.sessionUpdate === 'agent_thought_chunk'));
  assert(chunks('agent_message_chunk').endsWith('Confirmed.Confirmed.'));
  await client.unstable_closeSession({ sessionId });
}

async function exerciseSkillsAndMCP(child) {
  const stream = sdk.ndJsonStream(Writable.toWeb(child.stdin), Readable.toWeb(child.stdout));
  // Requests and notifications are dispatched independently by the SDK. Check
  // ordering on the wire, not by racing their promise continuations.
  const order = [];
  stream.readable = stream.readable.pipeThrough(new TransformStream({
    transform(frame, controller) {
      if ('result' in frame) order.push('response');
      if (frame.params?.update?.sessionUpdate === 'available_commands_update') order.push('menu');
      controller.enqueue(frame);
    },
  }));
  let menu;
  const permissions = [];
  const results = new Map();
  const client = new sdk.ClientSideConnection(() => ({
    async sessionUpdate({ sessionId, update }) {
      if (update.sessionUpdate === 'tool_call_update' && update.status === 'completed') {
        results.set(update.toolCallId, update.rawOutput);
      }
      if (update.sessionUpdate === 'available_commands_update') {
        menu.resolve({ sessionId, names: update.availableCommands.map(c => c.name) });
      }
    },
    async requestPermission(request) {
      permissions.push(request);
      const kind = permissions.length === 1 ? 'allow_always' : 'reject_once';
      const { optionId } = request.options.find(option => option.kind === kind);
      return { outcome: { outcome: 'selected', optionId } };
    },
  }), stream);
  schema.zInitializeResponse.parse(await client.initialize({ protocolVersion: 1, clientCapabilities: {} }));
  const mcpServers = [{ type: 'http', name: 'paseo', url: paseoURL, headers: [{ name: 'X-SDK-Binding', value: 'client-only' }] }];
  async function bind(request, responseSchema, sessionId) {
    order.length = 0;
    menu = Promise.withResolvers();
    const response = responseSchema.parse(await request());
    const received = await menu.promise;
    assert.deepEqual(order, ['response', 'menu']);
    assert.equal(received.sessionId, sessionId ?? response.sessionId);
    assert.deepEqual(received.names.slice(0, builtinCommands.length), builtinCommands);
    assert.deepEqual(received.names.slice(builtinCommands.length).sort(), ['sdk-claude', 'sdk-explicit', 'sdk-global', 'sdk-omp', 'sdk-project']);
    return response;
  }
  async function prompt(sessionId, text, ...extra) {
    const result = await client.prompt({ sessionId, prompt: [{ type: 'text', text }, ...extra] });
    assert.equal(schema.zPromptResponse.parse(result).stopReason, 'end_turn');
  }
  const { sessionId } = await bind(() => client.newSession({ cwd, mcpServers }), schema.zNewSessionResponse);
  assert.equal(permissions.length, 0);
  await prompt(sessionId, '/sdk-omp 检查页面布局', { type: 'image', mimeType: 'image/png', data: png });
  assert.equal(permissions.length, 1);
  await prompt(sessionId, 'Inspect both again.');
  assert.equal(permissions.length, 1);

  // A second session must not inherit the approved client's catalog, even
  // though it shares the first session's workspace and Engine.
  const other = await bind(() => client.newSession({ cwd, mcpServers: [] }), schema.zNewSessionResponse);
  await prompt(other.sessionId, 'Inspect with global tools only.');
  assert.equal(permissions.length, 1);
  await client.unstable_closeSession({ sessionId: other.sessionId });

  await bind(() => client.loadSession({ sessionId, cwd, mcpServers }), schema.zLoadSessionResponse, sessionId);
  await prompt(sessionId, 'Inspect after a fresh binding.');
  assert.equal(permissions.length, 2);
  for (const request of permissions) {
    assert.equal(request.sessionId, sessionId);
    assert.equal(request.toolCall.rawInput.origin, paseoURL);
  }
  await bind(() => client.unstable_resumeSession({ sessionId, cwd, mcpServers: [] }), schema.zResumeSessionResponse, sessionId);

  results.clear();
  await prompt(sessionId, '/sdk-explicit Delegate the check.');
  assert.deepEqual([...results.keys()], ['explicit_skill', 'delegate', 'child_wait']);
  assert.match(results.get('child_wait'), /SDK child evidence\./);
  results.clear();
  await prompt(sessionId, 'Use a working notebook, then extend and cancel the long command.');
  assert.deepEqual([...results.keys()], ['describe', 'create', 'read', 'soft_bash', 'extend', 'cancel', 'wait']);
  assert.match(results.get('read'), /SDK notebook evidence\./);
  const receipt = id => JSON.parse(results.get(id));
  const job = receipt('soft_bash');
  assert(job.jobId);
  assert.equal(job.mode, 'background');
  assert.equal(job.backgrounded, true);
  assert.equal(job.state, 'running');
  assert(job.durationNanos >= 1e9, 'foreground command returned before its soft timeout');
  assert.match(job.stdout.head, /sdk-lease-output/);
  const extended = receipt('extend');
  assert.equal(extended.jobId, job.jobId);
  assert.equal(extended.state, 'running');
  assert.equal(Date.parse(extended.leaseExpiresAt) - Date.parse(job.leaseExpiresAt), 7000);
  const cancelled = receipt('cancel');
  assert.equal(cancelled.jobId, job.jobId);
  assert.equal(cancelled.cancelled, true);
  const waited = receipt('wait');
  assert.equal(waited.timedOut, false);
  assert.equal(waited.finished, job.jobId);
  assert.equal(waited.state, 'cancelled');
  assert.match(waited.stdout.head, /sdk-lease-output/);
  assert.equal(permissions.length, 2);
  await client.unstable_closeSession({ sessionId });
}

async function main() {
  const child = spawn(bin, ['acp'], {
    env: { ...env, LCX_TEST_RUN_MAIN: '1', LCX_ACP_DEFAULT_MODE: paseoURL ? 'full' : 'workspace', LCX_DISABLE_RETRIES: 'true' },
    stdio: ['pipe', 'pipe', 'inherit'],
  });
  const closed = once(child, 'close');
  const timer = setTimeout(() => {
    console.error('Paseo SDK exchange timed out');
    child.kill('SIGKILL');
    process.exitCode = 1;
  }, 18000);
  try {
    const scenario = paseoURL ? exerciseSkillsAndMCP : exercise;
    await Promise.race([scenario(child), closed.then(([code, signal]) => {
      throw new Error(`ACP exited during the exchange: ${code} ${signal}`);
    })]);
    child.stdin.end();
    const [code, signal] = await closed;
    assert.equal(code, 0, `ACP exit: ${code} ${signal}`);
  } finally {
    clearTimeout(timer);
    if (child.exitCode === null && child.signalCode === null) child.kill('SIGKILL');
    await closed;
  }
}

main().catch(err => {
  console.error(err);
  process.exitCode = 1;
});
