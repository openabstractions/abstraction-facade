// The generated one-line adoption, start from @openabstractions/facade/logging,
// and the generated installCrashHook [LOG-S11, LOG-S17, LOG-S18].
// From javascript/: node --test test/adoption.test.mjs
import '../../../abstraction-identity/javascript/test/runtime-isolation.mjs';
import assert from 'node:assert/strict';
import {spawnSync} from 'node:child_process';
import {mkdtempSync, readFileSync, rmSync, writeFileSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {join} from 'node:path';
import test from 'node:test';
import {Machine, ResolutionError} from '../index.js';
import {start, ResolvedSink} from '../logging.js';
import {CrashReporterClient, installCrashHook, levelDebug, levelError, levelInfo, levelWarn} from '../js/abstraction/logging/client/index.mjs';

const sinkContract = 'abstraction.logging/sink@1';
const crashContract = 'abstraction.logging/crash@1';
const readme = new URL('../../../abstraction-logging/README.md', import.meta.url);
const ownHook = Symbol.for('openabstractions.crashHook');
const decoder = new TextDecoder();

function reply(contract) {
  return new TextEncoder().encode(JSON.stringify({version: 1, service: contract, method: 'Report', ok: true, payload: {value: 'recorded'}}));
}

// A machine whose bindings record every frame; refuse names contracts it refuses.
function fakeMachine(refuse = []) {
  const frames = [], resolved = [];
  return {
    frames, resolved,
    async resolveService(contract, options) {
      resolved.push([contract, options.scope]);
      if (refuse.includes(contract)) throw new ResolutionError('unavailable', {capability: 'abstraction.logging', contract, lookedFor: 'the installed runtime'});
      const transport = {
        async writeFrame(frame) { frames.push(JSON.parse(decoder.decode(frame))); },
        async exchangeFrame(frame) { frames.push(JSON.parse(decoder.decode(frame))); return reply(contract); },
      };
      return {client: (Client) => new Client(transport)};
    },
  };
}

const ownListeners = () => process.listeners('uncaughtException').filter((listener) => listener[ownHook] === true);
function removeOwnListeners() { for (const listener of ownListeners()) process.off('uncaughtException', listener); }

// start resolves at once with no runtime; check rejects with the resolution
// error and close reports the record that was not delivered [LOG-S11].
test('no runtime: start resolves at once, check rejects, close reports the record', async (t) => {
  t.after(removeOwnListeners);
  const connector = {
    supports: () => true,
    runtimeEndpoint: () => 'resolver',
    selectRuntime: async () => { throw new Error('installed runtime selection failed'); },
    connect: () => assert.fail('no connection without a runtime'),
  };
  const began = performance.now();
  const log = await start('no-runtime', {machine: new Machine(null, {connector})});
  assert.ok(performance.now() - began < 1000);
  log.on('failure', () => {});
  assert.equal(ownListeners().length, 1);
  log.info('first record');
  await assert.rejects(log.check(), (error) => {
    assert.ok(error instanceof ResolutionError);
    assert.deepEqual([error.status, error.contract], ['runtime_unavailable', sinkContract]);
    return true;
  });
  const written = [];
  const write = process.stderr.write;
  process.stderr.write = (line) => { written.push(String(line)); return true; };
  let counts;
  try { counts = await log.close(); } finally { process.stderr.write = write; }
  assert.deepEqual([counts.failed, counts.written, counts.queued], [1, 0, 0]);
  assert.ok(written.some((line) => line.startsWith('abstraction.logging: 1 records not delivered: ')), written.join(''));
});

// A runtime that answers five seconds late, as one proving a program it has
// not seen before: start resolves at once and close without a timeout delivers
// the record [LOG-S11].
test('a runtime that answers late receives the first record', async (t) => {
  t.after(removeOwnListeners);
  const machine = fakeMachine();
  const answer = machine.resolveService;
  machine.resolveService = async (...args) => { await new Promise((resolve) => setTimeout(resolve, 5000)); return answer(...args); };
  const began = performance.now();
  const log = await start('first-run', {machine});
  const failures = [];
  log.on('failure', (error) => failures.push(error));
  log.info('first record');
  assert.ok(performance.now() - began < 1000);
  const counts = await log.close();
  assert.ok(performance.now() - began >= 4900);
  assert.deepEqual([counts.written, counts.failed], [1, 0]);
  const records = machine.frames.filter((frame) => frame.service === sinkContract).map((frame) => frame.arguments.record);
  assert.deepEqual(records.map((r) => r.msg), ['first record']);
  assert.deepEqual(failures, []);
});

test('start returns a sink with level methods and installs the crash hook', async (t) => {
  t.after(removeOwnListeners);
  const machine = fakeMachine();
  const log = await start('adopt-test', {machine});
  assert.ok(log instanceof ResolvedSink);
  assert.equal(log.constructor.name, 'Started');
  assert.equal(ownListeners().length, 1);
  for (const level of ['debug', 'info', 'warn', 'error']) assert.equal(log[level](`a ${level} record`, {language: 'javascript'}), true);
  await log.check();
  assert.deepEqual(machine.resolved.slice(0, 2), [[sinkContract, 'local'], [crashContract, 'local']]);
  const counts = await log.close(5000);
  assert.equal(counts.written, 4);
  const records = machine.frames.filter((frame) => frame.service === sinkContract).map((frame) => frame.arguments.record);
  assert.deepEqual(records.map((r) => [r.msg, Number(r.level), r.attrs.language, r.identity[0].program]), [
    ['a debug record', -4, 'javascript', 'adopt-test'], ['a info record', 0, 'javascript', 'adopt-test'],
    ['a warn record', 4, 'javascript', 'adopt-test'], ['a error record', 8, 'javascript', 'adopt-test']]);
});

// Ruling 2026-11-23 logging adoption 3: the generated bridge attaches to the
// console. Each method keeps its output and queues one record at its level
// constant; close detaches it.
test('start attaches the console until close', async (t) => {
  t.after(removeOwnListeners);
  const methods = ['debug', 'info', 'warn', 'error', 'log'];
  const saved = Object.fromEntries(methods.map((method) => [method, console[method]]));
  const printed = [];
  for (const method of methods) console[method] = (...args) => { printed.push([method, ...args]); };
  t.after(() => Object.assign(console, saved));
  const originals = Object.fromEntries(methods.map((method) => [method, console[method]]));
  const machine = fakeMachine();
  const log = await start('console-test', {machine});
  for (const method of methods) assert.notEqual(console[method], originals[method], method);
  console.debug('a %s record', 'debug');
  console.info('an info record', 7);
  console.warn('a warn record');
  console.error('an error record', {code: 'E1'});
  console.log('a log record');
  assert.deepEqual(printed, [['debug', 'a %s record', 'debug'], ['info', 'an info record', 7], ['warn', 'a warn record'],
    ['error', 'an error record', {code: 'E1'}], ['log', 'a log record']]);
  const counts = await log.close(5000);
  assert.equal(counts.written, 5);
  for (const method of methods) assert.equal(console[method], originals[method], method);
  console.info('after close');
  assert.equal(printed.at(-1)[1], 'after close');
  const records = machine.frames.filter((frame) => frame.service === sinkContract).map((frame) => frame.arguments.record);
  assert.deepEqual(records.map((r) => [r.msg, Number(r.level), r.identity[0].program]), [
    ['a debug record', Number(levelDebug), 'console-test'], ['an info record 7', Number(levelInfo), 'console-test'],
    ['a warn record', Number(levelWarn), 'console-test'], ["an error record { code: 'E1' }", Number(levelError), 'console-test'],
    ['a log record', Number(levelInfo), 'console-test']]);
});

// A console print over the binding's frame would be refused on every delivery
// and hold the queue's head. The bridge cuts the message to 16384 bytes of
// utf-8 on a character boundary and marks it logging.truncated, as the Python bridge
// does, and the records after it are written.
test('a large console print is cut on a character boundary and the queue moves on', async (t) => {
  t.after(removeOwnListeners);
  const saved = console.log;
  console.log = () => {};
  t.after(() => { console.log = saved; });
  const machine = fakeMachine();
  const log = await start('console-cut', {machine});
  console.log('a'.repeat(16383) + 'é' + 'x'.repeat(2 << 20));
  console.log('é'.repeat(8192));
  console.log('after');
  const counts = await log.close(5000);
  assert.equal(counts.written, 3);
  const records = machine.frames.filter((frame) => frame.service === sinkContract).map((frame) => frame.arguments.record);
  assert.deepEqual([records[0].msg, records[0].attrs], ['a'.repeat(16383), {'logging.truncated': 'true'}]);
  assert.equal(records[1].msg, 'é'.repeat(8192));
  assert.equal(records[1].attrs, undefined);
  assert.equal(records[2].msg, 'after');
});

test('a runtime without the crash service keeps the sink and warns once it is learned', async (t) => {
  t.after(removeOwnListeners);
  const machine = fakeMachine([crashContract]);
  const log = await start('adopt-test', {machine});
  log.info('first record');
  await log.check();
  await new Promise((resolve) => setTimeout(resolve, 10));
  await log.close(5000);
  const [first, warning] = machine.frames.map((frame) => frame.arguments.record);
  assert.equal(first.msg, 'first record');
  assert.deepEqual([warning.msg, Number(warning.level)], [`${crashContract} not offered (unavailable); crashes are not reported`, 4]);
});

test('the hook cuts each text to its bound on a character boundary', async (t) => {
  // The test's own listener keeps the process alive: the hook only reports.
  const keep = () => {};
  process.on('uncaughtException', keep);
  t.after(() => { process.off('uncaughtException', keep); removeOwnListeners(); });
  const crashes = [];
  installCrashHook({report: async (crash) => { crashes.push(crash); }}, '☃'.repeat(300));
  // The hook's listener alone, so the test runner's own listener sees nothing.
  const [hook] = ownListeners();
  hook(new TypeError('é'.repeat(300000)), 'uncaughtException');
  await new Promise((resolve) => setTimeout(resolve, 10));
  assert.equal(crashes.length, 1);
  const [crash] = crashes;
  const bytes = (text) => new TextEncoder().encode(text).length;
  for (const [field, limit] of [['stack', 262144], ['value', 16384], ['program', 256]]) {
    assert.ok(bytes(crash[field]) <= limit && bytes(crash[field]) > limit - 4, field);
    assert.ok(!crash[field].includes('�'), field);
  }
  assert.equal(crash.program, '☃'.repeat(85));
  assert.equal(crash.kind, 'exception');
  assert.ok(crash.value.startsWith('TypeError: éé'));
  assert.equal(crash.thread, '');
});

test('installCrashHook refuses a client without report', () => {
  assert.throws(() => installCrashHook({}), TypeError);
  assert.throws(() => installCrashHook(new CrashReporterClient({}), 7), TypeError);
});

// A child process adopts through a recording machine and crashes.
const child = `
import {writeFileSync} from 'node:fs';
import {start} from ${JSON.stringify(new URL('../logging.js', import.meta.url).href)};
const [out, mode] = process.argv.slice(2);
const reply = new TextEncoder().encode(JSON.stringify({version: 1, service: ${JSON.stringify(crashContract)}, method: 'Report', ok: true, payload: {value: 'recorded'}}));
const transport = {
  async writeFrame() {},
  async exchangeFrame(frame) { writeFileSync(out, frame); return mode === 'hang' ? new Promise(() => {}) : reply; },
};
await start('child', {machine: {resolveService: async () => ({client: (Client) => new Client(transport)})}});
if (mode === 'listening') process.on('uncaughtException', () => { setTimeout(() => { console.log('still alive'); process.exit(0); }, 50); });
function force_crash() { throw new Error('forced crash from javascript'); }
if (mode === 'rejection') Promise.reject(new Error('forced rejection'));
else setTimeout(force_crash, 0);
`;

function crashChild(t, mode) {
  const folder = mkdtempSync(join(tmpdir(), 'adoption-'));
  t.after(() => rmSync(folder, {recursive: true, force: true}));
  const script = join(folder, 'child.mjs'), out = join(folder, 'frame.json');
  writeFileSync(script, child);
  const began = performance.now();
  const result = spawnSync(process.execPath, [script, out, mode], {encoding: 'utf8', timeout: 30000});
  const crash = JSON.parse(readFileSync(out, 'utf8')).arguments.crash;
  return {result, crash, elapsed: performance.now() - began};
}

test('an uncaught exception is reported and the process ends as Node would', (t) => {
  const {result, crash} = crashChild(t, 'throw');
  assert.equal(result.status, 1, result.stderr);
  assert.match(result.stderr, /Error: forced crash from javascript\n\s+at \S*force_crash/);
  assert.deepEqual([crash.kind, crash.value, crash.program], ['exception', 'Error: forced crash from javascript', 'child']);
  assert.match(crash.stack, /at \S*force_crash/);
});

test('an unhandled rejection is reported and the process ends as Node would', (t) => {
  const {result, crash} = crashChild(t, 'rejection');
  assert.equal(result.status, 1, result.stderr);
  assert.match(result.stderr, /Error: forced rejection/);
  assert.equal(crash.value, 'Error: forced rejection');
});

test('a report that never replies ends the process after the bounded wait', (t) => {
  const {result, crash, elapsed} = crashChild(t, 'hang');
  assert.equal(result.status, 1, result.stderr);
  assert.equal(crash.value, 'Error: forced crash from javascript');
  assert.ok(elapsed >= 1900 && elapsed < 20000, `ended after ${elapsed} ms`);
});

test('an application with its own listener keeps running after the report', (t) => {
  const {result, crash} = crashChild(t, 'listening');
  assert.equal(result.status, 0, result.stderr);
  assert.equal(result.stdout.trim(), 'still alive');
  assert.equal(crash.value, 'Error: forced crash from javascript');
});

test('the README javascript snippet parses and names this package export', (t) => {
  const text = readFileSync(readme, 'utf8');
  const found = /<!-- adoption: javascript -->\s*```js\n([\s\S]*?)```/.exec(text);
  assert.ok(found, 'README.md has no javascript adoption block');
  const snippet = found[1];
  assert.match(snippet, /from '@openabstractions\/facade\/logging'/);
  const pkg = JSON.parse(readFileSync(new URL('../package.json', import.meta.url), 'utf8'));
  assert.equal(pkg.exports['./logging'].default, './logging.js');
  assert.equal(typeof start, 'function');
  const folder = mkdtempSync(join(tmpdir(), 'adoption-readme-'));
  t.after(() => rmSync(folder, {recursive: true, force: true}));
  const file = join(folder, 'snippet.mjs');
  writeFileSync(file, snippet);
  const checked = spawnSync(process.execPath, ['--check', file], {encoding: 'utf8'});
  assert.equal(checked.status, 0, checked.stderr);
});
