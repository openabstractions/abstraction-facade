import '../../../../abstraction-identity/javascript/test/runtime-isolation.mjs';
import assert from 'node:assert/strict';
import {PassThrough} from 'node:stream';
import nodeTest from 'node:test';
import {createRequire} from 'node:module';
import {createAppModel as createNativeAppModel, McpSession, serveOwnedFrames} from '../index.mjs';
import * as native from '../../js/abstraction/facade/applications/index.mjs';
import * as registration from '../../js/abstraction/facade/registration/index.mjs';
import {fromJson, toJson, newInvocation, newCommandResult} from '../../js/abstraction/facade/appmodel/index.mjs';
import {framesFrom, writeFrameTo} from '../../../../abstraction-identity/javascript/stream.js';
const component=process.env.OA_APPMODEL_TEST_ADDON?createRequire(import.meta.url)(process.env.OA_APPMODEL_TEST_ADDON):null;
const test=(name,options,body)=>typeof options==='function'?nodeTest(name,{skip:!component},options):nodeTest(name,{...options,skip:!component},body);
const createAppModel=options=>createNativeAppModel({...options,native:options.native??component});

const activationConfig = (handler) => ({application: 'panel-host', verbs: [{...registration.newActivationVerb(), name: 'open', class: 'reveal', inputSchema: '{"type":"object","required":["page"],"properties":{"page":{"type":"string"}},"additionalProperties":false}'}], handlers: {open: handler}});

test('native activation uses canonical host result and original payload on every revision', {timeout: 10000}, async () => {
  const raw = new TextEncoder().encode('{\n\r\t"page":"credentials <>& 雪🙂\\u2028"}');
  for (const version of ['2024-11-05', '2025-03-26', '2025-06-18', '2025-11-25', '2026-07-28']) {
    const app = createAppModel({instance: 'directory-handle'}), seen = [];
    const answer = {...native.newHostActivationResult(), outcome: 'applied', reason: ''};
    const d = driver(app, undefined, activationConfig((payload) => { seen.push(payload); return answer; }));
    const meta = version === '2026-07-28' ? { _meta: {'io.modelcontextprotocol/protocolVersion': version, 'io.modelcontextprotocol/clientCapabilities': {}}} : {};
    try {
      await d.send('tools/list', meta);
      assert.equal((await d.take()).result.tools.at(-1).name, 'open');
      const prefix = ENC.encode('{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"open","arguments":');
      const tail = ENC.encode(Object.keys(meta).length ? `,"_meta":${JSON.stringify(meta._meta)}}}` : '}}');
      const body = new Uint8Array(prefix.length + raw.length + tail.length);
      body.set(prefix); body.set(raw, prefix.length); body.set(tail, prefix.length + raw.length);
      await writeFrameTo((part) => write(d.input, part), body);
      const reply = await d.take(), canonical = DEC.decode(native.toJson('HostActivationResult', answer));
      assert.deepEqual(seen, [raw]);
      assert.deepEqual(reply.result.content, [{type: 'text', text: canonical}]);
      assert.deepEqual(native.fromJson('HostActivationResult', ENC.encode(reply.result.content[0].text)), answer);
      assert.equal(reply.result.isError, false);
      assert.equal(Object.hasOwn(reply.result.structuredContent, 'revision'), false);
    } finally { await d.end(); }
    assert.equal(d.error, null);
    assert.equal(app.closed, false);
  }
});

test('activation catalogue, schema and generated syntax refuse before handler', async () => {
  const app = createAppModel({instance: 'i'}), seen = [];
  const session = new McpSession(app, {name: 'host', activation: activationConfig((raw) => { seen.push(raw); })}, () => {});
  for (const raw of ['{"page":"x","page":"y"}', '{"page":1}', '[]', '{"page":"x","extra":true}']) {
    const reply = await session.receive(ENC.encode(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"open","arguments":${raw}}}`));
    assert.equal(reply.error.code, -32602);
  }
  assert.deepEqual(seen, []);
  session.close();
  for (const outcome of ['refused', 'unavailable']) {
    const answer = {...native.newHostActivationResult(), outcome, reason: 'owning UI refused'};
    const s = new McpSession(app, {name: 'host', activation: activationConfig(() => answer)}, () => {});
    const reply = await s.receive(ENC.encode('{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"open","arguments":{"page":"x"}}}'));
    assert.equal(reply.result.isError, true);
    assert.equal(reply.result.content[0].text, DEC.decode(native.toJson('HostActivationResult', answer)));
    s.close();
  }
  for (const name of ['app_read', 'Open', 'a.b']) {
    const config = activationConfig(() => {});
    config.verbs[0].name = name; config.handlers = {[name]: raw => {seen.push(raw);}};
    assert.throws(() => new McpSession(app, {name: 'host', activation: config}, () => {}), error => error.word === 'activation');
  }
  assert.deepEqual(seen, []);
  const extra = activationConfig(() => {}); extra.handlers.undeclared = () => {};
  assert.throws(() => new McpSession(app, {name: 'host', activation: extra}, () => {}), /differ from declarations/);
  const bad = new McpSession(app, {name: 'host', activation: activationConfig(() => ({...native.newHostActivationResult(), outcome: 'applied', reason: 'unfinished'}))}, () => {});
  const reply = await bad.receive(ENC.encode('{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"open","arguments":{"page":"credentials"}}}'));
  assert.equal(reply.error.code, -32603);
  bad.close();
});

const ENC = new TextEncoder(), DEC = new TextDecoder();
const write = (stream, part) => new Promise((resolve, reject) => stream.write(part, (error) => error ? reject(error) : resolve(part.length)));

function driver(app, rawWrite, activation) {
  const input = new PassThrough(), output = new PassThrough();
  const d = {retired: 0, writes: 0, error: null};
  d.done = serveOwnedFrames(app, {
    name: 'fixture', frames: framesFrom(input), activation,
    writeFrame: (body) => { d.writes++; return writeFrameTo(rawWrite ?? ((part) => write(output, part)), body); },
    retire: () => { d.retired++; input.destroy(); output.end(); },
  }).catch((error) => { d.error = error; });
  const replies = framesFrom(output)[Symbol.asyncIterator]();
  d.send = (method, params = {}, id = 1) => writeFrameTo((part) => write(input, part), ENC.encode(JSON.stringify({jsonrpc: '2.0', id, method, params})));
  d.call = (raw, meta) => {
    const tail = meta ? `,"_meta":${JSON.stringify(meta)}}}` : '}}';
    const body = Buffer.concat([Buffer.from('{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"fixture.command","arguments":'), raw, Buffer.from(tail)]);
    return writeFrameTo((part) => write(input, part), body);
  };
  d.take = async () => {
    const next = await replies.next();
    assert.equal(next.done, false);
    d.lastRaw = next.value;
    return JSON.parse(DEC.decode(next.value));
  };
  d.end = async () => { input.end(); await d.done; };
  d.input = input;
  return d;
}

test('private carrier preserves opaque arguments/canonical text and all MCP revisions', {timeout: 10000}, async () => {
  const opaque = ENC.encode('{\n\r\t"text":"<>& 雪🙂\u2028","escape":"\\\\\\\"","n":9007199254740993}');
  for (const version of ['2024-11-05', '2025-03-26', '2025-06-18', '2025-11-25', '2026-07-28']) {
    const app = createAppModel({instance: 'i1'}), seen = [];
    app.kind({name: 'fixture'});
    const context=app.context({context:'board',read:()=>({entities:[],collections:[]})});
    app.command({name: 'fixture.command', class: 'spend', apply: (args,info) => {seen.push(info.argumentsRaw);return {effects:{text:'<>& 雪🙂'}};}});
    const answer = {kind: 'CommandResult', value: {...newCommandResult(), outcome: 'applied', revision:context.revision, effects: ENC.encode('{"text":"<>& 雪🙂"}')}};
    const d = driver(app), modern = version === '2026-07-28';
    const meta = {'io.modelcontextprotocol/protocolVersion': version, 'io.modelcontextprotocol/clientCapabilities': {}};
    try {
      if (modern) {
        await d.send('server/discover', {_meta: meta});
        assert.ok((await d.take()).result.supportedVersions.includes(version));
        await d.send('subscriptions/listen', {_meta: meta, notifications: {toolsListChanged: true}}, 'listen');
        assert.equal((await d.take()).method, 'notifications/subscriptions/acknowledged');
      } else {
        await d.send('initialize', {protocolVersion: version});
        assert.equal((await d.take()).result.protocolVersion, version);
      }
      const invocation = {...newInvocation(), context:context.ref, arguments: opaque,
        mode: 'apply', expectedRevision:context.revision, idempotencyKey: 'original-key'};
      await d.call(toJson('Invocation', invocation), modern ? meta : undefined);
      const result = (await d.take()).result;
      assert.equal(result.content[0].text, DEC.decode(toJson(answer.kind, answer.value)));
      assert.deepEqual(JSON.parse(DEC.decode(fromJson('CommandResult', ENC.encode(result.content[0].text)).effects)), {text:'<>& 雪🙂'});
      assert.deepEqual(seen.map((value) => Buffer.from(value)), [Buffer.from(opaque)]);
      if (modern) assert.equal(result.resultType, 'complete');
      app.kind({name: 'layer'});
      assert.equal((await d.take()).method, 'notifications/tools/list_changed');
    } finally { await d.end(); }
    assert.equal(d.error, null);
    assert.equal(d.retired, 1);
    assert.equal(app.closed, false);
    const writes = d.writes;
    app.kind({name: 'after'});
    await Promise.resolve();
    assert.equal(d.writes, writes, 'retired listener wrote a notification');
  }
});

test('EOF leaves the application and accepted job alive', {timeout: 5000}, async () => {
  const app = createAppModel({instance: 'i1', extensions: ['async']});
  app.kind({name: 'fixture'});
  const ctx = app.context({context: 'board', read: () => ({entities: [], collections: []})});
  let finish;
  const work = new Promise((resolve) => { finish = resolve; });
  app.command({name: 'fixture.command', class: 'spend', longRunning: true, apply: () => ({job: work})});
  const d = driver(app);
  await d.call(toJson('Invocation', {...newInvocation(), context: ctx.ref, arguments: ENC.encode('{}'), mode: 'apply', idempotencyKey: 'job-key'}));
  const result = fromJson('CommandResult', ENC.encode((await d.take()).result.content[0].text));
  assert.equal(result.outcome, 'accepted');
  await d.end();
  assert.equal(app.closed, false);
  finish({finished: true});
  await Promise.resolve();
  const polled = await app.call('app_job', toJson('JobRequest', {instance: 'i1', job: result.job}));
  assert.equal(polled.value.outcome, 'applied');
  assert.equal(d.error, null);
  assert.equal(d.retired, 1);
});

test('complete wrapper overflow and partial output retire without retry', {timeout: 5000}, async () => {
  for (const mode of ['oversize', 'partial']) {
    // Synthetic complete-frame injection after real native completion tests
    // the carrier bound independently of the smaller valid record budgets.
    let completed=0,applied=0;
    const injected=Object.create(component,{sessionNext:{value:handle=>{const out=component.sessionNext(handle);if(out?.ticket && out.bytes.length){completed++;if(mode==='oversize')out.bytes=Buffer.concat([out.bytes.subarray(0,-1),Buffer.from(',"fixture_padding":"'+'x'.repeat(1<<20)+'"}')]);}return out;}}});
    assert.equal(injected.abiVersion(),component.abiVersion());
    const app = createAppModel({instance: 'i1',native:injected}), calls = [];
    app.kind({name: 'fixture'});
    const context=app.context({context:'board',read:()=>({entities:[],collections:[]})});
    app.command({name: 'fixture.command', class: 'spend', apply: () => {applied++;return {};}});
    const d = driver(app, (part) => { calls.push(part.length); if (calls.length === 1) return 2; throw Error('partial fixture write'); });
    await d.call(toJson('Invocation',{...newInvocation(),context:context.ref,arguments:ENC.encode('{}'),mode:'apply',idempotencyKey:'write'}));
    await d.done;
    assert.equal(applied,1,'shared-core callback did not run');
    assert.equal(completed,1,'native terminal output did not reach the injector');
    assert.equal(d.retired, 1);
    assert.equal(app.closed, false);
    assert.equal(calls.length, mode === 'oversize' ? 0 : 2);
    assert.match(d.error.message, mode === 'oversize' ? /complete reply/ : /partial fixture write/);
  }
});

test('callback input bounds and partial wire end mediation', {timeout: 5000}, async () => {
  const app = createAppModel({instance: 'i1'});
  let retired = 0, writes = 0;
  async function* oversized() { yield new Uint8Array((1 << 20) + 1); }
  await assert.rejects(serveOwnedFrames(app, {name: 'fixture', frames: oversized(), writeFrame: async () => { writes++; }, retire: () => { retired++; }}), /frame exceeds bound/);
  assert.deepEqual([retired, writes, app.closed], [1, 0, false]);
  const d = driver(app);
  d.input.write(Buffer.from([0, 0]));
  await d.end();
  assert.match(d.error.message, /truncated frame/);
  assert.equal(d.retired, 1);
  assert.equal(app.closed, false);
});
