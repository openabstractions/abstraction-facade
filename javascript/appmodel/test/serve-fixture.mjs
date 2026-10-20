// App-owned data/callbacks for the thin stdio carrier check; no scenario interpreter.
import {createRequire} from 'node:module';
import {createAppModel,serveStdio} from '../index.mjs';
const native=createRequire(import.meta.url)(process.env.OA_APPMODEL_TEST_ADDON);
const app=createAppModel({instance:'stdio',native});
app.kind({name:'node'});
app.command({name:'node.inspect',class:'read',apply:()=>({effects:{seen:true}})});
app.context({context:'board',read:()=>({entities:[],collections:[]})});
serveStdio(app,{name:'fixture',version:'1'});
