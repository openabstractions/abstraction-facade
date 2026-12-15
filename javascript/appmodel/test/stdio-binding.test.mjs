// UB8 actual owned stdio child; semantic scenarios run once in the common corpus.
import '../../../../abstraction-identity/javascript/test/runtime-isolation.mjs';
import assert from 'node:assert/strict';
import {spawn} from 'node:child_process';
import {fileURLToPath} from 'node:url';
import test from 'node:test';

test('owned native stdio child answers and joins at EOF',{skip:!process.env.OA_APPMODEL_TEST_ADDON,timeout:15000},async()=>{
  const child=spawn(process.execPath,[fileURLToPath(new URL('./serve-fixture.mjs',import.meta.url))],{stdio:['pipe','pipe','pipe'],env:process.env});
  let output='',error='';child.stdout.on('data',part=>{output+=part;});child.stderr.on('data',part=>{error+=part;});
  const joined=new Promise((resolve,reject)=>{child.once('error',reject);child.once('exit',(code,signal)=>resolve({code,signal}));});
  child.stdin.end('{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}\n{"jsonrpc":"2.0","id":2,"method":"tools/list"}\n');
  const result=await joined;assert.equal(result.signal,null);assert.equal(result.code,0,error);
  const replies=new Map(output.trim().split('\n').map(line=>JSON.parse(line)).filter(row=>'id'in row).map(row=>[row.id,row]));
  assert.equal(replies.get(1).result.protocolVersion,'2025-06-18');assert(replies.get(2).result.tools.some(tool=>tool.name==='node.inspect'));
});
