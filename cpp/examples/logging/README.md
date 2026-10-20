# Resolved logging from public C++ sources

*For C++ application developers.*

Install status: source checkout only. This example fetches pinned public commits
and builds them with CMake.

This example resolves the logging sink through the
[Machine](https://openabstractions.github.io/reference.html#concept-facade.machine-client)
client, then submits a log frame. A missing resolver returns an error. The
application owns no provider files.

[sources.lock](sources.lock) pins six public GitHub revisions. They were built
with MSVC 19.51, Windows SDK 10.0.26100 and CMake 4.3.1-msvc1. They are a tested
source set, not the latest release.

## Reproduce

Copy this example directory (README, sources.lock, main.cpp and CMakeLists.txt)
into an empty working directory named `logging-example`. Requirements: Git,
CMake 3.16 or newer, a C++17 compiler and its platform SDK. The fetch commands use
a POSIX shell such as Bash, available through Git Bash on Windows. From inside
`logging-example`, fetch only the pinned public commits:

```sh
set -eu
mkdir sources
while read -r name revision; do
  git init "sources/$name"
  git -C "sources/$name" remote add origin "https://github.com/openabstractions/$name.git"
  git -C "sources/$name" fetch --depth 1 origin "$revision"
  git -C "sources/$name" checkout --detach FETCH_HEAD
  test "$(git -C "sources/$name" rev-parse HEAD)" = "$revision"
done < sources.lock
```

Set `PREFIX` once to an absolute writable path: a drive path such as
`C:/work/logging-example/prefix` on Windows, or an absolute path under your
working directory on Unix.

```sh
PREFIX="C:/work/logging-example/prefix" # edit once; on Unix use an absolute Unix path
cmake -S sources/abstraction-facade/cpp -B build/packages -DABSTRACTION_FACADE_BUILD_AGGREGATE=ON -DCMAKE_INSTALL_PREFIX="$PREFIX"
cmake --build build/packages --config Release
cmake --install build/packages --config Release
cmake -S . -B build/app -DCMAKE_PREFIX_PATH="$PREFIX"
cmake --build build/app --config Release
```

The final consumer uses installed packages only. The source set installs the
client transport and protocol libraries under the prefix and no OS service.

## Run with a compatible runtime

The operator supplies a running runtime exposing `abstraction.facade/resolver@1`
and a registered logging service implementing `abstraction.logging/sink@1`.
Set `ABSTRACTION_RUNTIME_ENDPOINT` to that runtime's bootstrap address when using
an isolated host. Run `build/app/Release/my_app.exe` with Visual Studio, or
`build/app/my_app` with a single-configuration generator.

Success means the logging frame was submitted; durable logging acknowledgement
is outside this contract. An absent bootstrap exits with an error.
