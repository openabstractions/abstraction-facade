// Language receiving owns ABI/callback scheduling and retention, not core semantics.
import '../../../../abstraction-identity/javascript/test/runtime-isolation.mjs';
import test from 'node:test';
import assert from 'node:assert/strict';
import {createRequire} from 'node:module';
import {createAppModel, McpSession, toolList} from '../index.mjs';
import {toJson,newReadRequest} from '../../js/abstraction/facade/appmodel/index.mjs';
const require=createRequire(import.meta.url);
const native=process.env.OA_APPMODEL_TEST_ADDON?require(process.env.OA_APPMODEL_TEST_ADDON):undefined;
// The binding's own plumbing, reached through its Symbol.for keys.
const disposeSession=Symbol.for('@openabstractions/facade appmodel dispose'),pump=Symbol.for('@openabstractions/facade appmodel pump');
const nativeTest=(name,fn)=>test(name,{skip:!native && 'native companion fixture not supplied'},fn);
const pause=()=>new Promise(resolve=>setImmediate(resolve));
nativeTest('failed partial session construction and callback completion retire local tokens',async()=>{
  const app=createAppModel({instance:'callback-fixture',extensions:['undo'],native});app.kind({name:'item'});
  const config=names=>({application:'fixture',verbs:names.map(name=>({name,class:'reveal',inputSchema:'{}'})),handlers:Object.fromEntries(names.map(name=>[name,()=>({outcome:'applied',reason:''})]))});
  const keeper=new McpSession(app,{activation:config(['open'])}),baseline=app.callbacks.size;
  for(let n=0;n<16;n++){assert.throws(()=>new McpSession(app,{activation:config(['open','Bad'])}));assert.equal(app.callbacks.size,baseline);assert.equal(app.sessions.size,1);}
  const context=app.context({context:'document',read:()=>({entities:[],collections:[]})});
  let entered=0;app.command({name:'item.edit',class:'edit',undoable:true,apply:()=>{entered++;context.source=()=>{throw Error('projection fixture');};return {undo:()=>{}};}});
  const retained=app.callbacks.size;
  await assert.rejects(app.call('item.edit',Buffer.from(toJson('Invocation',{context:context.ref,arguments:'{}',mode:'apply',expectedRevision:context.revision,idempotencyKey:'fault',proposal:''}))),/callback failed/);assert.equal(entered,1);
  assert.equal(app.callbacks.size,retained);assert.equal(native.pending(app.handle),0n);
  keeper.close();keeper[disposeSession]();app[pump]();context.close();app.close();app.dispose();
});
function fixture(){
  let value=0;
  const app=createAppModel({instance:'native-binding',extensions:['undo'],native});
  app.kind({name:'item',schema:{type:'object',properties:{value:{type:'integer'}}}});
  const open=()=>app.context({context:'document',read:()=>({entities:[{id:'one',kind:'item',properties:{value}}],collections:{}})});
  return {app,open,set(next){value=next;}};
}
test('explicit ABI mismatch refuses before instance creation',()=>{
  let called=false;assert.throws(()=>createAppModel({instance:'i',native:{abiVersion:()=>1,create:()=>{called=true;}}}),/ABI/);assert.equal(called,false);
});
nativeTest('Promise callback and retained undo use the actual current native call handle',async()=>{
  const f=fixture();let resume;const barrier=new Promise(resolve=>{resume=resolve;});
  f.app.command({name:'item.edit',class:'edit',undoable:true,apply:async(args,call)=>{await barrier;f.set(1);call.commit();return {undo:async()=>{await pause();f.set(0);call.commit();}};}});
  const context=f.open();
  const invocation=Buffer.from(toJson('Invocation',{context:context.ref,arguments:'{}',mode:'apply',expectedRevision:context.revision,idempotencyKey:'edit',proposal:''}));
  const pending=f.app.call('item.edit',invocation);await pause();resume();
  const applied=await pending;assert.equal(applied.value.outcome,'applied');
  const undone=await f.app.call('app_undo',Buffer.from(toJson('UndoRequest',{context:context.ref,undoGroup:applied.value.undoGroup,expectedRevision:context.revision,idempotencyKey:'undo'})));
  assert.equal(undone.value.outcome,'applied');context.close();f.app.close();f.app.dispose();
});
nativeTest('convenience discovery releases each internal native session',async()=>{
  const f=fixture();for(let n=0;n<20;++n){assert((await toolList(f.app)).some(tool=>tool.name==='app_read'));assert.equal(f.app.sessions.size,0);}f.app.close();f.app.dispose();
});
nativeTest('live selection callback forwards an explicit empty replacement without a revision step',async()=>{
  const f=fixture();let selections=[{view:'canvas',entities:['one'],focus:'one'}];
  const context=f.app.context({context:'document',read:()=>({entities:[{id:'one',kind:'item',properties:{value:0}}],collections:{}}),selections:()=>selections});
  const read=()=>f.app.call('app_read',Buffer.from(toJson('ReadRequest',{...newReadRequest(),context:context.ref,limit:1024n})));
  const before=context.revision;assert.equal((await read()).value.selections.length,1);
  selections=[];assert.deepEqual((await read()).value.selections,[]);assert.equal(context.revision,before);
  context.close();f.app.close();f.app.dispose();
});
nativeTest('closed context lookup and native storage retire after GC while current context stays usable',async()=>{
  assert.equal(typeof global.gc,'function','run binding receiving with --expose-gc');
  const f=fixture();let context=f.open();const refs=[];
  for(let n=0;n<20;++n){refs.push(new WeakRef(context));context.close();context=f.open();}
  for(let n=0;n<8;++n){await pause();global.gc();await pause();}
  assert.equal(refs.filter(ref=>ref.deref()).length,0);
  assert.equal(f.app.contextHandles.size,1);assert.equal(f.app.liveContexts.size,1);
  f.set(2);context.commit();assert(context.revision);context.close();f.app.close();f.app.dispose();
});
nativeTest('EOF suppresses output but retains an issued application callback until real completion',async()=>{
  const f=fixture();let release,entered;
  const held=new Promise(resolve=>{release=resolve;}),started=new Promise(resolve=>{entered=resolve;});
  f.app.command({name:'item.edit',class:'edit',apply:async()=>{entered();await held;f.set(3);return {};}});
  const context=f.open(),session=new McpSession(f.app,{name:'fixture'});
  const invocation=toJson('Invocation',{context:context.ref,arguments:'{}',mode:'apply',expectedRevision:context.revision,idempotencyKey:'eof',proposal:''});
  const pending=session.receive(Buffer.concat([Buffer.from('{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"item.edit","arguments":'),Buffer.from(invocation),Buffer.from('}}')]));
  await started;session.close();assert.equal(session.requests.size,1);assert.throws(()=>session[disposeSession](),/remain owned/);
  release();assert.equal(await pending,null);session[disposeSession]();context.close();f.app.close();f.app.dispose();
});
nativeTest('an accepted unfinished Job refuses disposal until its reporting Promise completes',async()=>{
  let finish;const work=new Promise(resolve=>{finish=resolve;});
  const app=createAppModel({instance:'job-binding',extensions:['async'],native});
  app.kind({name:'item'});app.command({name:'item.start',class:'spend',longRunning:true,apply:()=>({job:work})});
  const context=app.context({context:'document',read:()=>({entities:[],collections:{}})});
  const answer=await app.call('item.start',Buffer.from(toJson('Invocation',{context:context.ref,arguments:'{}',mode:'apply',expectedRevision:'',idempotencyKey:'job',proposal:''})));
  assert.equal(answer.value.outcome,'accepted');app.close();assert.throws(()=>app.dispose(),/remain owned/);
  const disposed=work.then(()=>{context.close();app.dispose();});
  finish({done:true});await disposed;await pause();
});
nativeTest('an idle outstanding request waits on the ABI3 wait handle without polling',async()=>{
  let nexts=0;
  const counted=Object.fromEntries(Object.getOwnPropertyNames(native).map(key=>[key,native[key]]));
  counted.next=(...args)=>{nexts++;return native.next(...args);};
  let value=0;
  const app=createAppModel({instance:'wait-fixture',native:counted});app.kind({name:'item'});
  const context=app.context({context:'document',read:()=>({entities:[{id:'one',kind:'item',properties:{value}}],collections:{}})});
  const changes=(after,waitMs)=>app.call('app_changes',Buffer.from(toJson('ChangesRequest',{context:context.ref,afterRevision:after,waitMs:BigInt(waitMs)})));
  const waiting=changes(context.revision,20000);
  const before=nexts,cpu=process.cpuUsage();
  await new Promise(resolve=>setTimeout(resolve,500));
  // A 10 ms poll would call next about fifty times here.
  assert.ok(nexts-before<=2,`next called ${nexts-before} times while idle`);
  const used=process.cpuUsage(cpu);assert.ok(used.user+used.system<200000,`idle wait used ${used.user+used.system} us`);
  value=1;context.commit();
  const woken=await waiting;assert.equal(woken.value.changes.length,1);
  const started=Date.now();const quiet=await changes(context.revision,100);
  assert.ok(Date.now()-started>=90,'deadline answered early');assert.equal(quiet.value.changes.length,0);
  context.close();app.close();app.dispose();
});
nativeTest('an application cause passes through a refusal and a context closed with it',async()=>{
  // The detail beside the reason travels in the MCP answer's _meta (C++ mcp.cpp detail_negotiation).
  const f=fixture();const marks=[];
  f.app.command({name:'item.edit',class:'edit',apply:(args,info)=>{marks.push(info.byPerson);return {outcome:'unknown',reason:'app:page_error',detail:'The page threw a TypeError while editing.'};}});
  const context=f.open(),ref=context.ref,revision=context.revision;
  const invocation=key=>Buffer.from(toJson('Invocation',{context:ref,arguments:'{}',mode:'apply',expectedRevision:revision,idempotencyKey:key,proposal:''}));
  const refused=(await f.app.call('item.edit',invocation('cause'))).value;
  assert.equal(refused.outcome,'unknown');assert.equal(refused.reason,'app:page_error');assert.equal(refused.detail,undefined);assert.deepEqual(marks,[false]);
  context.closeCause('app:page_unresponsive','The page stopped answering.');
  const later=(await f.app.call('item.edit',invocation('later'))).value;
  assert.equal(later.outcome,'unavailable');assert.equal(later.reason,'app:page_unresponsive');assert.equal(later.detail,undefined);
  f.app.close();f.app.dispose();
});
