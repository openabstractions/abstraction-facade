// UB9: complete common implementation and reusable Python/JavaScript surfaces.
// Ceilings raised 2026-12-05 for ruled growth since 118a5fc784: ABI3 wait handle
// (697417a698, ruling 49.9), application causes (c6fd061396, ruling 211378baa5),
// by_person and detail (a86fa11510, ruling 2026-11-27) and generated Python
// bindings (1e885a4f27).
import '../../../../abstraction-identity/javascript/test/runtime-isolation.mjs';
import assert from 'node:assert/strict';
import {createHash} from 'node:crypto';
import {existsSync, readdirSync, readFileSync} from 'node:fs';
import {fileURLToPath} from 'node:url';
import test from 'node:test';

const facade = new URL('../../../', import.meta.url);
const lines = text => text.split(/\r?\n/).length - (text.endsWith('\n') ? 1 : 0);
function files(directory, accept, recursive=false) {
  if (!existsSync(directory)) return [];
  return readdirSync(directory,{withFileTypes:true}).flatMap(entry => {
    const path=new URL(entry.name,directory);
    return entry.isDirectory() ? (recursive?files(new URL(entry.name+'/',directory),accept,true):[]) : accept(entry.name)?[path]:[];
  });
}
test('UB9: declarations, other source and complete owned source satisfy their three ceilings',t=>{
  const selected=[...files(new URL('cpp/src/',facade),name=>/\.(cpp|hpp|h)$/.test(name)),
    ...files(new URL('cpp/include/abstraction/facade/',facade),name=>/^appmodel.*\.h$/.test(name)),
    ...files(new URL('py/appmodel/',facade),name=>name.endsWith('.py')&&!name.startsWith('test_')&&name!=='personfolders.py'),
    ...files(new URL('py-native/abstraction_facade_native/',facade),name=>name.endsWith('.py'),true),
    ...files(new URL('javascript/appmodel/',facade),name=>/\.(mjs|mts|cpp|hpp|h)$/.test(name)),new URL('cpp/CMakeLists.txt',facade)];
  const relative=path=>fileURLToPath(path).slice(fileURLToPath(facade).length).replaceAll('\\','/');
  const names=new Set(selected.map(relative));
  for(const required of ['cpp/src/appmodel.cpp','cpp/src/appmodel_json.hpp','cpp/src/appmodel_lifetime.hpp','cpp/src/appmodel_mcp.cpp','cpp/src/appmodel_session.cpp',
    'cpp/include/abstraction/facade/appmodel.h','cpp/include/abstraction/facade/appmodel_mcp.h','py/appmodel/__init__.py','py/appmodel/core.py','py/appmodel/mcp.py','py/appmodel/_native_core.py','py/appmodel/_native_mcp.py',
    'py-native/abstraction_facade_native/__init__.py','javascript/appmodel/index.mjs','javascript/appmodel/index.d.mts','javascript/appmodel/mcp.mjs','javascript/appmodel/native.mjs','javascript/appmodel/addon.cpp','cpp/CMakeLists.txt'])assert(names.has(required),`omitted runtime module ${required}`);
  const counts=Object.fromEntries(selected.map(path=>[relative(path),lines(readFileSync(path,'utf8'))]));
  const rootCmake=new URL('../../CMakeLists.txt',facade);
  if(existsSync(rootCmake)){
    const block=readFileSync(rootCmake,'utf8').replaceAll('\r\n','\n').match(/if\(ABSTRACTION_BUILD_TESTS\)\n    # The canonical application-local semantics[\s\S]*?endif\(\)\n\n?/);
    assert(block,'canonical native test owner omitted');counts['workspace AppModel CMake block']=lines(block[0]);
  }
  const declarations=Object.fromEntries(['cpp/include/abstraction/facade/appmodel.h','cpp/include/abstraction/facade/appmodel_mcp.h','cpp/src/appmodel_lifetime.hpp'].map(name=>[name,counts[name]]));
  const owned=Object.values(counts).reduce((a,b)=>a+b,0), declarationLines=Object.values(declarations).reduce((a,b)=>a+b,0), other=owned-declarationLines;
  const external=new URL('../abstraction-identity/javascript/windows_delay_load.cpp',facade);
  let externalLines=0;
  if(existsSync(external)){const source=readFileSync(external);assert.equal(createHash('sha256').update(source).digest('hex'),'686162c8174b0e2edc9ae22b54c5db1c2bcf0a84870e1adb0db89e30dc2bf337','shared dependency changed; re-evaluate ownership');externalLines=lines(source.toString('utf8'));}
  t.diagnostic(JSON.stringify({declarations,declarationLines,other,owned,ceilings:{declarations:310,other:4220,complete:4530},external:{path:fileURLToPath(external),lines:externalLines,sha256:externalLines?'686162c8174b0e2edc9ae22b54c5db1c2bcf0a84870e1adb0db89e30dc2bf337':null},listed:owned+externalLines,oldOwned:3246,counts}));
  assert(declarationLines<=310,`declaration headers have ${declarationLines} physical lines`);
  assert(other<=4220,`other owned source has ${other} physical lines`);
  assert(owned<=4530,`complete owned source has ${owned} physical lines`);
});
test('FAC-M1: source imports preserve generated record boundaries',()=>{
  for(const path of files(new URL('javascript/appmodel/',facade),name=>/\.(mjs|mts)$/.test(name))){
    const text=readFileSync(path,'utf8');assert(!/internal\.mjs|_codec/.test(text),`${relativeName(path)} imports a private codec`);
    for(const[,spec]of text.matchAll(/from '([^']+)'/g))assert(spec.startsWith('./')||/^\.\.\/js\/abstraction\/facade\/(appmodel|applications|registration)\/index\.(mjs|d\.mts)$/.test(spec)||spec.startsWith('node:'),spec);
  }
});
const relativeName=path=>fileURLToPath(path);
