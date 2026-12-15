"""Typed service facade with shared native bootstrap; no provider fallback."""
import dataclasses
import os
import sys
import time
from abstraction.ipc import FrameTransport, Library, FrameError, TIMEOUT, CANCELLED, IO_ERROR, OPEN_IO_ERROR, ServerExpectation
from abstraction.ipc.constants import IPC_CLIENT_MAX_FRAME, IPC_DEFAULT_MAX_FRAME
import abstraction.facade as wire
from abstraction.facade import Scope
from abstraction.facade._resolvers import _Resolvers

RUNTIME_UNAVAILABLE = "runtime_unavailable"
RUNTIME_ENDPOINT_VARIABLE = "ABSTRACTION_RUNTIME_ENDPOINT"


def select_development(program, endpoint="", *, library=None):
    """Pair a development runtime's endpoint with its program [FAC-B5].

    The endpoint is the explicit one, else RUNTIME_ENDPOINT_VARIABLE. The
    returned ServerExpectation names the current account and the program.
    Raises ValueError when no endpoint is named or the program is relative.
    """
    import os
    endpoint = endpoint or os.environ.get(RUNTIME_ENDPOINT_VARIABLE, "")
    if not endpoint:
        raise ValueError("no development runtime named; pass an endpoint or set " + RUNTIME_ENDPOINT_VARIABLE)
    if not os.path.isabs(program):
        raise ValueError("development runtime program must be an absolute path")
    return endpoint, ServerExpectation.current_account(program, library=library)


def unsupported_platform():
    """Return "android" when this process runs on Android, otherwise None.

    "macos" (sys.platform "darwin") is a declared platform too, but returns
    None here: macOS proceeds to installed-runtime selection rather than this
    early refusal (RESOLUTION.md, "Unsupported platforms").
    """
    if sys.platform == "android" or hasattr(sys, "getandroidapilevel"):
        return "android"
    return None


class ResolutionError(RuntimeError):
    """A resolve call produced no usable service.

    status is the resolver's refusal word, invalid_resolution or
    unsupported_transport after validation, or runtime_unavailable when no
    runtime could be selected or reached. capability and contract name the
    request; looked_for names the installed runtime or the explicit endpoint.
    platform names a platform the runtime declares unsupported, and is None
    otherwise. A transport failure is chained as __cause__.
    """

    def __init__(self, status, capability=None, contract=None, looked_for=None, *, platform=None):
        message = "service resolution: " + status
        if contract is not None:
            message += ": %s (capability %s) at %s" % (contract, capability, looked_for)
        if platform is not None:
            message += ": no supported OpenAbstractions runtime exists for " + platform
        super().__init__(message)
        self.status, self.capability, self.contract, self.looked_for = status, capability, contract, looked_for
        self.platform = platform


class Binding(FrameTransport):
    """One resolved service: the transport a capability client calls through,
    and the reference naming the provider that answered (CONTRACT.md FAC-B4).

    A binding built from a caller-retained endpoint carries no reference.
    A new waiting policy or call scope keeps the selected reference.
    """

    def __init__(self, library, endpoint, *, reference=None, **options):
        super().__init__(library, endpoint, **options)
        self._reference = reference

    @property
    def reference(self):
        """The provider the runtime selected, with the capability, contract,
        guarantees, scope, transport and endpoint it answered with, or None.

        Read-only: each read returns an independent copy, and the reference
        grants nothing."""
        if self._reference is None:
            return None
        return dataclasses.replace(self._reference, guarantees=list(self._reference.guarantees))

    def with_waiting(self, *, deadline=None, cancellation=None):
        return Binding(self.library, self.endpoint.decode("utf-8"), reference=self._reference,
                       timeout=self.timeout, deadline=deadline, cancellation=cancellation,
                       max_frame=self.max_frame, server=self.server, sessions=self.sessions)

    def call_scope(self):
        deadline = _end(self.timeout, self.deadline)
        return Binding(self.library, self.endpoint.decode("utf-8"), reference=self._reference,
                       timeout=self.timeout, deadline=deadline, cancellation=self.cancellation,
                       max_frame=self.max_frame, server=self.server, sessions=self.sessions)


def reference(binding):
    """The reference the runtime returned for one resolved binding, or None.

    binding is a Binding, or a capability client the facade built from one.
    The reference names the provider that answered and grants nothing
    (CONTRACT.md FAC-B4)."""
    held = binding
    for _ in range(4):
        if isinstance(held, Binding):
            return held.reference
        following = getattr(held, "_transport", None)
        if following is None:
            following = getattr(held, "_binding", None)
        if following is None:
            return None
        held = following
    return None


def _end(timeout, deadline):
    """The caller's end for one call: its deadline, its timeout from now, or None for none (IPC-D1)."""
    if deadline is not None:
        return deadline
    return time.monotonic() + timeout if timeout else None


class Machine(_Resolvers):
    def __init__(self, endpoint=None, library=None, *, timeout=0, deadline=None,
                 cancellation=None, server=None, provider_trust=None):
        """Default discovery verifies the selected installed runtime and providers.

        timeout is seconds per call, and 0 adds no limit: the library fills none
        (IPC-D1). A call without a limit ends at the caller's cancellation or the
        connection's close.

        Explicit endpoints retain compatibility unless server is supplied.
        provider_trust may select independent configured trust for other hosts.
        On a platform the runtime declares unsupported, default discovery loads
        no native library and every resolve raises runtime_unavailable naming it.
        """
        self._platform = unsupported_platform() if endpoint is None and server is None else None
        if self._platform is not None and library is None and cancellation is None:
            if provider_trust is not None and not callable(provider_trust):
                raise ValueError("provider_trust must be callable")
            self._library = None
            self._options = dict(timeout=timeout, deadline=deadline, cancellation=cancellation)
            self._endpoint, self._server, self._provider_trust = endpoint, server, provider_trust
            return
        if library is None:
            library = cancellation._library if cancellation is not None else Library()
        if provider_trust is not None and not callable(provider_trust):
            raise ValueError("provider_trust must be callable")
        self._library = library
        self._options = dict(timeout=timeout, deadline=deadline, cancellation=cancellation)
        self._endpoint, self._server, self._provider_trust = endpoint, server, provider_trust
        # Validate options without selecting, connecting or consuming a call budget.
        FrameTransport(library, endpoint if endpoint is not None else "validation", server=server, **self._options)

    def resolve_service(self, contract, *, guarantees=(), scope: Scope = Scope.ANY, wait_ms=0):
        """Bind one exact versioned contract identity and return the Binding.

        The capability is the contract's own prefix, as the runtime's
        resolver names it. The binding carries the
        reference naming the provider that answered; the capability accessors
        in _resolvers bind the same way and construct their typed client.
        wait_ms is the longest wait one call of the service takes; a caller's
        timeout grows by wait_ms, and no timeout stays none."""
        capability, separator, profile = contract.partition("/") if isinstance(contract, str) else ("", "", "")
        if not capability or not separator or not profile or type(wait_ms) is not int or wait_ms < 0:
            raise ValueError("invalid resolution requirements")
        return self._bind(capability, contract, guarantees, scope, wait_ms)

    def _bind(self, capability, contract, guarantees, scope, wait_ms=0):
        guarantees = list(guarantees)
        if not isinstance(scope, Scope) or any(
                not isinstance(g, str) or not g for g in guarantees) or len(set(guarantees)) != len(guarantees):
            raise ValueError("invalid resolution requirements")
        if self._platform is not None:
            raise ResolutionError(RUNTIME_UNAVAILABLE, capability, contract, "the installed runtime",
                                  platform=self._platform)
        request = wire.ResolveRequest(capability=capability,
                                      contracts=[contract],
                                      guarantees=guarantees, scope=scope)
        end = _end(self._options["timeout"], self._options["deadline"])
        options = dict(self._options, deadline=end)
        server, endpoint = self._server, self._endpoint
        selected_default = False

        def resolve(waiting):
            return wire.ResolverClient(FrameTransport(self._library, endpoint, server=server,
                                                       sessions=True, **waiting)).resolve(request)

        def refused(status):
            if self._endpoint is not None:
                looked_for = "the explicit endpoint " + self._endpoint
            else:
                looked_for = "the installed runtime" + ("" if endpoint is None else " at " + endpoint)
            return ResolutionError(status, capability, contract, looked_for)
        try:
            if endpoint is None and server is None:
                server = self._library.select_runtime(**options)
                selected_default = True
            if endpoint is None:
                endpoint = self._library.runtime_endpoint()
            # The resolver endpoint serves sessions (FRAMING.md "Sessions"); the
            # shared library keeps its connection for the next resolution.
            try:
                result = resolve(options)
            except FrameError as absent:
                activate = getattr(self._library, "activate_runtime", None)
                if (not selected_default or absent.status != OPEN_IO_ERROR
                        or getattr(self._library, "_session_call", None) is None
                        or os.environ.get(RUNTIME_ENDPOINT_VARIABLE) or sys.platform == "darwin"
                        or endpoint.startswith("xpc:") or activate is None):
                    raise
                outcome = activate(server, **options)
                if outcome not in (1, 2):
                    diagnostic = ("runtime upgrade in progress" if outcome == 3 else
                                  "runtime activation refused")
                    raise FrameError(IO_ERROR, diagnostic) from absent
                # The started runtime answers within the caller's own end, or as
                # long as it answers when the caller set none (IPC-D1).
                result = resolve(options)
        except FrameError as error:
            # The caller's own cancellation stays a transport outcome.
            if error.status == CANCELLED:
                raise
            raise refused(RUNTIME_UNAVAILABLE) from error
        ref = result.reference
        if result.status != "resolved":
            if ref is not None:
                raise refused("invalid_resolution")
            raise refused(result.status)
        return self._bound(request, ref, server, end, wait_ms, refused)

    def _restore(self, contract, saved):
        """Bind a reference saved for contract again, checked against contract
        and authenticated as resolution would: under this machine's server, the
        installed runtime it selects, or its provider_trust. restore_binding calls it."""
        if not isinstance(saved, wire.ServiceReference) or not isinstance(contract, str) or "/" not in contract:
            raise ValueError("a contract and a saved ServiceReference are required")
        capability = contract.split("/", 1)[0]
        request = wire.ResolveRequest(capability=capability, contracts=[contract],
                                      guarantees=list(saved.guarantees), scope=Scope.ANY)

        def refused(status):
            return ResolutionError(status, capability, contract, "the saved reference to " + str(saved.endpoint))
        if self._platform is not None:
            raise ResolutionError(RUNTIME_UNAVAILABLE, capability, contract, "the installed runtime",
                                  platform=self._platform)
        end = _end(self._options["timeout"], self._options["deadline"])
        server = self._server
        if self._endpoint is None and server is None:
            try:
                server = self._library.select_runtime(**dict(self._options, deadline=end))
            except FrameError as error:
                if error.status == CANCELLED:
                    raise
                raise ResolutionError(RUNTIME_UNAVAILABLE, capability, contract, "the installed runtime") from error
        return self._bound(request, saved, server, end, 0, refused)

    def _bound(self, request, ref, server, end, wait_ms, refused):
        """The Binding of one reference the resolver answered or a caller saved."""
        capability, guarantees, scope = request.capability, request.guarantees, request.scope
        if (ref is None or not ref.provider or not ref.endpoint or "\0" in ref.endpoint
                or ref.capability != request.capability or ref.contract not in request.contracts
                or ref.scope not in (Scope.LOCAL, Scope.REMOTE) or (scope != Scope.ANY and ref.scope != scope)
                or len(set(ref.guarantees)) != len(ref.guarantees)
                or any(not g for g in ref.guarantees)
                or not set(guarantees).issubset(ref.guarantees)):
            raise refused("invalid_resolution")
        if ref.scope not in (Scope.LOCAL, Scope.REMOTE) or ref.transport != "oa-framed-local@1":
            raise refused("unsupported_transport")
        if self._provider_trust is not None:
            server = self._provider_trust(ref)
            if not isinstance(server, ServerExpectation):
                raise ValueError("provider_trust must return independent server expectation")
        if end is not None and time.monotonic() >= end:
            raise FrameError(TIMEOUT, "resolution deadline expired")
        return Binding(self._library, ref.endpoint, reference=ref, server=server,
                       max_frame=IPC_CLIENT_MAX_FRAME if capability == "abstraction.job" else IPC_DEFAULT_MAX_FRAME,
                       **dict(self._options, timeout=self._options["timeout"] and self._options["timeout"] + wait_ms / 1000))
