import json
import unittest
import abstraction.facade as wire

class RegistryPinnedTests(unittest.TestCase):
    def test_complete_metadata_and_published_shape(self):
        data=json.loads('{"declaration":{"name":"fixture","program":"","arguments":[],"endpoint":"tls://fixture.invalid:443","transport":"oa-remote@1","contracts":["abstraction.inference/chat@1"],"activation":"remote","remote":{"server_name":"fixture.invalid","roots":"roots","certificate":"client","key":"key"}},"supported_extensions":[{"profile":"chat","key":"vendor/steps"}],"remote_server_key_sha256":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}')
        raw=json.dumps(data).encode()
        value=wire.decode_pinned_declaration(raw)
        self.assertEqual(json.loads(wire.encode_pinned_declaration(value)),data)
        with self.assertRaisesRegex(wire.Refusal,"unknown_field"):
            wire.decode_declaration_with_extensions(raw)

    def test_unsupported_method_does_not_retry(self):
        calls=[]
        class Transport:
            def exchange_frame(self,frame):
                request=json.loads(frame);calls.append(request)
                return json.dumps(dict(version=1,service=request['service'],method=request['method'],ok=False,payload=dict(code='unknown_method',message=''))).encode()
        client=wire.RegistryV2Client(Transport())
        value=wire.decode_pinned_declaration('{"declaration":{"name":"fixture","program":"","arguments":[],"endpoint":"tls://fixture.invalid:443","transport":"oa-remote@1","contracts":["abstraction.inference/chat@1"],"activation":"remote","remote":{"server_name":"fixture.invalid","roots":"roots","certificate":"client","key":"key"}},"supported_extensions":[{"profile":"chat","key":"vendor/steps"}],"remote_server_key_sha256":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}'.encode())
        for method in (client.declare_pinned,client.replace_pinned):
            with self.assertRaisesRegex(wire.ServiceError,'unknown_method'):method('rev',value)
        self.assertEqual([call['method'] for call in calls],['DeclarePinned','ReplacePinned'])
