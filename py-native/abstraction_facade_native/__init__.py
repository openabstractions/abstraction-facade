"""The platform wheel's application-local Facade component."""
from importlib.resources import files
from pathlib import Path
import sys


def library_path():
    """Return this installed wheel's fixed library; refuse an incomplete package."""
    names = {"win32": "abstraction_facade_appmodel.dll",
             "darwin": "libabstraction_facade_appmodel.dylib",
             "linux": "libabstraction_facade_appmodel.so"}
    name = names.get(sys.platform)
    if name is None:
        raise OSError("native Facade component is unavailable on this platform")
    resource = files(__package__).joinpath("_native", name)
    # Installed wheels are ordinary files; no temporary extraction or search.
    path = Path(str(resource))
    if not path.is_file():
        raise OSError("native Facade component is missing from its platform wheel")
    return path
