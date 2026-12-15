// The application-model records are importable through the package's own
// "./appmodel" export (CONTRACT.md "Application model", FAC-M1).
// From javascript/: node --test test/appmodel.test.mjs
import '../../../abstraction-identity/javascript/test/runtime-isolation.mjs';
import assert from 'node:assert/strict';
import test from 'node:test';
import {decode, decodeGatewayCall, decodeInvocation, gatewayTools, versions} from '@openabstractions/facade/appmodel';

// [FAC-M32] A command call's arguments is the command's input_schema object,
// kept as its original bytes; the optional members name the key and context,
// and the gateway builds the Invocation the application's tool takes.
test('a gateway call carries the command\'s own inputs', () => {
  const encoder = new TextEncoder();
  const inner = '{"search": "z image"}';
  const call = decodeGatewayCall(encoder.encode(
    '{"application": "comfyui", "instance": "i1", "tool": "workflow.list", "arguments": ' + inner +
    ', "idempotency_key": "k1", "context": "w1"}'));
  const args = call.arguments;
  assert.equal(typeof args === 'string' ? args : new TextDecoder().decode(args), inner);
  assert.equal(call.idempotencyKey, 'k1');
  assert.equal(call.context, 'w1');
  assert.equal(call.expectedRevision, '');
  // The application's side is unchanged: it still reads an Invocation.
  const invocation = decodeInvocation(encoder.encode(
    '{"context": {"instance": "i1", "context": "w1", "epoch": "e1"}, "arguments": ' + inner +
    ', "mode": "apply", "expected_revision": "r7", "idempotency_key": "k1"}'));
  assert.equal(invocation.expectedRevision, 'r7');
});

test('the appmodel export reads a job request', () => {
  assert.deepEqual(versions, ['appmodel@1']);
  assert.equal(gatewayTools.length, 4);
  const doc = new TextEncoder().encode('{"job": {"instance": "i1", "job": "j1"}}\n');
  const envelope = decode(doc);
  assert.equal(envelope.job.instance, 'i1');
  assert.equal(envelope.job.job, 'j1');
});
