// The shared binding cases (testdata/appmodel/binding-cases.json) on the JavaScript binding.
import test from 'node:test';
import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';
import {createRequire} from 'node:module';
import {createAppModel} from '../index.mjs';
import {toJson} from '../../js/abstraction/facade/appmodel/index.mjs';
const require=createRequire(import.meta.url);
const native=process.env.OA_APPMODEL_TEST_ADDON?require(process.env.OA_APPMODEL_TEST_ADDON):undefined;
const spec=JSON.parse(readFileSync(new URL('../../../testdata/appmodel/binding-cases.json',import.meta.url),'utf8'));
for(const c of spec.cases)test(`binding case ${c.name}`,{skip:!native&&'native companion fixture not supplied'},async()=>{
  const app=createAppModel({instance:spec.instance,native});app.kind({name:spec.kind});
  let saw;
  app.command({...spec.command,apply:args=>{saw=args;if(c.handler==='throw')throw new Error('handler fault');if(c.handler==='close')app.close();return c.answer;}});
  const context=app.context({context:spec.context,read:()=>({entities:[],collections:{}})});
  const e=c.expect;
  if(!c.handler)assert.ok(JSON.stringify(app.describe(),(k,v)=>typeof v==='bigint'?String(v):v).includes(e.described));
  else{
    const call=app.call(spec.command.name,Buffer.from(toJson('Invocation',{context:context.ref,arguments:JSON.stringify(c.arguments),mode:'apply',expectedRevision:context.revision,idempotencyKey:c.name,proposal:''})));
    if(e.fault)await assert.rejects(call,/callback failed/);
    else{
      const {value}=await call;
      if(e.outcome)assert.equal(value.outcome,e.outcome);
      if(e.reason)assert.equal(value.reason,e.reason);
      if(e.effects)assert.deepEqual(JSON.parse(value.effects),e.effects);
      if(e.saw)assert.deepEqual(saw,e.saw);
    }
  }
  if(e.closed)assert.equal(app.closed,true);
  context.close();if(!app.closed)app.close();app.dispose();
});
