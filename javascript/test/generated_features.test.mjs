// members = "one" of the generated-only rulings. From javascript/: node --test test/generated_features.test.mjs
import '../../../abstraction-identity/javascript/test/runtime-isolation.mjs';
import assert from 'node:assert/strict';
import test from 'node:test';
import {decode, decodeEnvelope, fromJson} from '@openabstractions/facade/appmodel';
import {decodeEnvelopeAt} from '../js/abstraction/facade/appmodel/internal.mjs';

const job = '"job": {"instance": "i1", "job": "j1"}';
const reveal = '"reveal": {"context": {"instance": "i1", "context": "w1", "epoch": "e1"}, "entities": ["9"], "style": "frame"}';

// [FAC-M33] members = "one": no member and two members are refused with
// member_count at byte 0 by every document decoder; decodeEnvelopeAt reads
// an envelope inside another record and leaves the count to its caller.
test('an envelope holds exactly one member', () => {
  const encoder = new TextEncoder();
  const decoders = {decode, decodeEnvelope, fromJson: (data) => fromJson('Envelope', data)};
  for (const doc of ['{}\n', '{' + reveal + ', ' + job + '}\n']) {
    for (const [name, read] of Object.entries(decoders)) {
      assert.throws(() => read(encoder.encode(doc)), (e) => e.word === 'member_count' && e.offset === 0, name + ' ' + doc);
    }
    decodeEnvelopeAt(encoder.encode(doc), 0, 1000);
  }
  for (const read of Object.values(decoders)) {
    assert.equal(read(encoder.encode('{' + job + '}\n')).job.instance, 'i1');
  }
});
