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
// SDK 0.17.1 validates inbound requests and notifications, but returns raw
// JSON-RPC results. Apply its own response schemas on that side, too.
const schema = paseo(path.join(path.dirname(entry), 'schema/zod.gen.js'));

function checkSource({ configOptions }, expected) {
  const source = configOptions.find(option => option.id === 'source');
  assert.equal(source.type, 'select');
  assert.equal(source.currentValue, expected);
  for (const id of ['red', 'blue']) assert(source.options.some(option => option.value === id));
  assert.equal(configOptions.find(option => option.id === 'model').currentValue, 'local/' + expected);
}

async function exercise(child) {
  const updates = [];
  const permissions = [];
  const chunks = kind => updates.filter(u => u.sessionUpdate === kind).map(u => u.content.text).join('');
  let acknowledged = false;
  const client = new sdk.ClientSideConnection(() => ({
    async sessionUpdate({ update }) {
      updates.push(update);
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
  assert.equal(init.agentCapabilities.promptCapabilities.image, true);
  const session = schema.zNewSessionResponse.parse(await client.newSession({ cwd, mcpServers: [] }));
  const { sessionId } = session;
  assert.equal(session.modes.currentModeId, 'workspace');
  checkSource(session, 'red');
  const selected = await client.setSessionConfigOption({ sessionId, configId: 'source', value: 'blue' });
  checkSource(schema.zSetSessionConfigOptionResponse.parse(selected), 'blue');
  const commands = updates.find(u => u.sessionUpdate === 'available_commands_update').availableCommands;
  for (const name of ['source', 'debug', 'review']) assert(commands.some(c => c.name === name), name);

  async function prompt(text, ...extra) {
    updates.length = 0;
    const result = await client.prompt({ sessionId, prompt: [{ type: 'text', text }, ...extra] });
    assert.equal(schema.zPromptResponse.parse(result).stopReason, 'end_turn');
  }
  await prompt('Check this image and the file.', { type: 'image', mimeType: 'image/png', data: png });
  assert(acknowledged);
  assert.equal(chunks('agent_thought_chunk'), thought);
  assert.equal(chunks('agent_message_chunk'), 'Checking.Verified.');
  assert.equal(permissions.length, 1);
  assert.equal(permissions[0].sessionId, sessionId);
  assert.deepEqual(Object.fromEntries(permissions[0].options.map(o => [o.optionId, o.kind])), {
    'allow-once': 'allow_once', 'allow-always': 'allow_always', 'reject-once': 'reject_once',
  });
  assert(updates.some(u => u.sessionUpdate === 'tool_call_update' && u.toolCallId === 'sdk_bash' && u.status === 'completed'));

  await prompt('/source red');
  checkSource(updates.find(u => u.sessionUpdate === 'config_option_update'), 'red');
  await prompt('Continue here.');
  assert.equal(chunks('agent_message_chunk'), 'Switched.');
  assert.equal(chunks('agent_thought_chunk'), '');

  updates.length = 0;
  schema.zLoadSessionResponse.parse(await client.loadSession({ sessionId, cwd, mcpServers: [] }));
  assert.equal(chunks('agent_message_chunk'), 'Checking.Verified.Switched.');
  assert(!updates.some(u => u.sessionUpdate === 'agent_thought_chunk'));
  assert(!JSON.stringify(updates).includes(thought));
  await client.unstable_closeSession({ sessionId });
}

async function main() {
  const child = spawn(bin, ['acp'], {
    env: { ...env, LCX_TEST_RUN_MAIN: '1', LCX_ACP_DEFAULT_MODE: 'workspace', LCX_DISABLE_RETRIES: 'true' },
    stdio: ['pipe', 'pipe', 'inherit'],
  });
  const closed = once(child, 'close');
  const timer = setTimeout(() => {
    console.error('Paseo SDK exchange timed out');
    child.kill('SIGKILL');
    process.exitCode = 1;
  }, 18000);
  try {
    await Promise.race([exercise(child), closed.then(([code, signal]) => {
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
