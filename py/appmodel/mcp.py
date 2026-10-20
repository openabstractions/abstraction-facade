"""Transport scheduling for the facade's shared native MCP session."""
from ._native_mcp import Server, hints, serve, serve_owned_frames, _wire, protocol_versions

__all__ = ["Server", "hints", "serve", "serve_owned_frames"]


def __getattr__(name):
    if name == "PROTOCOL_VERSIONS":
        return protocol_versions()
    raise AttributeError(name)
