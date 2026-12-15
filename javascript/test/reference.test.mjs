// A resolved binding carries the reference the runtime returned, so an
// application can name the provider that served it (CONTRACT.md FAC-B4).
// From javascript/: node --test test/reference.test.mjs
import '../../../abstraction-identity/javascript/test/runtime-isolation.mjs';
import assert from 'node:assert/strict';
import test from 'node:test';
import {Binding, Machine} from '../index.js';
import * as protocol from '../js/abstraction/facade/index.mjs';
import * as machines from '../js/abstraction/facade/machines/index.mjs';
import net from 'node:net';
import {execFileSync} from 'node:child_process';
import {mkdtempSync, rmSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {join} from 'node:path';

const encoder = new TextEncoder(), decoder = new TextDecoder();

// The runtime isolation sets ABSTRACTION_RUNTIME_ENDPOINT, which turns
// activation off; a test of activation runs with the variable unset.
async function withoutRuntimeEndpoint(body) {
  const saved=process.env.ABSTRACTION_RUNTIME_ENDPOINT;
  delete process.env.ABSTRACTION_RUNTIME_ENDPOINT;
  try { await body(); } finally {
    if(saved===undefined)delete process.env.ABSTRACTION_RUNTIME_ENDPOINT;else process.env.ABSTRACTION_RUNTIME_ENDPOINT=saved;
  }
}

// methodsOf names a generated client's methods; its accessors, such as
// transport, read the instance and are left out.
const methodsOf=Client=>Object.entries(Object.getOwnPropertyDescriptors(Client.prototype))
  .filter(([name,descriptor])=>name!=='constructor'&&typeof descriptor.value==='function').map(([name])=>name);

test('typed factories and generic binding retain generated profile clients', async () => {
  const profiles=Object.values({...protocol,...machines}).filter(value=>value?.wireName&&value?.Client);
  const connector={connect(){throw new Error('surface inspection must not connect');},supports(){return true;}};
  const binding=new Binding(connector,'fixed'),machine=new Machine('resolver',{connector});
  let contract;
  machine.resolveService=async value=>{contract=value;return binding;};
  const modules={...protocol,...machines};
  const factories=Object.keys(modules).filter(name=>/^resolve[A-Z]/.test(name)&&typeof modules[name]==='function');
  assert(factories.length);
  for(const name of factories){
    const client=await modules[name](machine),profile=profiles.find(value=>value.wireName===contract);
    assert.equal(contract,modules[name[7].toLowerCase()+name.slice(8)+'Contract'],name);
    assert(profile,`${name}: unknown generated profile`);
    for(const method of methodsOf(profile.Client))
      assert.equal(client[method],profile.Client.prototype[method],`${name}.${method}`);
  }
  for(const profile of profiles){
    const client=binding.client(profile.Client);
    for(const method of methodsOf(profile.Client))
      assert.equal(client[method],profile.Client.prototype[method],`${profile.wireName}.${method}`);
  }
});

const served = {provider: 'openabstractions.user-runtime', capability: 'abstraction.storage',
  contract: 'abstraction.storage/content-reader@1', guarantees: ['abstraction.storage/local-only@1'],
  scope: 'local', transport: 'oa-framed-local@1', endpoint: 'content-reader-endpoint'};

class Scripted {
  constructor(reference) { this.reference = reference; this.platform = 'linux'; }
  supports(scope, transport) { return scope === 'local' && transport === 'oa-framed-local@1'; }
  runtimeEndpoint() { return 'resolver'; }
  connect() {
    return {exchangeFrame: async (frame) => {
      assert.equal(JSON.parse(decoder.decode(frame)).service, 'abstraction.facade/resolver@1');
      return encoder.encode(JSON.stringify({version: 1, service: 'abstraction.facade/resolver@1',
        method: 'Resolve', ok: true, payload: {value: {status: 'resolved', reference: this.reference}}}));
    }, writeFrame: async () => {}};
  }
}

test('binding honors a legacy ordinary override and a timed override delegating to the base', async () => {
  const frame=Uint8Array.of(7),head=Uint8Array.of(8),tail=Uint8Array.of(9);
  const observed=[];
  const connector={connect(endpoint) {
    observed.push(endpoint);
    return {
      exchangeFrame() { assert.fail('connector ordinary route'); },
      async exchangeFrameTimed(...args) { observed.push(args); return frame; },
    };
  }};
  class Legacy extends Binding {
    async exchangeFrame(request) { observed.push(request); return frame; }
  }
  assert.equal(await new Legacy(connector,'never-connect').exchangeFrameTimed(frame,head,tail),frame);
  assert.deepEqual(observed,[frame]);
  class Timed extends Legacy {
    exchangeFrameTimed(...args) { return super.exchangeFrameTimed(...args); }
  }
  assert.equal(await new Timed(connector,'timed').exchangeFrameTimed(frame,head,tail),frame);
  assert.deepEqual(observed,[frame,'timed',[frame,head,tail]]);
});

test('resolver forwards timed bytes through one binding and retains the caller deadline', async () => {
  const connector=new Scripted(served),calls=[];
  const ordinary=connector.connect();
  connector.connect=(endpoint,options)=>{
    calls.push({endpoint,options});
    return {
      exchangeFrame() { assert.fail('resolver used the ordinary method on a timed connector'); },
      exchangeFrameTimed(frame,head,tail) {
        const plain=JSON.parse(decoder.decode(frame));
        assert.equal(plain.timeout_ms,undefined);
        const timed=JSON.parse(decoder.decode(head)+'173'+decoder.decode(tail));
        assert.deepEqual(timed,{...plain,timeout_ms:173});
        return ordinary.exchangeFrame(frame);
      },
    };
  };
  const deadline=performance.now()+1000;
  const binding=await new Machine('resolver',{connector,deadline}).resolveService(served.contract);
  assert.equal(binding.endpoint,served.endpoint);
  assert.equal(calls.length,1);
  assert.equal(calls[0].endpoint,'resolver');
  assert.equal(calls[0].options.deadline,deadline);
  assert.equal(calls[0].options.sessions,true);
});

test('fresh default absence requests activation once with the same expectation and deadline', async () => withoutRuntimeEndpoint(async () => {
  const connector=new Scripted(served),server={principalKind:2,principal:'1000',program:'/runtime'};
  const deadline=performance.now()+1000,calls=[],activations=[];
  connector.selectRuntime=async()=>server;
  const original=connector.connect.bind(connector);
  connector.connect=(endpoint,options)=>{
    calls.push(options);
    if(calls.length===1)return {exchangeFrame:async()=>{throw Object.assign(new Error('initial native open failed'),{status:10,transferred:0});}};
    return original(endpoint,options);
  };
  connector.activateRuntime=async(expected,options)=>{activations.push({expected,options});return 2;};
  const binding=await new Machine(null,{connector,deadline}).resolveService(served.contract);
  assert.equal(binding.endpoint,served.endpoint);
  assert.equal(calls.length,2);assert.equal(activations.length,1);
  assert.deepEqual(activations[0].expected,server);
  assert.equal(activations[0].options.deadline,deadline);assert.equal(calls[1].deadline,deadline);
}));

test('native Node/Bun selected default activates only after a proven initial open failure', {
  skip: !['win32','linux'].includes(process.platform) || !process.env.OA_FACADE_NATIVE_TEST_CONNECTOR,
}, async () => {
  const folder=mkdtempSync(join(tmpdir(),'oa-facade-open-'));
  const endpoint=process.platform==='win32'?`\\\\.\\pipe\\oa-facade-open-${process.pid}-${process.hrtime.bigint()}`:join(folder,'resolver');
  const supplied=await import(process.env.OA_FACADE_NATIVE_TEST_CONNECTOR);
  const Native=supplied.NativeConnector??supplied.BunNativeConnector;
  const connector=new Native();
  const principal=process.platform==='win32'?execFileSync('whoami',['/user','/fo','csv','/nh'],{encoding:'utf8'}).trim().split(',').at(-1).replaceAll('"',''):String(process.getuid());
  const expected={principalKind:process.platform==='win32'?1:2,principal,program:process.execPath};
  const sockets=new Set();let activations=0;
  const server=net.createServer(socket=>{
    sockets.add(socket);socket.on('close',()=>sockets.delete(socket));socket.on('error',()=>{});
    let bytes=Buffer.alloc(0);
    socket.on('data',part=>{
      bytes=Buffer.concat([bytes,part]);if(bytes.length<4)return;
      const size=bytes.readUInt32BE();if(size>2**21){socket.destroy();return;}
      if(bytes.length<4+size)return;
      const request=JSON.parse(bytes.subarray(4,4+size).toString());
      assert.equal(request.method,'Resolve');
      const body=Buffer.from(JSON.stringify({version:1,service:'abstraction.facade/resolver@1',method:'Resolve',ok:true,payload:{value:{status:'resolved',reference:served}}}));
      const header=Buffer.alloc(4);header.writeUInt32BE(body.length);socket.end(Buffer.concat([header,body]));
    });
  });
  connector.selectRuntime=async()=>expected;connector.runtimeEndpoint=()=>endpoint;
  connector.activateRuntime=async(serverExpectation)=>{
    activations++;assert.deepEqual(serverExpectation,expected);
    await new Promise((resolve,reject)=>{server.once('error',reject);server.listen(endpoint,resolve);});return 2;
  };
  try {
    const binding=await new Machine(null,{connector,timeout:5000}).resolveService(served.contract);
    assert.equal(binding.endpoint,served.endpoint);assert.equal(activations,1);
  } finally {
    for(const socket of sockets)socket.destroy();
    if(server.listening)await new Promise(resolve=>server.close(resolve));
    rmSync(folder,{recursive:true,force:true});
  }
});

test('explicit, zero-count write/read/empty-unknown, partial, untrusted and upgrade failures remain terminal', async () => withoutRuntimeEndpoint(async () => {
  for(const [endpoint,status,transferred,outcome,phase] of [['resolver',10,0,1,'open'],[null,3,0,1,'write'],
      [null,3,0,1,'read'],[null,3,0,1,'empty request acceptance unknown'],[null,3,0,1,'old feature set'],
      [null,3,1,1,'partial write'],[null,8,0,1,'proof'],[null,10,0,3,'open']]) {
    const connector=new Scripted(served);let activated=0,calls=0;
    connector.selectRuntime=async()=>({principalKind:2,principal:'1000',program:'/runtime'});
    connector.connect=()=>({exchangeFrame:async()=>{calls++;throw Object.assign(new Error(phase),{status,transferred});}});
    connector.activateRuntime=async()=>{activated++;return outcome;};
    await assert.rejects(new Machine(endpoint,{connector}).resolveService(served.contract),error=>error.status==='runtime_unavailable');
    assert.equal(calls,1,phase);assert.equal(activated,endpoint===null&&status===10?1:0,phase);
  }
}));

test('typed open proof retains selected-default, environment, XPC, platform and cancellation guards', async () => {
  const saved=process.env.ABSTRACTION_RUNTIME_ENDPOINT;
  try {
    for(const guard of ['explicit identity','environment','xpc','darwin','cancelled']) {
      const connector=new Scripted(served),server={principalKind:2,principal:'1000',program:'/runtime'},cancellation=new AbortController();
      let activated=0;
      delete process.env.ABSTRACTION_RUNTIME_ENDPOINT;
      if(guard==='environment')process.env.ABSTRACTION_RUNTIME_ENDPOINT='explicit-runtime';
      connector.selectRuntime=async()=>server;
      if(guard==='xpc')connector.runtimeEndpoint=()=> 'xpc:fixture';
      if(guard==='darwin')connector.platform='darwin';
      connector.connect=()=>({exchangeFrame:async()=>{
        if(guard==='cancelled')cancellation.abort();
        throw Object.assign(Error('initial open'),{status:10,transferred:0});
      }});
      connector.activateRuntime=async()=>{activated++;return 2;};
      await assert.rejects(new Machine(null,{connector,cancellation:cancellation.signal,...(guard==='explicit identity'?{server}:{})}).resolveService(served.contract));
      assert.equal(activated,0,guard);
    }
  } finally {
    if(saved===undefined)delete process.env.ABSTRACTION_RUNTIME_ENDPOINT;else process.env.ABSTRACTION_RUNTIME_ENDPOINT=saved;
  }
});

test('a resolved binding carries the reference the runtime returned', async () => {
  const connector = new Scripted(served);
  const binding = await new Machine('resolver', {connector}).resolveService(served.contract);
  assert.deepEqual({...binding.reference}, served);
  assert.equal(binding.endpoint, served.endpoint);
});

test('the reference of a binding is read-only', async () => {
  const connector = new Scripted(served);
  const binding = await new Machine('resolver', {connector}).resolveService(served.contract);
  assert.throws(() => { binding.reference.provider = 'someone-else'; }, TypeError);
  assert.throws(() => { binding.reference.guarantees.push('rewritten'); }, TypeError);
  assert.throws(() => { binding.reference = null; }, TypeError);
  assert.equal(binding.reference.provider, served.provider);
});

test('a new waiting policy keeps the selected reference', async () => {
  const connector = new Scripted(served);
  const binding = await new Machine('resolver', {connector}).resolveService(served.contract);
  for (const kept of [binding.callScope(), binding.withWaiting({})])
    assert.equal(kept.reference.provider, served.provider);
});

test('a binding restored from a retained endpoint carries no reference', () => {
  const restored = new Binding(new Scripted(served), 'content-reader-endpoint');
  assert.equal(restored.reference, null);
});

test('bounded calls keep the earliest absolute deadline and retained binding options', async () => {
  const abort = new AbortController(), calls = [];
  const connector = {connect(endpoint, waiting) {
    calls.push({endpoint, waiting});
    return {exchangeFrame: async () => {
      if(waiting.cancellation?.aborted)throw new Error('cancelled');
      if(waiting.deadline<=performance.now())throw new Error('expired');
      return new Uint8Array();
    }};
  }};
  const now = performance.now(), server = {principalKind: 2, principal: '1000', program: '/runtime'};
  for(const retained of [now-1000,now+2000,now+120000,null]) {
    const binding = new Binding(connector,'selected',{deadline:retained,cancellation:abort.signal,maxFrame:32768,server},served);
    const candidate = now+30000, call = binding.withCallDeadline(candidate);
    assert.equal(call.reference,served);
    const expected = retained===null?candidate:Math.min(retained,candidate);
    const result = call.exchangeFrame(new Uint8Array());
    if(expected<=performance.now())await assert.rejects(result,/expired/);else await result;
    const recorded = calls.at(-1);
    assert.equal(recorded.endpoint,'selected');
    assert.equal(recorded.waiting.deadline,expected);
    assert.equal(recorded.waiting.cancellation,abort.signal);
    assert.equal(recorded.waiting.maxFrame,32768);
    assert.deepEqual(recorded.waiting.server,server);
    const replaced = binding.withWaiting({deadline:candidate+5000,cancellation:null});
    assert.equal(replaced.waiting.deadline,candidate+5000);
    assert.equal(replaced.waiting.cancellation,null);
  }
  const binding = new Binding(connector,'selected',{cancellation:abort.signal});
  abort.abort();
  await assert.rejects(binding.withCallDeadline(now+30000).exchangeFrame(new Uint8Array()),/cancelled/);
  assert.throws(()=>binding.withCallDeadline(Infinity),TypeError);
});
