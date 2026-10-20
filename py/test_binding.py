import time
import inspect
import sys
import dataclasses
import enum
import typing
import os
import subprocess
import unittest
from types import SimpleNamespace
from unittest.mock import patch
from personfolders import setUpModule, tearDownModule  # noqa: F401
from abstraction.ipc import ServerExpectation, FrameError, CANCELLED, DISCONNECTED, IO_ERROR, OPEN_IO_ERROR, TIMEOUT, UNTRUSTED
from abstraction.facade.client import Machine, ResolutionError, unsupported_platform
from abstraction.facade.jobs import Jobs
import abstraction.facade as wire


class CapabilitySurfaceTests(unittest.TestCase):
    def test_config_observer_uses_generated_presence_and_keeps_cursor_checks(self):
        import abstraction.config as config
        from abstraction.facade.client import ConfigObserver
        class Transport:
            deadline = 1
            calls = 0
            def exchange_frame(self, frame):
                self.calls += 1
                return (b'{"version":1,"service":"abstraction.config/observer@1",'
                        b'"method":"Observe","ok":true,"payload":{"value":'
                        + config.to_json(self.result) + b'}}')
        transport = Transport()
        observer = ConfigObserver(transport)
        for outcome, snapshot in (("snapshot", None), ("unavailable", config.Snapshot())):
            transport.result = config.ConfigObservation(outcome=outcome, cursor="c1", snapshot=snapshot)
            with self.subTest(outcome=outcome), self.assertRaises(config.ServiceError) as caught:
                observer.observe(config.RunOverrides(), "c1", 0)
            self.assertEqual(caught.exception.code, "invalid_result")
        transport.result = config.ConfigObservation(outcome="snapshot", cursor="c1", snapshot=config.Snapshot())
        with self.assertRaisesRegex(ValueError, "malformed observation snapshot"):
            observer.observe(config.RunOverrides(), "c1", 0)
        transport.result.cursor = "c2"
        self.assertEqual(observer.observe(config.RunOverrides(), "c1", 0).cursor, "c2")
        self.assertEqual(transport.calls, 4)

    def test_pure_facade_import_keeps_rights_optional(self):
        result = subprocess.run([sys.executable, "-B", "-c",
            "import sys; sys.modules['abstraction.rights'] = None; "
            "import abstraction.facade.client"],
            env={**os.environ, "PYTHONPATH": os.pathsep.join(sys.path)},
            capture_output=True, text=True, timeout=10)
        self.assertEqual(result.returncode, 0, result.stderr)

    def test_rights_forward_only_generated_rpcs_once(self):
        from abstraction.facade.client import Rights, RightsOperator
        from abstraction.rights.api import _codec as rights
        calls = []
        class Transport:
            def exchange_frame(self, frame):
                request = rights._service_decode(rights._read_oa_service_frame, frame)
                calls.append((request.service, request.method))
                payload = rights._service_encode(rights._write_oa_service_error,
                                                rights._ServiceError(code="fixture_refusal"), 1)
                return rights._service_encode(rights._write_oa_service_reply, rights._ServiceReply(
                    version=1, service=request.service, method=request.method, ok=False, payload=payload), 0)
        def value(kind):
            origin = typing.get_origin(kind)
            if origin is list:
                return []
            if origin is not None and type(None) in typing.get_args(kind):
                return None
            if inspect.isclass(kind) and issubclass(kind, enum.Enum):
                return next(iter(kind))
            if dataclasses.is_dataclass(kind):
                return kind(**{name: value(t) for name, t in typing.get_type_hints(kind).items()})
            return {str: "x", int: 1, bool: False, bytes: b"x"}[kind]
        forwarded = 0
        for cls in (Rights, RightsOperator):
            client = cls(Transport())
            client._client.helper = lambda: None
            for name in ("_transport", "_client_missing", "helper", "observe_policy_pages"):
                with self.assertRaises(AttributeError):
                    getattr(client, name)
            for name, method in vars(type(client._client)).items():
                if name.startswith("_") or not inspect.isfunction(method) or "_service_request" not in method.__code__.co_names or name in vars(cls):
                    continue
                forwarded += 1
                self.assertIs(getattr(client, name).__func__, method)
                before = len(calls)
                arguments = {name: value(kind) for name, kind in typing.get_type_hints(method).items() if name != "return"}
                with self.subTest(client=cls.__name__, method=name), self.assertRaises(rights.ServiceError) as caught:
                    getattr(client, name)(**arguments)
                self.assertEqual(caught.exception.code, "fixture_refusal")
                self.assertEqual(len(calls), before + 1)
                constants = method.__code__.co_consts
                contract = next(v for v in constants if isinstance(v, str) and v.startswith("abstraction.") and "@" in v)
                self.assertEqual(calls[-1], (contract, constants[constants.index(contract)+1]))
        self.assertTrue(forwarded)

    def test_factories_expose_their_generated_service_methods(self):
        machine, bound, clients = object.__new__(Machine), [], {}
        machine._bind = lambda capability, contract, *args: bound.append(contract) or object()
        for name, method in inspect.getmembers(Machine, inspect.isfunction):
            if name.startswith("resolve_") and all(
                    p.name == "self" or p.default is not inspect.Parameter.empty
                    for p in inspect.signature(method).parameters.values()):
                before = len(bound)
                client = getattr(machine, name)()
                self.assertEqual(len(bound), before + 1, name)
                clients[name] = bound[-1], client
        generated = {}
        for module in tuple(sys.modules.values()):
            if not getattr(module, "__name__", "").endswith("._codec"):
                continue
            for cls in vars(module).values():
                if not inspect.isclass(cls) or not cls.__name__.endswith("Client"):
                    continue
                for name, method in vars(cls).items():
                    if not inspect.isfunction(method) or "_service_request" not in method.__code__.co_names:
                        continue
                    contracts = [value for value in method.__code__.co_consts
                                 if isinstance(value, str) and value.startswith("abstraction.") and "@" in value]
                    self.assertEqual(len(contracts), 1, (cls, name))
                    generated.setdefault(contracts[0], {})[name] = getattr(cls.__bases__[0], name)
        self.assertTrue(clients)
        for factory, (contract, client) in clients.items():
            self.assertIn(contract, generated, factory)
            for name, abstract in generated[contract].items():
                with self.subTest(factory=factory, contract=contract, method=name):
                    actual = getattr(client, name, None)
                    self.assertTrue(callable(actual), "generated method is missing")
                    self.assertIsNot(getattr(actual, "__func__", actual), abstract,
                                     "generated abstract receiver shadows its client")


class BindingTests(unittest.TestCase):
    def test_native_phase_controls_activation_with_zero_confirmed_payload(self):
        self.patch.stop()  # Real FrameTransport projects the fake native phase.
        for features in (0, 8):
            for phase in ("open", "write", "read"):
                for payload in (b"", b"request"):
                    calls, activations = [], []
                    class Native:
                        def _features(self): return features
                        def select_runtime(inner, **waiting): return self.expected
                        def runtime_endpoint(inner): return "resolver"
                        def activate_runtime(inner, expected, **waiting):
                            activations.append((expected, waiting))
                            return 1
                        def _session_call(inner, endpoint, length, millis, signal, expected,
                                          frame, size, limit, flags, reply, sent):
                            calls.append((frame, flags))
                            sent._obj.value = 0  # An attempted write can confirm zero bytes.
                            if activations:
                                sent._obj.value = size
                                reply._obj.value = 7
                                return 0
                            return OPEN_IO_ERROR if phase == "open" and flags & 4 else IO_ERROR
                        def _reply_data(inner, reply, length):
                            length._obj.value = 0
                            return None
                        def _reply_release(inner, reply): pass
                    native = Native()
                    def resolver(transport):
                        def resolve(request):
                            transport.exchange_frame(payload)
                            return wire.ResolveResult(status="unavailable")
                        return SimpleNamespace(resolve=resolve)
                    with self.subTest(features=features, phase=phase, payload=payload), \
                            patch("abstraction.facade.client.sys.platform", "linux"), \
                            patch.dict("os.environ", {}, clear=True), \
                            patch("abstraction.facade.client.wire.ResolverClient", side_effect=resolver):
                        with self.assertRaises(ResolutionError): Machine(library=native).resolve_log()
                    allowed = features == 8 and phase == "open"
                    self.assertEqual(len(activations), int(allowed))
                    self.assertEqual(len(calls), 2 if allowed else 1)
                    self.assertTrue(all(frame == payload for frame, flags in calls))
                    self.assertEqual(calls[0][1], 4 if features == 8 else 0)

    def test_default_absence_activates_once_under_original_deadline(self):
        activation = []
        self.lib.activate_runtime = lambda expected, **waiting: activation.append((expected, waiting)) or 1
        calls = []
        def resolver(transport):
            calls.append(transport)
            def resolve(request):
                if len(calls) == 1: raise FrameError(OPEN_IO_ERROR, "initial open failed", 0)
                return wire.ResolveResult(status="unavailable")
            return SimpleNamespace(resolve=resolve)
        with patch("abstraction.facade.client.sys.platform", "linux"), \
                patch.dict("os.environ", {}, clear=True), \
                patch("abstraction.facade.client.time.monotonic", return_value=10), \
                patch("abstraction.facade.client.wire.ResolverClient", side_effect=resolver):
            with self.assertRaises(ResolutionError): Machine(library=self.lib, deadline=11).resolve_log()
        self.assertEqual(len(calls), 2)
        self.assertEqual(activation, [(self.expected, dict(timeout=5.0, deadline=11, cancellation=None))])
        self.assertEqual(calls[1].deadline, 11)

    def test_activation_excludes_explicit_partial_untrusted_and_override(self):
        self.lib.activate_runtime = lambda *a, **k: self.fail("activation reached")
        for endpoint, server, status, transferred, override in [
                ("resolver", None, OPEN_IO_ERROR, 0, ""), (None, self.expected, OPEN_IO_ERROR, 0, ""),
                (None, None, IO_ERROR, 0, ""), (None, None, IO_ERROR, 1, ""), (None, None, UNTRUSTED, 0, ""),
                (None, None, OPEN_IO_ERROR, 0, "override")]:
            with self.subTest(endpoint=endpoint, status=status, transferred=transferred, override=override):
                def fail(request): raise FrameError(status, "refused", transferred)
                with patch.dict("os.environ", {"ABSTRACTION_RUNTIME_ENDPOINT": override}), \
                        patch("abstraction.facade.client.wire.ResolverClient", return_value=SimpleNamespace(resolve=fail)):
                    with self.assertRaises(ResolutionError):
                        Machine(endpoint, library=self.lib, server=server).resolve_log()

    def test_activation_refusal_and_retry_failure_keep_the_transport_cause(self):
        for outcome in (1, 2, 3, 4):
            calls=[]
            self.lib.activate_runtime=lambda *a, **k: outcome
            def resolver(transport):
                calls.append(transport)
                def fail(request): raise FrameError(OPEN_IO_ERROR if len(calls) == 1 else IO_ERROR, "still absent", 0)
                return SimpleNamespace(resolve=fail)
            with patch("abstraction.facade.client.sys.platform", "linux"), \
                    patch.dict("os.environ", {}, clear=True), \
                    patch("abstraction.facade.client.wire.ResolverClient", side_effect=resolver):
                with self.assertRaises(ResolutionError) as caught: Machine(library=self.lib).resolve_log()
            self.assertEqual(len(calls),2 if outcome in (1,2) else 1)
            self.assertEqual(caught.exception.__cause__.status,IO_ERROR)
            if outcome in (3,4):
                self.assertIn("upgrade" if outcome==3 else "refused",str(caught.exception.__cause__))

    def test_affirmative_open_failure_keeps_xpc_and_darwin_activation_exclusions(self):
        self.lib.activate_runtime = lambda *args, **kwargs: self.fail("activation reached")
        def fail(request): raise FrameError(OPEN_IO_ERROR, "initial open failed", 0)
        for platform, endpoint in (("linux", "xpc:fixture"), ("darwin", "resolver")):
            self.lib.runtime_endpoint = lambda: endpoint
            with self.subTest(platform=platform, endpoint=endpoint), \
                    patch("abstraction.facade.client.sys.platform", platform), \
                    patch.dict("os.environ", {}, clear=True), \
                    patch("abstraction.facade.client.wire.ResolverClient", return_value=SimpleNamespace(resolve=fail)):
                with self.assertRaises(ResolutionError): Machine(library=self.lib).resolve_log()

    def test_macos_reaches_installed_selection(self):
        with patch("abstraction.facade.client.sys.platform", "darwin"):
            self.assertIsNone(unsupported_platform())

    def test_plain_string_scope_is_rejected_before_transport(self):
        machine = Machine.__new__(Machine)
        with self.assertRaisesRegex(ValueError, "invalid resolution requirements"):
            machine._bind("abstraction.logging", "abstraction.logging/sink@1", (), "local")

    def test_application_directory_retains_runtime_trust_and_local_scope(self):
        with patch("abstraction.facade.client.wire.ApplicationsClient", side_effect=lambda transport: transport):
            bound = Machine(library=self.lib).resolve_applications(scope=wire.Scope.ANY)
        self.assertIs(bound.server, self.expected)
        self.assertEqual(bound.endpoint, b"provider")
        with self.assertRaises(ResolutionError) as refused:
            Machine(library=self.lib).resolve_applications(scope=wire.Scope.REMOTE)
        self.assertEqual(refused.exception.status, "unmet_requirements")
        self.assertEqual(len(self.transports), 1)

    def setUp(self):
        self.expected = ServerExpectation(2, "1000", "/installed/runtime")
        self.selections, self.transports = [], []
        def select(**options):
            self.selections.append(options)
            return self.expected
        self.lib = SimpleNamespace(select_runtime=select, runtime_endpoint=lambda: "resolver")
        self.lib._session_call=lambda *args: self.fail("unexpected native session call in codec stub")
        def resolver(transport):
            self.transports.append(transport)
            return SimpleNamespace(resolve=lambda request: wire.ResolveResult(status="resolved",
                reference=wire.ServiceReference(provider="catalogue-label", capability=request.capability,
                contract=request.contracts[0], guarantees=request.guarantees, scope="local",
                transport="oa-framed-local@1", endpoint="provider")))
        self.patch = patch("abstraction.facade.client.wire.ResolverClient", side_effect=resolver)
        self.patch.start()
        self.addCleanup(self.patch.stop)
        # These cases describe a supported platform wherever the suite runs.
        platform = patch("abstraction.facade.client.unsupported_platform", return_value=None)
        platform.start()
        self.addCleanup(platform.stop)

    def test_unsupported_platform_names_itself_without_loading_the_library(self):
        with patch("abstraction.facade.client.unsupported_platform", return_value="android"), \
                patch("abstraction.facade.client.Library", side_effect=AssertionError("library loaded")):
            machine = Machine()
        with self.assertRaises(ResolutionError) as caught: machine.resolve_log()
        error = caught.exception
        self.assertEqual((error.status, error.capability, error.contract, error.looked_for, error.platform),
                         ("runtime_unavailable", "abstraction.logging", "abstraction.logging/sink@1",
                          "the installed runtime", "android"))
        self.assertIsNone(error.__cause__)
        self.assertEqual(str(error), "service resolution: runtime_unavailable: abstraction.logging/sink@1 "
                                     "(capability abstraction.logging) at the installed runtime: "
                                     "no supported OpenAbstractions runtime exists for android")
        self.assertEqual((self.selections, self.transports), ([], []))

    def test_explicit_endpoint_is_not_a_platform_refusal(self):
        with patch("abstraction.facade.client.unsupported_platform", return_value="android"):
            with patch("abstraction.facade.client.wire.ResolverClient",
                       return_value=SimpleNamespace(resolve=lambda request: wire.ResolveResult(status="unavailable"))):
                with self.assertRaises(ResolutionError) as caught: Machine("explicit", self.lib).resolve_log()
        self.assertEqual((caught.exception.status, caught.exception.platform), ("unavailable", None))

    def test_default_resolver_provider_and_restoration_preserve_trust(self):
        end = time.monotonic() + 5
        jobs = Machine(library=self.lib, deadline=end).resolve_jobs()
        self.assertEqual(len(self.selections), 1)
        self.assertEqual(self.selections[0]["deadline"], end)
        self.assertIs(self.transports[0].server, self.expected)
        self.assertIs(jobs._transport.server, self.expected)
        self.assertIs(jobs.with_waiting()._transport.server, self.expected)
        restored = Jobs.restore_installed("provider", "owner", library=self.lib)
        self.assertIs(restored._transport.server, self.expected)
        self.assertEqual(restored.owner, "owner")

    def test_a_resolved_binding_carries_the_reference_the_runtime_returned(self):
        binding = Machine(library=self.lib).resolve_service("abstraction.storage/content-reader@1",
                                                            guarantees=["durable@1"])
        reference = binding.reference
        self.assertEqual((reference.provider, reference.capability, reference.contract,
                          reference.guarantees, reference.scope, reference.transport, reference.endpoint),
                         ("catalogue-label", "abstraction.storage", "abstraction.storage/content-reader@1",
                          ["durable@1"], "local", "oa-framed-local@1", "provider"))

    def test_the_reference_of_a_binding_is_read_only(self):
        binding = Machine(library=self.lib).resolve_service("abstraction.storage/content-reader@1",
                                                            guarantees=["durable@1"])
        edited = binding.reference
        edited.provider, edited.guarantees[0] = "someone-else", "rewritten"
        self.assertEqual((binding.reference.provider, binding.reference.guarantees),
                         ("catalogue-label", ["durable@1"]))

    def test_a_new_waiting_policy_keeps_the_selected_reference(self):
        binding = Machine(library=self.lib).resolve_service("abstraction.storage/content-reader@1")
        for kept in (binding.with_waiting(deadline=time.monotonic() + 5), binding.call_scope()):
            self.assertEqual(kept.reference.provider, "catalogue-label")
            self.assertEqual(kept.endpoint, b"provider")

    def test_a_capability_client_names_the_provider_that_served_it(self):
        from abstraction.facade.client import reference
        jobs = Machine(library=self.lib).resolve_jobs()
        self.assertEqual(reference(jobs).provider, "catalogue-label")
        self.assertEqual(reference(jobs).contract, "abstraction.job/acceptance@1")
        self.assertIsNone(reference(object()))

    def test_resolve_service_refuses_a_contract_that_names_no_capability(self):
        machine = Machine(library=self.lib)
        for contract in ("", "abstraction.storage", "/content-reader@1", "abstraction.storage/", None):
            with self.assertRaisesRegex(ValueError, "invalid resolution requirements"):
                machine.resolve_service(contract)
        self.assertEqual(self.transports, [])

    def test_selection_refusal_does_not_contact_resolver(self):
        def refuse(**options): raise FrameError(UNTRUSTED, "no installation")
        self.lib.select_runtime = refuse
        with self.assertRaises(ResolutionError) as caught: Machine(library=self.lib).resolve_jobs()
        self.assertEqual(caught.exception.status, "runtime_unavailable")
        self.assertEqual(caught.exception.__cause__.status, UNTRUSTED)
        self.assertEqual(self.transports, [])

    def test_remote_execution_binds_local_oa_with_installed_trust(self):
        def resolve(request):
            return wire.ResolveResult(status="resolved", reference=wire.ServiceReference(
                provider="mediated", capability=request.capability, contract=request.contracts[0],
                guarantees=[], scope="remote", transport="oa-framed-local@1", endpoint="oa-local"))
        with patch("abstraction.facade.client.wire.ResolverClient", return_value=SimpleNamespace(resolve=resolve)):
            jobs = Machine(library=self.lib).resolve_jobs()
            self.assertIs(jobs._transport.server, self.expected)
            with self.assertRaises(ResolutionError) as caught:
                Machine(library=self.lib).resolve_jobs(scope=wire.Scope.LOCAL)
            self.assertEqual(caught.exception.status, "invalid_resolution")

    def test_no_runtime_installed_is_a_resolution_error(self):
        cause = FrameError(UNTRUSTED, "installed runtime selection failed")
        def refuse(**options): raise cause
        self.lib.select_runtime = refuse
        with self.assertRaises(ResolutionError) as caught: Machine(library=self.lib).resolve_log()
        error = caught.exception
        self.assertNotIsInstance(error, FrameError)
        self.assertEqual((error.status, error.capability, error.contract, error.looked_for),
                         ("runtime_unavailable", "abstraction.logging", "abstraction.logging/sink@1", "the installed runtime"))
        self.assertIs(error.__cause__, cause)
        self.assertEqual(str(error), "service resolution: runtime_unavailable: abstraction.logging/sink@1 "
                                     "(capability abstraction.logging) at the installed runtime")

    def test_adopted_logging_with_no_runtime_fails_and_substitutes_nothing(self):
        """VISION.md 2026-09-16: an adopted capability with no runtime fails with the facade's
        resolution error, visibly. "A logging seam that quietly writes to stderr instead is the
        same defect" [LOG-S11]. The Python adoption is ServiceHandler over resolve_log()."""
        import contextlib
        import io
        import logging
        from abstraction.logging.handler import ServiceHandler
        def refuse(**options): raise FrameError(UNTRUSTED, "installed runtime selection failed")
        self.lib.select_runtime = refuse
        root = logging.getLogger()
        before, stderr = list(root.handlers), io.StringIO()
        with contextlib.redirect_stderr(stderr):
            with self.assertRaises(ResolutionError) as caught:
                root.addHandler(ServiceHandler(Machine(library=self.lib).resolve_log(scope=wire.Scope.LOCAL), program="no-runtime"))
        self.assertEqual((caught.exception.status, caught.exception.contract),
                         ("runtime_unavailable", "abstraction.logging/sink@1"))
        self.assertEqual(root.handlers, before)
        self.assertEqual(stderr.getvalue(), "")
        self.assertEqual(self.transports, [])

    def test_installed_runtime_not_listening_names_its_endpoint(self):
        cause = FrameError(IO_ERROR, "IPC open failed")
        with patch("abstraction.facade.client.wire.ResolverClient",
                   return_value=SimpleNamespace(resolve=lambda request: (_ for _ in ()).throw(cause))):
            with self.assertRaises(ResolutionError) as caught: Machine(library=self.lib).resolve_config()
        error = caught.exception
        self.assertEqual((error.status, error.contract, error.looked_for),
                         ("runtime_unavailable", "abstraction.config/reader@1", "the installed runtime at resolver"))
        self.assertIs(error.__cause__, cause)

    def test_explicit_endpoint_nobody_listens_on_is_a_resolution_error(self):
        for status in (IO_ERROR, DISCONNECTED, TIMEOUT):
            with self.subTest(status=status):
                cause = FrameError(status, "IPC open failed")
                with patch("abstraction.facade.client.wire.ResolverClient",
                           return_value=SimpleNamespace(resolve=lambda request: (_ for _ in ()).throw(cause))):
                    with self.assertRaises(ResolutionError) as caught: Machine("nobody", self.lib).resolve_jobs()
                error = caught.exception
                self.assertEqual((error.status, error.capability, error.contract, error.looked_for),
                                 ("runtime_unavailable", "abstraction.job", "abstraction.job/acceptance@1",
                                  "the explicit endpoint nobody"))
                self.assertIs(error.__cause__, cause)
                self.assertEqual(self.selections, [])

    def test_runtime_without_the_service_is_a_resolution_error(self):
        with patch("abstraction.facade.client.wire.ResolverClient",
                   return_value=SimpleNamespace(resolve=lambda request: wire.ResolveResult(status="unavailable"))):
            with self.assertRaises(ResolutionError) as caught: Machine("explicit", self.lib).resolve_storage()
        error = caught.exception
        self.assertEqual((error.status, error.capability, error.contract, error.looked_for),
                         ("unavailable", "abstraction.storage", "abstraction.storage/content-reader@1",
                          "the explicit endpoint explicit"))
        self.assertIsNone(error.__cause__)

    def test_caller_cancellation_stays_a_transport_outcome(self):
        def cancelled(**options): raise FrameError(CANCELLED, "waiting cancelled")
        self.lib.select_runtime = cancelled
        with self.assertRaises(FrameError) as caught: Machine(library=self.lib).resolve_jobs()
        self.assertEqual(caught.exception.status, CANCELLED)

    def test_explicit_independent_provider_policy(self):
        other = ServerExpectation(2, "1000", "/other/runtime")
        client = Machine(library=self.lib, provider_trust=lambda ref: other).resolve_jobs()
        self.assertIs(self.transports[0].server, self.expected)
        self.assertIs(client._transport.server, other)
        with self.assertRaises(ValueError):
            Machine(library=self.lib, provider_trust=lambda ref: None).resolve_jobs()

    def test_asks_notifications_resolve_the_notification_contract(self):
        import abstraction.asks.api as asks
        requests = []
        def resolver(transport):
            def resolve(request):
                requests.append((request.capability, request.contracts))
                return wire.ResolveResult(status="resolved", reference=wire.ServiceReference(
                    provider="catalogue-label", capability=request.capability, contract=request.contracts[0],
                    guarantees=[], scope="local", transport="oa-framed-local@1", endpoint="asks"))
            return SimpleNamespace(resolve=resolve)
        with patch("abstraction.facade.client.wire.ResolverClient", side_effect=resolver):
            notifications = Machine("explicit", self.lib).resolve_asks_notifications()
        self.assertIsInstance(notifications, asks.NotificationApplicationClient)
        self.assertEqual(requests, [("abstraction.asks", ["abstraction.asks/notification@1"])])

    def test_credentials_resolve_the_holder_and_applier_contracts(self):
        import json
        import abstraction.credentials.api as credentials
        requests = []
        def resolver(transport):
            def resolve(request):
                requests.append((request.capability, request.contracts))
                return wire.ResolveResult(status="resolved", reference=wire.ServiceReference(
                    provider="catalogue-label", capability=request.capability, contract=request.contracts[0],
                    guarantees=[], scope="local", transport="oa-framed-local@1", endpoint="credentials"))
            return SimpleNamespace(resolve=resolve)
        with patch("abstraction.facade.client.wire.ResolverClient", side_effect=resolver):
            holder = Machine("explicit", self.lib).resolve_credentials()
            applier = Machine("explicit", self.lib).resolve_credentials_applier()
        self.assertIsInstance(holder, credentials.HolderClient)
        self.assertIsInstance(applier, credentials.ApplierClient)
        self.assertEqual(requests, [("abstraction.credentials", ["abstraction.credentials/holder@1"]),
                                    ("abstraction.credentials", ["abstraction.credentials/applier@1"])])
        sent = []
        page = {"outcome": "page", "limits": {"max_credentials": 64, "max_secret_bytes": 2560,
                "tombstone_retention_ms": 1, "audit_retention_ms": 1, "audit_capacity": 1,
                "secure_store": "windows-credential-manager", "supported_kinds": ["bearer", "header"]},
                "records": [], "next": "", "complete": True}
        def exchange(frame):
            sent.append(json.loads(frame))
            return json.dumps({"version": 1, "service": "abstraction.credentials/holder@1", "method": "List",
                               "ok": True, "payload": {"value": page}}).encode()
        result = credentials.HolderClient(SimpleNamespace(exchange_frame=exchange)).list(cursor="", limit=8)
        self.assertEqual(sent[0]["arguments"], {"cursor": "", "limit": 8})
        self.assertEqual((result.outcome, result.limits.secure_store, result.complete),
                         (credentials.PageOutcome.PAGE, "windows-credential-manager", True))

    def test_registry_and_endpoint_description(self):
        registry = Machine(library=self.lib).resolve_registry()
        self.assertIsInstance(registry, wire.RegistryClient)
        self.assertEqual(self.transports[-1].server, self.expected)
        described = wire.Description(outcome="described", program="fixture", version="1", services=[
            wire.ServiceState(contract="abstraction.logging/sink@1", readiness="ready", why="", guarantees=[], capabilities={})])
        seen = []
        def endpoint_client(transport):
            seen.append(transport)
            return SimpleNamespace(describe=lambda: described)
        with patch("abstraction.facade.client.wire.EndpointClient", side_effect=endpoint_client):
            self.assertIs(Machine(library=self.lib).describe_endpoint("provider-endpoint"), described)
        self.assertEqual(seen[0].endpoint, b"provider-endpoint")
        with self.assertRaises(ValueError): Machine(library=self.lib).describe_endpoint("")

    def test_resource_table_and_leases_resolve_typed_clients(self):
        import abstraction.resource as resource
        from abstraction.facade.client import reference
        requests = []
        def resolver(transport):
            def resolve(request):
                requests.append((request.capability, request.contracts))
                return wire.ResolveResult(status="resolved", reference=wire.ServiceReference(
                    provider="catalogue-label", capability=request.capability, contract=request.contracts[0],
                    guarantees=[], scope="local", transport="oa-framed-local@1", endpoint="resource"))
            return SimpleNamespace(resolve=resolve)
        with patch("abstraction.facade.client.wire.ResolverClient", side_effect=resolver):
            table = Machine(library=self.lib).resolve_resource_table()
            leases = Machine(library=self.lib).resolve_resource_leases()
        self.assertIsInstance(table, resource.TableClient)
        self.assertIsInstance(leases, resource.LeasesClient)
        self.assertEqual(requests, [("abstraction.resource", ["abstraction.resource/table@1"]),
                                    ("abstraction.resource", ["abstraction.resource/leases@1"])])
        self.assertEqual(reference(table).provider, "catalogue-label")
        self.assertEqual(reference(leases).provider, "catalogue-label")

    def test_explicit_endpoint_compatibility_and_expired_policy(self):
        client = Machine("explicit", self.lib).resolve_jobs()
        self.assertIsNone(client._transport.server)
        self.assertEqual(self.selections, [])
        with patch("abstraction.facade.client.time.monotonic", return_value=10):
            with self.assertRaises(FrameError) as caught:
                Machine("explicit", self.lib, deadline=9).resolve_jobs()
        self.assertEqual(caught.exception.status, TIMEOUT)


if __name__ == "__main__": unittest.main()
