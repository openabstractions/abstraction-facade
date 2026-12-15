// resolveRegistry binds the resolved abstraction.facade/registry@1 endpoint, and
// describeEndpoint reads one endpoint's endpoint@1 Description through the
// connector. From javascript/: node --test test/registry.test.mjs
import '../../../abstraction-identity/javascript/test/runtime-isolation.mjs';
import assert from 'node:assert/strict';
import test from 'node:test';
import {Binding,Machine} from '../index.js';
import {resolveRegistry, registryContract, RegistryV2Client, decodePinnedDeclaration, encodePinnedDeclaration, decodeDeclarationWithExtensions, RegistryClient, EndpointClient} from '../js/abstraction/facade/index.mjs';
import {MachineControlClient, resolveMachines} from '../js/abstraction/facade/machines/index.mjs';

const encoder = new TextEncoder(), decoder = new TextDecoder();

test('machine List retains optional epoch-local last-call metadata', async () => {
  for (const last of [null, 1767268800123]) {
    const record = {peer_key:'a'.repeat(64),state:'active',service_address:''};
    if (last !== null) {record.last_call_unix_ms = last;record.binding_name='office-computer';}
    const value={outcome:'page',epoch:'e',request_expires_ms:1,revision:'r',next_cursor:'',machines:[record]};
    if(last!==null)value.local_service_address='192.168.10.20:54321';
    const control = new MachineControlClient({exchangeFrame:async () => encoder.encode(JSON.stringify({version:1,service:'abstraction.facade/machines@1',method:'List',ok:true,payload:{value}}))});
    const page = await control.list('', 64n);
    assert.equal(page.machines[0].lastCallUnixMs, last === null ? 0n : BigInt(last));
    assert.equal(page.machines[0].bindingName,last===null?'':'office-computer');
    assert.equal(page.localServiceAddress,last===null?'':'192.168.10.20:54321');
  }
});

class Scripted {
  constructor(replies) { this.replies = replies; this.connected = []; this.platform = 'linux'; }
  supports(scope, transport) { return scope === 'local' && transport === 'oa-framed-local@1'; }
  runtimeEndpoint() { return 'resolver'; }
  connect(endpoint) {
    this.connected.push(endpoint);
    return {exchangeFrame: async (frame) => {
      const request = JSON.parse(decoder.decode(frame)), service = request.service;
      if (service === 'abstraction.facade/resolver@1') this.resolves = [...(this.resolves ?? []), request.arguments];
      return encoder.encode(JSON.stringify(this.replies[service]));
    }, writeFrame: async () => {}};
  }
}

test('resolveRegistry and the generated endpoint Describe', async () => {
  const connector = new Scripted({
    'abstraction.facade/resolver@1': {version: 1, service: 'abstraction.facade/resolver@1', method: 'Resolve', ok: true, payload: {value: {status: 'resolved',
      reference: {provider: 'openabstractions.user-runtime', capability: 'abstraction.facade', contract: 'abstraction.facade/registry@1', guarantees: [],
        scope: 'local', transport: 'oa-framed-local@1', endpoint: 'registry-endpoint'}}}},
    'abstraction.facade/endpoint@1': {version: 1, service: 'abstraction.facade/endpoint@1', method: 'Describe', ok: true, payload: {value: {
      outcome: 'described', program: 'fixture', version: '1',
      services: [{contract: 'abstraction.logging/sink@1', readiness: 'not_ready', why: 'journal:unreadable', guarantees: [], capabilities: {}}]}}},
  });
  const machine = new Machine('resolver', {connector});
  const registry = await resolveRegistry(machine);
  assert.ok(registry instanceof RegistryClient);
  const description = await new EndpointClient(new Binding(connector, 'provider-endpoint')).describe();
  assert.equal(description.program, 'fixture');
  assert.equal(description.services[0].contract, 'abstraction.logging/sink@1');
  assert.equal(description.services[0].why, 'journal:unreadable');
  assert.deepEqual(connector.connected, ['resolver', 'provider-endpoint']);
});

test('machine control resolves only its enrolled local contract', async () => {
  const connector = new Scripted({
    'abstraction.facade/resolver@1': {version: 1, service: 'abstraction.facade/resolver@1', method: 'Resolve', ok: true, payload: {value: {status: 'resolved',
      reference: {provider: 'openabstractions.user-runtime', capability: 'abstraction.facade', contract: 'abstraction.facade/machines@1', guarantees: [],
        scope: 'local', transport: 'oa-framed-local@1', endpoint: 'machine-control'}}}},
  });
  const machine = new Machine('resolver', {connector});
  assert.ok(await resolveMachines(machine) instanceof MachineControlClient);
  assert.deepEqual(connector.connected, ['resolver']);
});

test('pinned registry methods preserve metadata and never fall back', async () => {
  const data = {"declaration":{"name":"fixture","program":"","arguments":[],"endpoint":"tls://fixture.invalid:443","transport":"oa-remote@1","contracts":["abstraction.inference/chat@1"],"activation":"remote","remote":{"server_name":"fixture.invalid","roots":"roots","certificate":"client","key":"key"}},"supported_extensions":[{"profile":"chat","key":"vendor/steps"}],"remote_server_key_sha256":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"};
  const value = decodePinnedDeclaration(encoder.encode(JSON.stringify(data)));
  assert.deepEqual(JSON.parse(decoder.decode(encodePinnedDeclaration(value))), data);
  assert.throws(() => decodeDeclarationWithExtensions(encoder.encode(JSON.stringify(data))), /unknown_field/);
  const calls=[];
  const registry = new RegistryV2Client({exchangeFrame:async frame => {
    const request=JSON.parse(decoder.decode(frame));calls.push(request);
    return encoder.encode(JSON.stringify({version:1,service:request.service,method:request.method,ok:false,payload:{code:'unknown_method',message:''}}));
  }});
  for (const name of ['declarePinned','replacePinned']) {
    await assert.rejects(registry[name]('rev',value), /unknown_method/);
  }
  assert.deepEqual(calls.map(x=>x.method),['DeclarePinned','ReplacePinned']);
  for (const call of calls) assert.equal(call.arguments.declaration.remote_server_key_sha256,data.remote_server_key_sha256);
});

test('generated resolveRegistry binds registry@1 and sends the caller scope, default any', async () => {
  const reply = {version: 1, service: 'abstraction.facade/resolver@1', method: 'Resolve', ok: true, payload: {value: {status: 'resolved',
    reference: {provider: 'openabstractions.user-runtime', capability: 'abstraction.facade', contract: registryContract, guarantees: [],
      scope: 'local', transport: 'oa-framed-local@1', endpoint: 'registry-endpoint'}}}};
  const connector = new Scripted({'abstraction.facade/resolver@1': reply});
  const machine = new Machine('resolver', {connector});
  assert.equal(registryContract, 'abstraction.facade/registry@1');
  assert.ok(await resolveRegistry(machine) instanceof RegistryClient);
  assert.ok(await resolveRegistry(machine, {scope: 'local'}) instanceof RegistryClient);
  assert.deepEqual(connector.resolves.map(call => call.request.contracts), [[registryContract], [registryContract]]);
  assert.deepEqual(connector.resolves.map(call => call.request.scope), ['any', 'local']);
});

// RULING-2026-12-22-call-budget.md decision 3: a caller's timeout grows by the
// service's longest wait (registry@1 Observe waits up to 30 s); without one the
// library adds no limit.
test('a waiting service adds its longest wait to the caller\'s timeout and fills none', async () => {
  const reply = {version: 1, service: 'abstraction.facade/resolver@1', method: 'Resolve', ok: true, payload: {value: {status: 'resolved',
    reference: {provider: 'openabstractions.user-runtime', capability: 'abstraction.facade', contract: registryContract, guarantees: [],
      scope: 'local', transport: 'oa-framed-local@1', endpoint: 'registry-endpoint'}}}};
  const connector = new Scripted({'abstraction.facade/resolver@1': reply});
  const machine = new Machine('resolver', {connector});
  const options = [];
  const spy = {resolveService: (contract, given) => { options.push(given); return machine.resolveService(contract, given); }};
  await resolveRegistry(spy);
  assert.equal(options[0].waitMs, 30000);
  const plain = await machine.resolveService(registryContract);
  const waiting = await machine.resolveService(registryContract, {waitMs: 30000});
  assert.equal(plain.waiting.timeout, null);
  assert.equal(waiting.waiting.timeout, null);
  const timed = new Machine('resolver', {connector, timeout: 2000});
  assert.equal((await timed.resolveService(registryContract, {waitMs: 30000})).waiting.timeout, 32000);
  await assert.rejects(machine.resolveService(registryContract, {waitMs: -1}), TypeError);
});
