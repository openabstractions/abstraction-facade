import re
import time
import unittest

import abstraction.facade as wire
import abstraction.facade.appmodel as appmodel
import abstraction.facade.applications as applications
from abstraction.facade.client import Machine

JOB = '"job": {"instance": "i1", "job": "j1"}'
REVEAL = '"reveal": {"context": {"instance": "i1", "context": "w1", "epoch": "e1"}, "entities": ["9"], "style": "frame"}'


class OneMemberTests(unittest.TestCase):
    """members = "one": the generated decoder refuses an Envelope with no
    member or two with member_count at byte 0 (FAC-M33)."""

    def test_no_member_and_two_members_are_refused_at_byte_zero(self):
        # decode, decode_envelope and from_json(Envelope) are the document
        # decoders; _decode_envelope_at reads an envelope inside another record.
        decoders = {"decode": appmodel.decode, "decode_envelope": appmodel.decode_envelope,
                    "from_json": lambda data: appmodel.from_json(appmodel.Envelope, data)}
        for doc in ("{}\n", "{" + REVEAL + ", " + JOB + "}\n"):
            for name, decode in decoders.items():
                with self.subTest(doc=doc, decoder=name), self.assertRaises(appmodel.Refusal) as refused:
                    decode(doc.encode())
                self.assertEqual((refused.exception.word, refused.exception.offset), ("member_count", 0))
            from abstraction.facade.appmodel import _codec
            _codec._decode_envelope_at(doc.encode(), 0, 1000)
        for name, decode in decoders.items():
            with self.subTest(decoder=name):
                self.assertEqual(decode(("{" + JOB + "}\n").encode()).job.instance, "i1")


class KeyTests(unittest.TestCase):
    """applications@3 keys are timed: a3.<unix ms>.<32 base64url characters>."""

    def test_timed_key(self):
        before = time.time_ns() // 1000000
        key = applications.new_idempotency_key()
        after = time.time_ns() // 1000000
        m = re.fullmatch(r"a3\.([0-9]{13})\.[A-Za-z0-9_-]{32}", key)
        self.assertIsNotNone(m, key)
        self.assertTrue(before <= int(m.group(1)) <= after)
        self.assertNotEqual(key, applications.new_idempotency_key())


class ResolverTests(unittest.TestCase):
    """A typed resolver binds its contract with the caller's scope, any by default."""

    def test_resolver_sends_the_callers_scope(self):
        import abstraction.facade._resolvers as resolvers
        machine, bound = object.__new__(Machine), []
        machine._bind = lambda capability, contract, guarantees, scope, wait_ms=0: bound.append((contract, scope)) or object()
        machine.resolve_registry()
        machine.resolve_registry(scope=wire.Scope.LOCAL)
        self.assertEqual(bound, [(resolvers.REGISTRY_CONTRACT, wire.Scope.ANY),
                                 ("abstraction.facade/registry@1", wire.Scope.LOCAL)])


if __name__ == "__main__":
    unittest.main()
