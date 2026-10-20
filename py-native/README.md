# Native Python Facade component

`abstraction-facade-native` carries the application-local Facade component for
the installed platform. `abstraction-facade-client[appmodel]` selects this
companion. The client root and generated protocol packages remain pure Python.

`abstraction_facade_native.library_path()` returns this package's fixed
`_native/abstraction_facade_appmodel.dll`,
`_native/libabstraction_facade_appmodel.dylib`, or
`_native/libabstraction_facade_appmodel.so`. An unsupported platform or missing
file raises `OSError`. The pure client binding owns loading and ABI validation.

Build an offline Windows wheel from the portable Release library:

```
py scripts/py_wheels.py --family abstraction-facade-native --version 0.8.0 --platform win_amd64 --library PATH/abstraction_facade_appmodel.dll --output OUT
```

The distribution uses platform wheel tags. Source version `0.0.0` is replaced
by the selected train version at packaging.
