#pragma once
#include "fixture.hpp"
#include "appmodel_json.hpp"
#include <filesystem>
#include <fstream>
#include <sstream>
#include <set>
#include <chrono>
#include <thread>
#ifdef _WIN32
#ifndef WIN32_LEAN_AND_MEAN
#define WIN32_LEAN_AND_MEAN
#endif
#ifndef NOMINMAX
#define NOMINMAX
#endif
#include <windows.h>
#else
#include <poll.h>
#endif

// Port of the retained py/appmodel/test_shared_session.py application fixture.
// This owns test application data/effects only. Revisions, admission, projection,
// ordering, idempotency and undo conflict decisions stay in the real core.
namespace appmodel_corpus {
using Json = rec::core::Json;
inline Json parse(const std::string& raw) { return Json::parse(raw); }
inline const Json& field(const Json& v,const std::string& name) { auto p=v.get(name);if(!p)throw std::runtime_error("missing corpus field "+name);return *p; }
inline std::string text(const Json& v,const std::string& name,std::string fallback={}) { return v.member_text(name,std::move(fallback)); }
// Only application-owned mutable fixture data is reconstructed. Incoming tool
// arguments retain their original spans until substitution actually changes them.
inline void editable(Json& v) { if(v.type=='{'||v.type=='[')v.modified=true;for(auto& p:v.object)editable(p.second);for(auto& p:v.array)editable(p); }
inline Json object() { auto v=parse("{}");v.modified=true;return v; }
inline Json value(const Json& v,const std::string& name,const std::string& fallback="null") { auto p=v.get(name);return p?*p:parse(fallback); }
inline bool yes(const Json& v,const std::string& name) { auto p=v.get(name);return p&&p->raw=="true"; }
inline void require(bool condition,const std::string& message) { if(!condition)throw std::runtime_error(message); }
inline Json load(const std::filesystem::path& path) { std::ifstream in(path,std::ios::binary);if(!in)throw std::runtime_error("missing corpus "+path.string());std::ostringstream data;data<<in.rdbuf();return parse(data.str()); }
inline std::string quote(const std::string& s) {return rec::core::quote(s);}
// Waits up to ms on the core's ABI3 wait handle; true when it is signalled.
inline bool ready_within(oa_appmodel* core,long long ms) {
    uint64_t handle=0;if(oa_appmodel_wait_handle(core,&handle)!=OA_APPMODEL_OK)throw std::runtime_error("wait handle");
    if(ms<0)ms=0;
#ifdef _WIN32
    return WaitForSingleObject(reinterpret_cast<HANDLE>(static_cast<uintptr_t>(handle)),static_cast<DWORD>(ms))==WAIT_OBJECT_0;
#else
    pollfd p{static_cast<int>(handle),POLLIN,0};return poll(&p,1,static_cast<int>(ms))==1;
#endif
}

// Port of py/appmodel/test_appmodel.py schema_check: only the JSON Schema
// keywords emitted for this maintained corpus, as an independent test oracle.
// Production record validation remains in the generated codecs/core.
inline void schema_check(const Json& root,const Json& schema,const Json& value,const std::string& where="$"){
    if(auto ref=schema.get("$ref")){auto path=ref->text();const std::string prefix="#/$defs/";require(path.compare(0,prefix.size(),prefix)==0,"unsupported test schema reference "+path);schema_check(root,field(field(root,"$defs"),path.substr(prefix.size())),value,where);return;}
    auto type=text(schema,"type");bool matches=true;
    if(type=="integer")matches=value.number()&&rec::core::Decimal(value.raw).integer();
    else if(type=="number")matches=value.number();
    else if(type=="object")matches=value.type=='{';
    else if(type=="array")matches=value.type=='[';
    else if(type=="string")matches=value.type=='"';
    else if(type=="boolean")matches=value.type=='t'||value.type=='f';
    else if(type=="null")matches=value.type=='n';
    else require(type.empty(),"unsupported test schema type "+type);
    require(matches,where+" is not "+type);
    if(auto allowed=schema.get("enum")){bool found=false;for(const auto& item:allowed->array)if(rec::core::equal(value,item))found=true;require(found,where+" enum");}
    if(value.number()){if(auto minimum=schema.get("minimum"))require(rec::core::Decimal(value.raw).compare(rec::core::Decimal(minimum->raw))>=0,where+" minimum");if(auto maximum=schema.get("maximum"))require(rec::core::Decimal(value.raw).compare(rec::core::Decimal(maximum->raw))<=0,where+" maximum");}
    if(auto items=schema.get("items")){require(items->type=='{',"unsupported test schema items");for(size_t n=0;n<value.array.size();++n)schema_check(root,*items,value.array[n],where+'['+std::to_string(n)+']');}
    if(value.type=='{'){
        if(auto minimum=schema.get("minProperties"))require(rec::core::Decimal(std::to_string(value.object.size())).compare(rec::core::Decimal(minimum->raw))>=0,where+" minProperties");
        if(auto maximum=schema.get("maxProperties"))require(rec::core::Decimal(std::to_string(value.object.size())).compare(rec::core::Decimal(maximum->raw))<=0,where+" maxProperties");
        if(auto required=schema.get("required"))for(const auto& name:required->array)require(value.get(name.text())!=nullptr,where+" missing "+name.text());
        auto properties=schema.get("properties"),additional=schema.get("additionalProperties");
        for(const auto& member:value.object){auto property=properties?properties->get(member.first):nullptr;if(property)schema_check(root,*property,member.second,where+'.'+member.first);else if(additional)require(additional->raw!="false",where+" unknown "+member.first);}
    }
}
inline std::optional<Json>& envelope_schema(){static std::optional<Json> schema;return schema;}
inline void configure_envelope_schema(const std::filesystem::path& directory){
    envelope_schema()=load(directory.parent_path().parent_path()/"py"/"appmodel"/"testdata"/"Envelope.schema.json");
    const auto& root=*envelope_schema();const auto job=parse(R"({"job":{"instance":"i1","job":"j1"}})");schema_check(root,root,job);
    for(const auto& test:std::vector<std::pair<std::string,std::string>>{{"{}","minProperties"},{R"({"job":{"instance":"i1","job":"j1"},"reveal":{"context":{"instance":"i1","context":"w1","epoch":"e1"},"entities":["9"],"style":"frame"}})","maxProperties"}}){bool refused=false;try{schema_check(root,root,parse(test.first));}catch(const std::exception& error){refused=std::string(error.what()).find(test.second)!=std::string::npos;}require(refused,"Envelope schema singleton control "+test.second);}
}
inline void check_envelope(const std::string& member,const std::string& raw){
    auto envelope='{'+quote(member)+':'+raw+'}';require(envelope_schema().has_value(),"Envelope schema not configured");auto value=parse(envelope);require(value.object.size()==1,"Envelope singleton");schema_check(*envelope_schema(),*envelope_schema(),value);rec::from_json<rec::Envelope>(envelope);
}

struct Declared {
    oa_appmodel* core=nullptr;oa_appmodel_context context=0;
    Json entities,collections;std::vector<char> buffer=std::vector<char>(1048576);
    std::map<uint64_t,Json> commands;std::set<std::string> command_names;
    std::map<uint64_t,std::function<void()>> undos;uint64_t next_undo=1;
    std::optional<Json> planned;
    std::function<std::string(const std::string&,const std::string&,bool)> transport;
    std::function<bool(const oa_appmodel_event&,const std::string&)> callback_override;
    size_t callback_calls=0,setter_calls=0;
    std::string entity_bytes,collection_bytes;
    explicit Declared(const Json& application):entities(field(application,"entities")),collections(field(application,"collections")) {
        // Application fixture sources use the old host's optional label default;
        // the native projection itself always receives complete generated records.
        for(auto& entity:entities.array)if(!entity.get("label")){entity.object["label"]=parse("\"\"");entity.modified=true;}
        auto instance=text(application,"instance"),bounds=field(application,"bounds").encode(),extensions=field(application,"extensions").encode();
        ok(oa_appmodel_create(span(instance),span(bounds),span(extensions),&core,nullptr));
        try {
            for(const auto& kind:field(application,"kinds").array){auto raw=kind.encode();ok(oa_appmodel_kind(core,span(raw),nullptr));}
            uint64_t callback=100;
            for(const auto& command:field(application,"commands").array){auto spec=command;spec.modified=true;spec.object.erase("effect");auto raw=spec.encode();ok(oa_appmodel_command(core,span(raw),callback,nullptr));commands.emplace(callback++,command);command_names.insert(text(command,"name"));}
            auto name=text(field(application,"context"),"context"),title=text(field(application,"context"),"title");
            ok(oa_appmodel_context_open(core,span(name),span(title),projection(),&context,nullptr));
            for(const auto& selection:value(application,"selections","[]").array){auto raw=selection.encode();ok(oa_appmodel_select(core,context,span(raw),nullptr));}
        }catch(...){oa_appmodel_destroy(core);core=nullptr;throw;}
    }
    ~Declared(){transport={};if(core)oa_appmodel_destroy(core);}
    oa_appmodel_projection projection(){for(auto& entity:entities.array)if(!entity.get("label")){entity.object["label"]=parse("\"\"");entity.modified=true;}editable(entities);editable(collections);entity_bytes=entities.encode();collection_bytes=collections.encode();return {span(entity_bytes),span(collection_bytes)};}
    Json& entity(const std::string& id){for(auto& e:entities.array)if(text(e,"id")==id)return e;throw std::runtime_error("fixture entity "+id);}
    rec::ContextRef ref(){oa_appmodel_buffer out{buffer.data(),buffer.size(),0};ok(oa_appmodel_context_ref(core,context,&out,nullptr));return rec::from_json<rec::ContextRef>({out.data,out.size});}
    void person(const Json& step){
        if(text(step,"person")=="close"){ok(oa_appmodel_close(core,nullptr));return;}
        auto repeat=value(step,"repeat","0");size_t count=repeat.raw=="0"?1:static_cast<size_t>(std::stoull(repeat.raw));
        for(size_t n=1;n<=count;++n){auto next=field(step,"value");if(repeat.raw!="0")next=parse(quote(next.text()+std::to_string(n)));entity(text(step,"entity")).object["properties"].object[text(step,"property")]=next;ok(oa_appmodel_commit(core,context,0,projection(),nullptr));}
    }
    bool callback(const oa_appmodel_event& event,const std::string& body,bool execute=true){
        if(callback_override&&callback_override(event,body))return true;
        if(event.kind==OA_APPMODEL_READ){ok(oa_appmodel_complete_read(core,event.call,projection(),nullptr));return true;}
        if(event.kind==OA_APPMODEL_RELEASE){undos.erase(event.callback);return true;}
        if(event.kind==OA_APPMODEL_REVEAL){oa_appmodel_completion complete{};complete.projection=projection();ok(oa_appmodel_complete(core,event.call,&complete,nullptr));return true;}
        if(event.kind==OA_APPMODEL_UNDO){auto undo=undos.find(event.callback);require(undo!=undos.end(),"unknown host undo token");auto fn=std::move(undo->second);undos.erase(undo);fn();oa_appmodel_completion complete{};complete.projection=projection();const std::string effects="{}";complete.effects=span(effects);ok(oa_appmodel_complete(core,event.call,&complete,nullptr));return true;}
        if(event.kind!=OA_APPMODEL_COMMAND)return false;
        require(execute,"refused corpus call reached host callback");++callback_calls;
        const auto& command=commands.at(event.callback);auto inv=rec::from_json<rec::Invocation>(body);auto args=parse(inv.arguments);auto effect=value(command,"effect","{}");
        oa_appmodel_completion complete{};std::string outcome,reason,summary,effects="{}";
        if(auto refused=effect.get("refuse")){outcome=text(args,text(*refused,"outcome_argument"));reason=text(args,text(*refused,"reason_argument"));}
        else if(inv.mode==rec::InvokeMode::Propose&&!yes(effect,"commit_on_propose")){auto size=value(effect,"summary_bytes","0");summary=size.raw=="0"?"Set value":std::string(static_cast<size_t>(std::stoull(size.raw)),'x');}
        else if(auto set=effect.get("set")){
            const auto id=text(args,text(*set,"entity_argument")),property=text(*set,"property");auto next=field(args,text(*set,"value_argument"));
            auto& properties=entity(id).object["properties"];auto before=properties;
            std::vector<std::string> touched={property};auto plan=planned;planned.reset();
            if(plan&&plan->get("then"))touched.push_back(text(field(*plan,"then"),"property"));
            auto member=text(*set,"member");auto undo_token=next_undo++;
            if(!member.empty()){
                auto was=value(properties,property,"{}");bool absent=was.object.count(member)==0;auto old=value(was,member);
                undos[undo_token]=[this,id,property,member,absent,old]{auto& now=entity(id).object["properties"].object[property];if(absent)now.object.erase(member);else now.object[member]=old;};
                properties.object[property].object[member]=next;Json changes=object(),inner=object();inner.object[member]=next;changes.object[property]=inner;effects=changes.encode();
            }else{
                undos[undo_token]=[this,id,touched,before]{auto& now=entity(id).object["properties"];for(const auto& key:touched){auto found=before.object.find(key);if(found==before.object.end())now.object.erase(key);else now.object[key]=found->second;}};
                properties.object[property]=next;Json changes=object();changes.object[property]=next;effects=changes.encode();
            }
            complete.undo=undo_token;++setter_calls;
            if(plan){ok(oa_appmodel_commit(core,context,event.call,projection(),nullptr));for(const auto& step:value(*plan,"during","[]").array)person(step);if(auto then=plan->get("then"))entity(id).object["properties"].object[text(*then,"property")]=field(*then,"value");}
            if(yes(effect,"refuse_after_commit")||yes(effect,"commit_on_propose")){
                ok(oa_appmodel_commit(core,context,event.call,projection(),nullptr));
                if(yes(effect,"refuse_after_commit")){outcome="not_found";reason="fixture";}
                else summary="Changed while proposing";
            }
            if(yes(effect,"throw_after_set")){outcome="unknown";reason="internal";effects="{}";}
        }
        complete.outcome=span(outcome);complete.reason=span(reason);complete.summary=span(summary);complete.effects=span(effects);complete.projection=projection();ok(oa_appmodel_complete(core,event.call,&complete,nullptr));return true;
    }
    std::string request(const std::string& method,const std::string& raw,bool execute=true){
        if(transport)return transport(method,raw,execute);
        auto id=oa_appmodel_request_id(core);ok(oa_appmodel_submit(core,id,span(method),span(raw),nullptr));auto deadline=std::chrono::steady_clock::now()+std::chrono::seconds(2);
        do{oa_appmodel_event event{};oa_appmodel_buffer out{buffer.data(),buffer.size(),0};auto status=oa_appmodel_next(core,&event,&out,nullptr);if(status==OA_APPMODEL_EMPTY){std::this_thread::sleep_for(std::chrono::milliseconds(1));continue;}ok(status);std::string body(out.data,out.size);if(event.kind==OA_APPMODEL_REPLY&&event.request==id)return body;callback(event,body,execute);}while(std::chrono::steady_clock::now()<deadline);
        throw std::runtime_error("canonical corpus reply deadline");
    }
    rec::ContextSnapshot read(){return rec::from_json<rec::ContextSnapshot>(request("app_read",rec::to_json(rec::ReadRequest{ref(),{},"",1024})));}
    Json call(const std::string& tool,const Json& arguments){
        const std::map<std::string,std::string> requests={{"app_read","read"},{"app_changes","changes_request"},{"app_reveal","reveal"},{"app_undo","undo"},{"app_job","job"}};
        auto found=requests.find(tool);auto member=found==requests.end()?(command_names.count(tool)?"invocation":""):found->second;
        if(!member.empty())check_envelope(member,arguments.encode());
        auto raw=request(tool,arguments.encode());const std::map<std::string,std::string> answers={{"app_describe","description"},{"app_contexts","contexts"},{"app_read","snapshot"},{"app_changes","changes"}};
        auto answer=answers.find(tool);auto result_member=answer==answers.end()?"result":answer->second;check_envelope(result_member,raw);return parse(raw);
    }
};

inline void check_members(const Json& step){
    const std::set<std::string> tool={"tool","arguments","expect","changes","capture","during","then","reason","revision","entities","effects"},person={"person","entity","property","value","repeat"},then={"property","value"};
    auto check=[](const Json& value,const std::set<std::string>& names,const std::string& prefix){for(const auto& p:value.object)require(names.count(p.first)!=0,"unknown corpus step member "+prefix+p.first);};
    check(step,step.get("person")?person:tool,"");if(auto next=step.get("then"))check(*next,then,"then.");for(const auto& during:value(step,"during","[]").array){require(during.get("person")!=nullptr,"during: step without person");check(during,person,"during.");}
}
inline Json substitute(Json v,const std::map<std::string,Json>& captures){
    if(v.type=='"'){auto s=v.text();if(!s.empty()&&s[0]=='$')return captures.at(s.substr(1));}
    else if(v.type=='{'){v.modified=true;for(auto& p:v.object)p.second=substitute(p.second,captures);}
    else if(v.type=='['){v.modified=true;for(auto& p:v.array)p=substitute(p,captures);}
    return v;
}
inline Json pick(Json v,std::string path){size_t start=0;for(;;){auto end=path.find('.',start);auto part=path.substr(start,end-start);Json child=v.type=='['?v.array.at(static_cast<size_t>(std::stoull(part))):field(v,part);v=std::move(child);if(end==std::string::npos)return v;start=end+1;}}
inline void capture_cases(){
    const auto source=parse(R"({"contexts":[{"context":{"instance":"i1","context":"c1","epoch":3}}],"nested":{"array":[["leaf"]]}})");
    require(pick(source,"contexts.0.context.epoch").raw=="3","nested object/array capture");
    require(pick(source,"nested.array.0.0").text()=="leaf","nested array capture");
    require(field(source,"contexts").array.size()==1,"capture preserves source");
    std::cout<<"nested capture ownership PASS\n";
}
inline Json answered(Declared& app,const std::string& name,const Json& content){
    if(name=="changes")return parse(std::to_string(field(content,"changes").array.size()));
    if(name=="revision"){auto revision=text(content,"revision");return parse(quote(revision.empty()?"empty":revision==app.read().revision?"current":revision));}
    if(name=="entities"){Json ids=parse("[]");ids.modified=true;for(const auto& entity:value(content,"entities","[]").array)ids.array.push_back(field(entity,"id"));return ids;}
    return value(content,name,name=="reason"?"\"\"":"null");
}
inline void replay(Declared& app,const Json& session,const std::string& name){
    std::map<std::string,Json> captured;Json outcomes=parse("[]");outcomes.modified=true;
    for(const auto* phase:{"setup","steps"})for(const auto& step:value(session,phase,"[]").array){
        check_members(step);if(step.get("person")){app.person(step);continue;}
        app.planned=(step.get("during")||step.get("then"))?std::optional<Json>(step):std::nullopt;
        auto content=app.call(text(step,"tool"),substitute(field(step,"arguments"),captured));
        for(const auto& capture:value(step,"capture","{}").object)captured[capture.first]=pick(content,capture.second.text());
        if(std::string(phase)=="steps"){
            outcomes.array.push_back(field(content,"outcome"));
            for(const auto* member:{"changes","reason","revision","entities","effects"})if(auto expected=step.get(member)){auto got=answered(app,member,content);require(rec::core::equal(*expected,got),name+" "+text(step,"tool")+" "+member+": want "+expected->encode()+" got "+got.encode());}
        }
    }
    require(rec::core::equal(outcomes,field(session,"outcomes")),name+" outcomes: want "+field(session,"outcomes").encode()+" got "+outcomes.encode());
}
inline std::vector<std::pair<std::string,Json>> session_files(const std::filesystem::path& directory){
    std::vector<std::pair<std::string,Json>> out;std::set<std::string> required={"session.json","edges.json","answers.json"};
    for(const auto& entry:std::filesystem::directory_iterator(directory))if(entry.path().extension()==".json"){auto session=load(entry.path());if(session.get("application")&&session.get("steps")){auto name=entry.path().filename().string();required.erase(name);out.emplace_back(name,std::move(session));}}
    require(required.empty(),"missing maintained common session corpus");std::sort(out.begin(),out.end(),[](const auto& a,const auto& b){return a.first<b.first;});return out;
}
inline Json class_session(const Json& row){
    auto name="item."+text(row,"verb");bool apply=text(row,"mode")=="apply";
    std::string app=R"({"instance":"i1","extensions":["proposal"],"bounds":{"snapshot_bytes":65536,"change_bytes":65536,"retained_revisions":16,"pending_proposals":16,"calls_in_flight":16},"kinds":[{"name":"item","title":"Item","schema":{"type":"object"},"fields":[]}],"commands":[{"name":)"+quote(name)+R"(,"title":"No operation","description":"","class":)"+quote(text(row,"class"))+R"(,"input_schema":{"type":"object"},"output_schema":{"type":"object"},"targets":[],"proposable":)"+(yes(row,"proposable")?"true":"false")+R"(,"undoable":false,"idempotent":false,"long_running":false,"effect":{}}],"context":{"context":"c1","title":"C1"},"entities":[],"collections":[],"selections":[]})";
    return parse("{\"application\":"+app+R"(,"setup":[{"tool":"app_contexts","arguments":{},"capture":{"context":"contexts.0.context"}},{"tool":"app_read","arguments":{"context":"$context","entities":[],"cursor":"","limit":10},"capture":{"revision":"revision"}}],"steps":[{"tool":)"+quote(name)+R"(,"arguments":{"context":"$context","arguments":{},"mode":)"+quote(text(row,"mode"))+R"(,"expected_revision":)"+quote(apply?"$revision":"")+R"(,"idempotency_key":)"+quote(apply?"k1":"")+R"(}}],"outcomes":[)"+quote(text(row,"outcome"))+"]}");
}
// Ordinary native test plumbing: this routes events and holds host callbacks;
// it makes no revision, admission, identity or undo decision.
struct NativeFlow {
    Declared& app;std::map<uint64_t,Json> replies;std::vector<std::pair<oa_appmodel_event,std::string>> held;std::vector<oa_appmodel_event> notices;
    uint64_t send(const std::string& method,const std::string& raw){auto id=oa_appmodel_request_id(app.core);ok(oa_appmodel_submit(app.core,id,span(method),span(raw),nullptr));return id;}
    void pump(bool execute=true){for(size_t n=0;n<4096;++n){oa_appmodel_event event{};oa_appmodel_buffer out{app.buffer.data(),app.buffer.size(),0};auto status=oa_appmodel_next(app.core,&event,&out,nullptr);if(status==OA_APPMODEL_EMPTY)return;ok(status);std::string raw(out.data,out.size);if(event.kind==OA_APPMODEL_REPLY)replies.emplace(event.request,parse(raw));else if(!execute&&(event.kind==OA_APPMODEL_COMMAND||event.kind==OA_APPMODEL_READ||event.kind==OA_APPMODEL_REVEAL||event.kind==OA_APPMODEL_UNDO))held.emplace_back(event,raw);else if(!app.callback(event,raw))notices.push_back(event);}throw std::runtime_error("native semantic event bound");}
    Json receive(uint64_t id){auto deadline=std::chrono::steady_clock::now()+std::chrono::seconds(2);do{pump();auto found=replies.find(id);if(found!=replies.end()){auto result=found->second;replies.erase(found);return result;}ready_within(app.core,std::chrono::duration_cast<std::chrono::milliseconds>(deadline-std::chrono::steady_clock::now()).count());}while(std::chrono::steady_clock::now()<deadline);throw std::runtime_error("native semantic reply deadline");}
};
inline Json base_application(const std::filesystem::path& directory){auto app=field(load(directory/"session.json"),"application");editable(app);return app;}
inline void set_bound(Json& app,const std::string& name,size_t n){app.object["bounds"].object[name]=parse(std::to_string(n));}
inline std::string reference(Declared& app){return rec::to_json(app.ref());}
inline Json snapshot(Declared& app,std::vector<std::string> ids={},std::string cursor={},int limit=1024){return parse(app.request("app_read",rec::to_json(rec::ReadRequest{app.ref(),std::move(ids),std::move(cursor),limit})));}
inline std::string revision(Declared& app){return text(snapshot(app),"revision");}
inline Json changes(Declared& app,const std::string& after,int wait=0){return app.call("app_changes",parse("{\"context\":"+reference(app)+",\"after_revision\":"+quote(after)+",\"wait_ms\":"+std::to_string(wait)+'}'));}
inline Json invocation(Declared& app,const std::string& mode,const std::string& key,const std::string& expected,const std::string& args=R"({"note":"n1","text":"changed"})",const std::string& proposal={}){return parse("{\"context\":"+reference(app)+",\"arguments\":"+args+",\"mode\":"+quote(mode)+",\"expected_revision\":"+quote(expected)+",\"idempotency_key\":"+quote(key)+",\"proposal\":"+quote(proposal)+'}');}
inline void word(const Json& answer,const std::string& outcome,const std::string& reason={}){require(text(answer,"outcome")==outcome&&text(answer,"reason")==reason,"want "+outcome+"/"+reason+" got "+answer.encode());}
inline void commit(Declared& app){ok(oa_appmodel_commit(app.core,app.context,0,app.projection(),nullptr));}
inline void complete(Declared& app,const oa_appmodel_event& event,const std::string& outcome={},const std::string& reason={},uint64_t undo=0,uint64_t job=0){oa_appmodel_completion out{};const std::string effects="{}",summary="Propose";out.outcome=span(outcome);out.reason=span(reason);out.effects=span(effects);out.summary=span(summary);out.undo=undo;out.job=job;out.projection=app.projection();ok(oa_appmodel_complete(app.core,event.call,&out,nullptr));}

inline void ephemeral_case(const std::filesystem::path& directory){
    Declared app(base_application(directory));auto first=snapshot(app);auto r=text(first,"revision");
    app.entity("n1").object["properties"].object["hover"]=parse("true");
    auto live=snapshot(app,{"n1"});require(text(live,"revision")==r,"live ephemeral changed revision");
    require(field(field(live,"entities").array.at(0),"properties").get("hover")->raw=="true","read does not overlay live ephemeral value");
    require(field(live,"collections").array.empty()&&field(live,"selections").array.empty(),"named read carries collection/selection");
    commit(app);require(revision(app)==r,"ephemeral commit made a step");word(changes(app,r),"page");require(field(changes(app,r),"changes").array.empty(),"ephemeral published change");
}
inline void pages_case(const std::filesystem::path& directory){
    std::vector<std::string> failures;auto expected=[&](const Json& reply,const std::string& outcome,const std::string& reason){try{word(reply,outcome,reason);}catch(const std::exception& e){failures.push_back(e.what());std::cerr<<"page variant: "<<e.what()<<'\n';}};
    auto declared=base_application(directory);set_bound(declared,"snapshot_bytes",4096);declared.object["entities"]=parse("[]");declared.object["collections"]=parse("[]");declared.object["selections"]=parse("[]");
    for(int n=0;n<40;++n){auto id="e"+std::to_string(100+n);declared.object["entities"].array.push_back(parse("{\"id\":"+quote(id)+",\"kind\":\"note\",\"label\":\"\",\"properties\":{\"text\":"+quote(std::string((n*37)%700,'x'))+"}}"));}editable(declared);
    Declared app(declared);std::string cursor;size_t count=0,pages=0;do{auto page=snapshot(app,{},cursor);word(page,"page");require(page.raw.size()<=4096,"page exceeds snapshot bound");if(pages)require(field(page,"collections").array.empty()&&field(page,"selections").array.empty(),"later page carries collection/selection");auto size=field(page,"entities").array.size();require(size>0,"empty entity page");count+=size;++pages;cursor=text(page,"cursor");if(!cursor.empty()&&count<40){auto fuller=rec::from_json<rec::ContextSnapshot>(page.raw);fuller.entities.push_back(rec::from_json<rec::Entity>(app.entities.array.at(count).encode()));fuller.cursor=count+1<40?revision(app)+"/"+std::to_string(count+1):"";require(rec::to_json(fuller).size()>4096,"page leaves room for next entity");}}while(!cursor.empty());require(count==40&&pages>1,"pagination loses/duplicates entities");
    auto r=revision(app);for(const auto& invalid:std::vector<std::string>{"xyz",r+"/01",r+"/40",r+"/99"})expected(snapshot(app,{},invalid),"invalid","cursor");
    expected(snapshot(app,{"missing"},r+"/40"),"not_found","entity");auto first=snapshot(app,{},"",1);app.entity("e100").object["properties"].object["text"]=parse("\"new\"");commit(app);expected(snapshot(app,{"missing"},text(first,"cursor")),"conflict","cursor");expected(snapshot(app,{"missing"},"xyz"),"invalid","cursor");
    // Calibrate using the actual generated page/cursor encoding, as the old TS-2 control.
    auto exact_app=base_application(directory);set_bound(exact_app,"snapshot_bytes",4096);exact_app.object["entities"].array.resize(2);exact_app.object["collections"]=parse("[]");exact_app.object["selections"]=parse("[]");Declared exact(exact_app);auto base=snapshot(exact,{},"",1);auto old=text(field(exact.entity("n1"),"properties"),"text");exact.entity("n1").object["properties"].object["text"]=parse(quote(std::string(4096-base.raw.size()+old.size(),'x')));commit(exact);auto fit=snapshot(exact);word(fit,"page");require(fit.raw.size()==4096&&field(fit,"entities").array.size()==1,"exact byte page refused");exact.entity("n1").object["properties"].object["text"]=parse(quote(std::string(4097-base.raw.size()+old.size(),'x')));commit(exact);word(snapshot(exact),"exhausted","bound:snapshot_bytes");
    auto collection_app=base_application(directory);set_bound(collection_app,"snapshot_bytes",4096);collection_app.object["entities"]=parse("[{\"id\":\"a\",\"kind\":\"note\",\"properties\":{\"text\":"+quote(std::string(1900,'x'))+"}}]");Json ids=parse("[]");ids.modified=true;for(int n=0;n<90;++n){auto name="node-"+std::string(16-std::to_string(n).size(),'0')+std::to_string(n);ids.array.push_back(parse(quote(name)));collection_app.object["entities"].array.push_back(parse("{\"id\":"+quote(name)+",\"kind\":\"note\",\"properties\":{\"text\":\"\"}}"));}collection_app.object["collections"]=parse("[{\"parent\":\"a\",\"kind\":\"note\",\"ids\":"+ids.encode()+"}]");collection_app.object["selections"]=parse("[]");Declared collection_first(collection_app);auto first_page=snapshot(collection_first);word(first_page,"page");require(field(first_page,"entities").array.empty()&&field(first_page,"collections").array.size()==1&&text(first_page,"cursor").find("/0")!=std::string::npos,"collections-first page does not continue at zero");auto second_page=snapshot(collection_first,{},text(first_page,"cursor"));require(text(field(second_page,"entities").array.at(0),"id")=="a"&&field(second_page,"collections").array.empty(),"collection-first continuation loses first entity");
    require(failures.empty(), "page variants failed: "+std::to_string(failures.size()));
}
inline void unicode_case(const std::filesystem::path& directory){
    auto declared=base_application(directory);declared.object["entities"]=parse("[]");declared.object["collections"]=parse("[]");declared.object["selections"]=parse("[]");
    for(const auto& name:{"y","z"}){auto kind=declared.object["kinds"].array[0];kind.object["name"]=parse(quote(name));declared.object["kinds"].array.push_back(kind);}
    const std::string astral="\xf0\x9f\x98\x80",bmp="\xef\xbf\xbf";const std::vector<std::string> ids={"n1","7",astral,"10",bmp,"b"};
    for(const auto& id:ids){auto kind=id=="n1"?"y":id=="7"||id=="10"?"z":"note";declared.object["entities"].array.push_back(parse("{\"id\":"+quote(id)+",\"kind\":"+quote(kind)+",\"properties\":{\"text\":\"x\"}}"));}
    declared.object["collections"]=parse("[{\"parent\":\"b\",\"kind\":\"z\",\"ids\":[\"7\"]},{\"parent\":\"\",\"kind\":\"z\",\"ids\":[\"10\"]},{\"parent\":\"b\",\"kind\":\"y\",\"ids\":[\"n1\"]},{\"parent\":\"\",\"kind\":\"note\",\"ids\":["+quote(astral)+"]}]");
    for(const auto& view:std::vector<std::string>{astral,"canvas",bmp,"Z"})declared.object["selections"].array.push_back(parse("{\"view\":"+quote(view)+",\"entities\":[],\"focus\":\"\"}"));
    editable(declared);Declared app(declared);auto page=snapshot(app);std::vector<std::string> got;for(const auto& e:field(page,"entities").array)got.push_back(text(e,"id"));require(got==std::vector<std::string>({"10","7","b","n1",bmp,astral}),"entities not code-point ordered");
    std::vector<std::pair<std::string,std::string>> collections;for(const auto& row:field(page,"collections").array)collections.emplace_back(text(row,"parent"),text(row,"kind"));require(collections==std::vector<std::pair<std::string,std::string>>({{"","note"},{"","z"},{"b","y"},{"b","z"}}),"collections not parent/kind ordered");got.clear();for(const auto& selection:field(page,"selections").array)got.push_back(text(selection,"view"));require(got==std::vector<std::string>({"Z","canvas",bmp,astral}),"selections not code-point ordered");
    auto named=snapshot(app,{"n1","7","n1"});got.clear();for(const auto& e:field(named,"entities").array)got.push_back(text(e,"id"));require(got==std::vector<std::string>({"n1","7","n1"}),"named read reordered/deduplicated");
}
inline void waits_case(const std::filesystem::path& directory){
    auto declared=base_application(directory);set_bound(declared,"retained_revisions",16);Declared app(declared);NativeFlow flow{app};auto r=revision(app);auto raw=[&](int wait){return "{\"context\":"+reference(app)+",\"after_revision\":"+quote(r)+",\"wait_ms\":"+std::to_string(wait)+'}';};
    auto started=std::chrono::steady_clock::now();auto id=flow.send("app_changes",raw(1000));flow.pump();require(!flow.replies.count(id),"wait answered before change");app.person(parse(R"({"person":"set","entity":"n1","property":"text","value":"wake"})"));auto reply=flow.receive(id);word(reply,"page");require(field(reply,"changes").array.size()==1&&std::chrono::steady_clock::now()-started<std::chrono::seconds(1),"waiting change not prompt");
    auto exact=revision(app);for(int i=0;i<16;++i)app.person(parse("{\"person\":\"set\",\"entity\":\"n1\",\"property\":\"text\",\"value\":"+quote(std::to_string(i))+'}'));require(field(changes(app,exact),"changes").array.size()==16,"retained boundary loses step");word(changes(app,r),"gap","after_revision");r=revision(app);auto quiet=flow.send("app_changes",raw(20));auto empty=flow.receive(quiet);word(empty,"page");require(field(empty,"changes").array.empty(),"quiet wait creates change");auto closing=flow.send("app_changes",raw(1000));flow.pump();ok(oa_appmodel_close(app.core,nullptr));word(flow.receive(closing),"unavailable","closed");
    declared=base_application(directory);set_bound(declared,"change_bytes",1024);Declared wide(declared);auto before=revision(wide);wide.entity("n1").object["properties"].object["text"]=parse(quote(std::string(2000,'x')));commit(wide);word(changes(wide,before),"gap","after_revision");
}
inline void proposal_case(const std::filesystem::path& directory){
    auto declared=base_application(directory);set_bound(declared,"pending_proposals",2);Declared app(declared);auto r=revision(app);auto one=app.call("note.set_text",invocation(app,"propose","",""));auto two=app.call("note.set_text",invocation(app,"propose","",""));word(one,"proposed");word(two,"proposed");word(app.call("note.set_text",invocation(app,"propose","","")),"exhausted","bound:pending_proposals");
    auto p=text(one,"proposal");ok(oa_appmodel_end_proposal(app.core,app.context,span(p),nullptr));NativeFlow flow{app};auto id=oa_appmodel_request_id(app.core);auto second=text(two,"proposal");ok(oa_appmodel_apply_proposal(app.core,app.context,id,span(second),nullptr));word(flow.receive(id),"applied");require(revision(app)!=r,"person proposal apply has no step");word(app.call("note.set_text",invocation(app,"propose","","")),"proposed");ok(oa_appmodel_replace(app.core,app.context,app.projection(),nullptr));oa_appmodel_buffer a{},b{},c{};require(oa_appmodel_proposal_at(app.core,app.context,0,&a,&b,&c,nullptr)==OA_APPMODEL_EMPTY,"epoch preserves proposal");
    Declared refused(field(load(directory/"answers.json"),"application"));auto no_row=[&]{oa_appmodel_buffer command{},input{},result{};require(oa_appmodel_proposal_at(refused.core,refused.context,0,&command,&input,&result,nullptr)==OA_APPMODEL_EMPTY,"refused propose retained a proposal");};
    auto summary=refused.call("node.set_sampler_wordy",invocation(refused,"propose","","",R"({"node":"7","value":3})"));word(summary,"unknown","internal");no_row();
    for(const auto& outcome:{"invalid","not_found","conflict","unsupported","exhausted","stale"}){auto answer=refused.call("node.refuse_proposal",invocation(refused,"propose","","","{\"outcome\":"+quote(outcome)+",\"reason\":\"application\"}"));word(answer,std::string(outcome)=="stale"?"unknown":outcome,std::string(outcome)=="stale"?"internal":"application");no_row();}
}
inline void key_case(const std::filesystem::path& directory){
    auto declared=base_application(directory);set_bound(declared,"calls_in_flight",1);Declared app(declared);NativeFlow flow{app};auto input=invocation(app,"apply","one",revision(app));auto first=flow.send("note.set_text",input.encode());flow.pump(false);require(flow.held.size()==1,"missing first keyed callback");auto repeat=flow.send("note.set_text",input.encode());flow.pump(false);require(flow.held.size()==1,"concurrent same key runs twice");app.callback(flow.held[0].first,flow.held[0].second);auto a=flow.receive(first),b=flow.receive(repeat);require(rec::core::equal(a,b)&&app.setter_calls==1,"same key differs/effects twice");auto reordered=input;editable(reordered);reordered.object["arguments"]=parse(R"({"text":"changed","note":"n1"})");word(app.call("note.set_text",reordered),"invalid","idempotency_key");
    auto r=revision(app);auto waiting=flow.send("app_changes","{\"context\":"+reference(app)+",\"after_revision\":"+quote(r)+",\"wait_ms\":1000}");flow.pump();require(rec::core::equal(app.call("note.set_text",input),a),"recorded key checked after calls_in_flight");auto oversized=invocation(app,"apply",std::string(129,'k'),r);word(app.call("note.set_text",oversized),"exhausted","bound:calls_in_flight");app.person(parse(R"({"person":"set","entity":"n2","property":"text","value":"wake"})"));word(flow.receive(waiting),"page");word(app.call("note.set_text",oversized),"invalid","idempotency_key");
    auto spend=base_application(directory);auto& spec=spend.object["commands"].array[0];spec.object["class"]=parse("\"spend\"");spec.object["proposable"]=parse("false");spec.object["undoable"]=parse("false");spec.object["input_schema"]=parse("{}");Declared refused(spend);NativeFlow shared{refused};auto attempt=invocation(refused,"apply","unrecorded","","{}");auto one=shared.send("note.set_text",attempt.encode());shared.pump(false);require(shared.held.size()==1,"unrecorded first callback");auto different=attempt;editable(different);different.object["arguments"]=parse(R"({"a":1})");word(shared.receive(shared.send("note.set_text",different.encode())),"invalid","idempotency_key");auto two=shared.send("note.set_text",attempt.encode());shared.pump(false);require(shared.held.size()==1,"unrecorded concurrent repeat executed");complete(refused,shared.held[0].first,"exhausted","bound:x");auto first_answer=shared.receive(one),second_answer=shared.receive(two);word(first_answer,"exhausted","bound:x");require(rec::core::equal(first_answer,second_answer),"unrecorded waiters differ");auto later=shared.send("note.set_text",attempt.encode());shared.pump(false);require(shared.held.size()==2,"exhausted key was permanently recorded");complete(refused,shared.held[1].first,"exhausted","bound:x");word(shared.receive(later),"exhausted","bound:x");
}
inline void projection_case(const std::filesystem::path& directory){
    for(const auto& bad:{R"({"parent":"","kind":"missing","ids":["n1"]})",R"({"parent":"","kind":"note","ids":["missing"]})",R"({"parent":"missing","kind":"note","ids":["n1"]})"}){Declared app(base_application(directory));auto before=revision(app);app.collections=parse('['+std::string(bad)+']');oa_appmodel_error error{};require(oa_appmodel_commit(app.core,app.context,0,app.projection(),&error)!=OA_APPMODEL_OK,"invalid collection commits");app.collections=parse("[]");require(revision(app)==before,"invalid collection publishes step");commit(app);}
    auto declared=base_application(directory);declared.object["entities"]=parse(R"([{"id":"__proto__","kind":"note","properties":{"text":"a","constructor":2}},{"id":"constructor","kind":"note","properties":{"text":"b"}},{"id":"toString","kind":"note","properties":{"text":"c"}}])");declared.object["kinds"].array[0].object["schema"]=parse(R"({"type":"object"})");declared.object["collections"]=parse("[]");declared.object["selections"]=parse("[]");
    const auto inherited=parse(R"({"__proto__":{"safe":1},"constructor":2,"toString":3})");for(auto& entity:declared.object["entities"].array)entity.object["properties"]=inherited;
    Declared app(declared);auto first=snapshot(app);require(field(first,"entities").array.size()==3,"opaque IDs lost");for(const auto& entity:field(first,"entities").array)require(rec::core::equal(field(entity,"properties"),inherited),"inherited property key lost");
    for(const auto& parent:{"__proto__","constructor","toString"})app.collections.array.push_back(parse("{\"parent\":"+quote(parent)+",\"kind\":\"note\",\"ids\":[\"__proto__\",\"constructor\",\"toString\"]}"));commit(app);require(field(snapshot(app),"collections").array.size()==3,"inherited parent keys lost");auto named=snapshot(app,{"toString","constructor","__proto__"});require(text(field(named,"entities").array[0],"id")=="toString"&&field(named,"collections").array.empty(),"inherited named read order");
    auto r=revision(app);app.entity("__proto__").object["properties"].object["constructor"]=parse("4");commit(app);auto batch=changes(app,r);require(field(batch,"changes").array.size()==1&&field(batch,"changes").array[0].get("patch")->encode().find("/entities/__proto__/properties/constructor")!=std::string::npos,"opaque-key patch lost");
}
inline void collection_case(const std::filesystem::path& directory){
    std::vector<std::string> failures;auto check=[&](bool ok,const std::string& message){if(!ok){failures.push_back(message);std::cerr<<message<<'\n';}};
    for(bool delta:{false,true}){auto declared=base_application(directory);if(!delta)declared.object["extensions"]=parse(R"(["proposal","undo"])");declared.object["collections"].array[0].object["ids"]=parse(R"(["n3","n1","n2"])");Declared app(declared);auto r=revision(app);app.collections.array[0].object["ids"]=parse(R"(["n1","n2","n3"])");commit(app);auto batch=changes(app,r);auto patch=field(field(batch,"changes").array.at(0),"patch");auto expected=delta?parse(R"([{"op":"move","from":"/collections//note/0","path":"/collections//note/2"}])"):parse(R"([{"op":"replace","path":"/collections//note","value":["n1","n2","n3"]}])");check(rec::core::equal(patch,expected),"collection_delta move/replace mismatch: "+patch.encode());}
    Declared app(base_application(directory));auto r=revision(app);app.entities.array.erase(app.entities.array.begin());app.entities.array.push_back(parse(R"({"id":"n4","kind":"note","properties":{"text":"d"}})"));app.collections.array[0].object["ids"]=parse(R"(["n2","n3","n4"])");commit(app);auto batch=changes(app,r);Json ops=parse("[]");ops.modified=true;for(const auto& op:field(field(batch,"changes").array[0],"patch").array)if(text(op,"path").find("/collections")==0)ops.array.push_back(op);check(rec::core::equal(ops,parse(R"([{"op":"remove","path":"/collections//note/0"},{"op":"add","path":"/collections//note/2","value":"n4"}])")),"two collection operations do not reconstruct next collection");
    r=revision(app);app.collections.array.push_back(parse(R"({"parent":"n2","kind":"note","ids":["n3"]})"));commit(app);batch=changes(app,r);check(rec::core::equal(field(field(batch,"changes").array[0],"patch"),parse(R"([{"op":"add","path":"/collections/n2","value":{"note":["n3"]}}])")),"new parent collection is not one add");
    require(failures.empty(), "collection patch variants failed: "+std::to_string(failures.size()));
}
inline void jobs_case(const std::filesystem::path& directory){
    auto declared=base_application(directory);declared.object["extensions"].array.push_back(parse("\"async\""));auto& spec=declared.object["commands"].array[0];spec.object["class"]=parse("\"spend\"");spec.object["proposable"]=parse("false");spec.object["long_running"]=parse("true");spec.object["undoable"]=parse("false");Declared app(declared);std::vector<uint64_t> jobs;std::vector<std::string> ids;
    app.callback_override=[&](const auto& event,const auto&){if(event.kind!=OA_APPMODEL_COMMAND)return false;uint64_t job=0;oa_appmodel_buffer out{app.buffer.data(),app.buffer.size(),0};ok(oa_appmodel_job_start(app.core,app.context,&job,&out,nullptr));jobs.push_back(job);ids.emplace_back(out.data,out.size);complete(app,event,{}, {},0,job);return true;};
    auto queue=[&](const std::string& key){auto result=app.call("note.set_text",invocation(app,"apply",key,revision(app)));word(result,"accepted");require(text(result,"job")==ids.back(),"job handle/result mismatch");return result;};
    auto query=[&](const std::string& instance,const std::string& id){return app.call("app_job",parse("{\"instance\":"+quote(instance)+",\"job\":"+quote(id)+'}'));};
    queue("j1");word(query("i1",ids[0]),"accepted");ok(oa_appmodel_replace(app.core,app.context,app.projection(),nullptr));word(query("i1",ids[0]),"accepted");const std::string effects=R"({"images":["out.png"]})",empty;ok(oa_appmodel_job_finish(app.core,jobs[0],span(effects),span(empty),nullptr));auto done=query("i1",ids[0]);word(done,"applied");require(rec::core::equal(field(done,"effects"),parse(effects)),"job effects lost");queue("j2");const std::string cancelled="cancelled";ok(oa_appmodel_job_finish(app.core,jobs[1],span(empty),span(cancelled),nullptr));word(query("i1",ids[1]),"failed","cancelled");word(query("other",ids[0]),"stale","instance");word(query("i1","absent"),"not_found","job");ok(oa_appmodel_close(app.core,nullptr));word(query("other",ids[0]),"stale","instance");word(query("i1",ids[0]),"unavailable","closed");word(query("i1","absent"),"unavailable","closed");for(auto job:jobs)ok(oa_appmodel_job_release(app.core,job,nullptr));
}
inline void completion_case(const std::filesystem::path& directory){
    for(const auto& cls:{"read","reveal","edit"}){auto declared=base_application(directory);auto& spec=declared.object["commands"].array[0];spec.object["class"]=parse(quote(cls));spec.object["proposable"]=parse("false");spec.object["undoable"]=parse(std::string(cls)=="edit"?"true":"false");Declared app(declared);auto before=revision(app);app.callback_override=[&](const auto& event,const auto&){if(event.kind!=OA_APPMODEL_COMMAND)return false;app.entity("n1").object["properties"].object["text"]=parse("\"changed\"");complete(app,event);return true;};auto input=invocation(app,"apply","defect",std::string(cls)=="edit"?before:"");auto result=app.call("note.set_text",input);word(result,"unknown","internal");require(text(result,"undo_group").empty()&&revision(app)!=before,"defect loses step/issues undo");require(rec::core::equal(app.call("note.set_text",input),result),"defect replay differs");require(field(changes(app,before),"changes").array.size()==1,"defect step not retained");}
    for(const auto& refused:{"unknown","stale","forbidden","not_permitted","refused","unavailable","failed","banana"}){Declared app(base_application(directory));app.callback_override=[&](const auto& event,const auto&){if(event.kind!=OA_APPMODEL_COMMAND)return false;complete(app,event,refused,"application");return true;};auto input=invocation(app,"apply","refuse",revision(app));word(app.call("note.set_text",input),"unknown","internal");}
    // An unchanged undoable edit needs no undo, even when a person edited meanwhile.
    Declared unchanged(base_application(directory));unchanged.callback_override=[&](const auto& event,const auto&){if(event.kind!=OA_APPMODEL_COMMAND)return false;unchanged.person(parse(R"({"person":"set","entity":"n2","property":"text","value":"person"})"));complete(unchanged,event);return true;};auto answer=unchanged.call("note.set_text",invocation(unchanged,"apply","same",revision(unchanged)));word(answer,"applied");require(text(answer,"undo_group").empty(),"unchanged edit demands undo");
    for(bool bad_kind:{false,true}){Declared broken(base_application(directory));auto before=revision(broken);broken.callback_override=[&](const auto& event,const auto&){if(event.kind!=OA_APPMODEL_COMMAND)return false;if(bad_kind)broken.entity("n1").object["kind"]=parse("\"zebra\"");else broken.entity("n1").object["properties"].object["text"]=parse("3");complete(broken,event);return true;};word(broken.call("note.set_text",invocation(broken,"apply","broken",before)),"unknown","internal");broken.entity("n1").object["kind"]=parse("\"note\"");broken.entity("n1").object["properties"].object["text"]=parse("\"a\"");require(revision(broken)==before,"bad callback projection publishes step");}
    for(const auto& mode:{"apply","propose"}){Declared broken(base_application(directory));broken.callback_override=[&](const auto& event,const auto&){if(event.kind!=OA_APPMODEL_COMMAND)return false;complete(broken,event,"unknown","internal");return true;};word(broken.call("note.set_text",invocation(broken,mode,std::string(mode)=="apply"?"exception":"",std::string(mode)=="apply"?revision(broken):"")),"unknown","internal");}
    {Declared broken(base_application(directory));int runs=0;auto before=revision(broken);broken.callback_override=[&](const auto& event,const auto&){if(event.kind!=OA_APPMODEL_COMMAND)return false;++runs;broken.entity("n1").object["properties"].object["text"]=parse("\"step\"");ok(oa_appmodel_commit(broken.core,broken.context,event.call,broken.projection(),nullptr));complete(broken,event,"unavailable","busy");return true;};auto input=invocation(broken,"apply","unknown-step",before);auto result=broken.call("note.set_text",input);word(result,"unknown","internal");require(revision(broken)!=before&&field(changes(broken,before),"changes").array.size()==1,"unknown callback loses committed step");require(rec::core::equal(broken.call("note.set_text",input),result)&&runs==1,"unknown callback repeats effect");}
    {Declared broken(base_application(directory));uint64_t job=0;broken.callback_override=[&](const auto& event,const auto&){if(event.kind!=OA_APPMODEL_COMMAND)return false;oa_appmodel_buffer id{broken.buffer.data(),broken.buffer.size(),0};ok(oa_appmodel_job_start(broken.core,broken.context,&job,&id,nullptr));complete(broken,event,{}, {},0,job);return true;};auto result=broken.call("note.set_text",invocation(broken,"apply","unexpected-job",revision(broken)));word(result,"unknown","internal");require(text(result,"job").empty(),"non-long-running command exposes job");const std::string effects="{}",empty;ok(oa_appmodel_job_finish(broken.core,job,span(effects),span(empty),nullptr));ok(oa_appmodel_job_release(broken.core,job,nullptr));}
}
// FAC-M11: an application's cause. An app: reason passes through an
// application's refusal, its unknown included; an unknown without an app:
// reason stays the core's unknown/internal. The detail beside it travels in
// the MCP answer's _meta (mcp.cpp detail_negotiation).
inline void complete_cause(Declared& app,const oa_appmodel_event& event,const std::string& outcome,const std::string& reason,const std::string& detail){
    oa_appmodel_completion out{};const std::string effects="{}";out.outcome=span(outcome);out.reason=span(reason);out.effects=span(effects);out.detail=span(detail);out.projection=app.projection();ok(oa_appmodel_complete(app.core,event.call,&out,nullptr));
}
inline void cause_case(const std::filesystem::path& directory){
    const std::string sentence="The page threw a TypeError while editing the canvas.";
    struct Row{std::string outcome,reason,detail,want_outcome,want_reason,want_detail;};
    const std::vector<Row> rows={
        {"unknown","app:page_error",sentence,"unknown","app:page_error",sentence},
        {"invalid","app:page_error",sentence,"invalid","app:page_error",sentence},
        {"unknown","page_error",sentence,"unknown","internal",""},
        {"invalid","entity",sentence,"invalid","entity",""},
        {"unknown","app:Page",sentence,"unknown","internal",""},
        {"unknown","app:page_error","line\nbreak","unknown","app:page_error",""},
        {"unknown","app:page_error",std::string(257,'a'),"unknown","app:page_error",""},
        {"unknown","app:page_error","\xc2\x85","unknown","app:page_error",""},
        {"unknown","app:page_error","\xff","unknown","app:page_error",""}};
    int n=0;
    for(const auto& row:rows){
        Declared app(base_application(directory));
        app.callback_override=[&](const auto& event,const auto&){if(event.kind!=OA_APPMODEL_COMMAND)return false;complete_cause(app,event,row.outcome,row.reason,row.detail);return true;};
        auto answer=app.call("note.set_text",invocation(app,"apply","cause"+std::to_string(n++),revision(app)));
        word(answer,row.want_outcome,row.want_reason);require(text(answer,"detail").empty(),"a record carries detail");
    }
    // A context closed with a cause reads unavailable with it, a call in
    // flight included; a plain close keeps not_found/context.
    {Declared app(base_application(directory));NativeFlow flow{app};auto before=revision(app);auto ref=reference(app);
        auto held=flow.send("note.set_text",invocation(app,"apply","in-flight",before).encode());flow.pump(false);require(flow.held.size()==1,"cause callback missing");
        oa_appmodel_error e{};const std::string cause=R"({"reason":"app:page_unresponsive","detail":"The page stopped answering while editing the canvas."})";
        ok(oa_appmodel_context_close_cause(app.core,app.context,span(cause),nullptr));
        require(oa_appmodel_context_close_cause(app.core,app.context,span(cause),&e)==OA_APPMODEL_INVALID,"a closed context was closed again");
        flow.pump(false);complete(app,flow.held[0].first);
        word(flow.receive(held),"unavailable","app:page_unresponsive");
        word(app.call("note.set_text",invocation(app,"apply","later",before)),"unavailable","app:page_unresponsive");
        word(parse(app.request("app_read","{\"context\":"+ref+",\"entities\":[],\"cursor\":\"\",\"limit\":10}")),"unavailable","app:page_unresponsive");
        word(app.call("app_changes",parse("{\"context\":"+ref+",\"after_revision\":"+quote(before)+",\"wait_ms\":0}")),"unavailable","app:page_unresponsive");}
    // The core keeps the 64 latest causes; the oldest then reads not_found.
    {Declared app(base_application(directory));const auto first=reference(app);
        const std::string cause=R"({"reason":"app:page_unresponsive"})";ok(oa_appmodel_context_close_cause(app.core,app.context,span(cause),nullptr));
        std::string second;
        for(int k=0;k<64;++k){oa_appmodel_context next=0;const std::string name="c"+std::to_string(k),title;ok(oa_appmodel_context_open(app.core,span(name),span(title),app.projection(),&next,nullptr));
            oa_appmodel_buffer out{app.buffer.data(),app.buffer.size(),0};ok(oa_appmodel_context_ref(app.core,next,&out,nullptr));if(k==0)second=std::string(out.data,out.size);
            ok(oa_appmodel_context_close_cause(app.core,next,span(cause),nullptr));}
        word(parse(app.request("app_read","{\"context\":"+first+",\"entities\":[],\"cursor\":\"\",\"limit\":10}")),"not_found","context");
        word(parse(app.request("app_read","{\"context\":"+second+",\"entities\":[],\"cursor\":\"\",\"limit\":10}")),"unavailable","app:page_unresponsive");}
    // Fail open: a malformed detail is dropped and the context closes with
    // the reason; a reason without app: closes it as context_close does.
    {Declared app(base_application(directory));auto ref=reference(app);
        const std::string cause=R"({"reason":"app:page_error","detail":")"+std::string(300,'x')+R"("})";ok(oa_appmodel_context_close_cause(app.core,app.context,span(cause),nullptr));
        word(parse(app.request("app_read","{\"context\":"+ref+",\"entities\":[],\"cursor\":\"\",\"limit\":10}")),"unavailable","app:page_error");}
    {Declared app(base_application(directory));auto ref=reference(app);
        const std::string bad=R"({"reason":"page_unresponsive"})";ok(oa_appmodel_context_close_cause(app.core,app.context,span(bad),nullptr));
        word(parse(app.request("app_read","{\"context\":"+ref+",\"entities\":[],\"cursor\":\"\",\"limit\":10}")),"not_found","context");}
    {Declared app(base_application(directory));
        struct InvalidCause { std::string body, error; };
        const InvalidCause invalid[] = {
            {R"([])", "cause"},
            {R"({"detail":"missing reason"})", "cause"},
            {R"({"reason":null})", "cause"},
            {R"({"reason":"app:page_error","detail":null})", "cause"},
            {R"({"reason":"app:page_error","other":"unknown member"})", "cause"},
            {R"({"reason":null,"detail":"first","detail":"again"})", "duplicate_key"},
        };
        for (const auto& item : invalid) {
            oa_appmodel_error error{};
            require(oa_appmodel_context_close_cause(app.core, app.context, span(item.body), &error) == OA_APPMODEL_INVALID,
                    "invalid close cause was accepted");
            require(error.word && item.error == error.word, "close cause reported a different refusal");
            word(snapshot(app), "page");
        }
    }
    {Declared app(base_application(directory));auto ref=reference(app);ok(oa_appmodel_context_close(app.core,app.context,nullptr));
        word(parse(app.request("app_read","{\"context\":"+ref+",\"entities\":[],\"cursor\":\"\",\"limit\":10}")),"not_found","context");}
}
inline void blind_completion_case(const std::filesystem::path& directory){
    // Q5: closing without replacement fences the late completion before projection.
    {Declared app(base_application(directory));NativeFlow flow{app};auto before=revision(app);
        auto request=flow.send("note.set_text",invocation(app,"apply","close-only",before).encode());flow.pump(false);require(flow.held.size()==1,"close callback missing");
        ok(oa_appmodel_context_close(app.core,app.context,nullptr));flow.pump(false);flow.notices.clear();
        app.entity("n1").object["properties"].object["text"]=parse("\"late change\"");complete(app,flow.held[0].first,{}, {},991);
        auto answer=flow.receive(request);word(answer,"not_found","context");require(text(answer,"revision").empty()&&text(answer,"proposal").empty()&&text(answer,"undo_group").empty(),"late closed completion carries state");
        for(const auto& notice:flow.notices)require(notice.kind!=OA_APPMODEL_UPDATED&&notice.kind!=OA_APPMODEL_PROPOSALS,"late close completion published a step/proposal");}
    // Q9/Q12: own committed steps stay, while refusals and evaluations issue no handles.
    for(const auto& variant:{"refuse","mode","class"}){
        auto declared=base_application(directory);if(std::string(variant)=="class"){auto& spec=declared.object["commands"].array[0];spec.object["class"]=parse("\"propose\"");spec.object["undoable"]=parse("false");spec.object["proposable"]=parse("false");}
        Declared app(declared);auto before=revision(app);size_t calls=0;
        app.callback_override=[&](const auto& event,const auto&){if(event.kind!=OA_APPMODEL_COMMAND)return false;++calls;app.entity("n1").object["properties"].object["text"]=parse("\"committed defect\"");ok(oa_appmodel_commit(app.core,app.context,event.call,app.projection(),nullptr));complete(app,event,std::string(variant)=="refuse"?"not_found":"",std::string(variant)=="refuse"?"fixture":"",992);return true;};
        auto input=invocation(app,std::string(variant)=="mode"?"propose":"apply",std::string(variant)=="refuse"?"refuse-commit":"",std::string(variant)=="refuse"?before:"");
        auto answer=app.call("note.set_text",input);word(answer,"unknown","internal");require(text(answer,"proposal").empty()&&text(answer,"undo_group").empty(),"defective call issued a handle");
        oa_appmodel_buffer command{},arguments{},summary{};require(oa_appmodel_proposal_at(app.core,app.context,0,&command,&arguments,&summary,nullptr)==OA_APPMODEL_EMPTY,"defective evaluation retained proposal");
        require(field(changes(app,before),"changes").array.size()==1&&revision(app)!=before,"committed defect lost its step");
        if(std::string(variant)=="refuse")require(rec::core::equal(app.call("note.set_text",input),answer)&&calls==1,"refusal replay repeated effect");
    }
}

inline void blind_bounds_case(const std::filesystem::path& directory){
    for(const auto& limits:std::vector<std::pair<int,int>>{{4096,1024},{262144,262144},{4095,1024},{262145,1024},{4096,1023},{4096,262145}}){
        auto bounds=rec::to_json(rec::ContextBounds{limits.first,limits.second,16,16,16});const std::string instance="bounds-fixture",extensions="[]";oa_appmodel* core=nullptr;oa_appmodel_error error{};
        auto status=oa_appmodel_create(span(instance),span(bounds),span(extensions),&core,&error);bool valid=limits.first>=4096&&limits.first<=262144&&limits.second>=1024&&limits.second<=262144;
        if(valid){require(status==OA_APPMODEL_OK,"valid context bounds refused");ok(oa_appmodel_destroy(core));}else require(status==OA_APPMODEL_INVALID&&std::string(error.word)=="bounds"&&!core,"context bounds range not enforced");
    }
    {Declared app(base_application(directory));auto kind=rec::to_json(rec::Kind{"empty_field","Empty","{}",{{"",rec::FieldRole::Secret}}});oa_appmodel_error error{};
        require(oa_appmodel_kind(app.core,span(kind),&error)==OA_APPMODEL_INVALID&&std::string(error.word)=="fields","empty field name admitted");}
    for(size_t snapshot_bytes:{size_t(65536),size_t(4096)}){
        auto declared=base_application(directory);set_bound(declared,"snapshot_bytes",snapshot_bytes);Declared app(declared);auto start=revision(app);std::vector<std::string> revisions;
        for(char letter:{'a','b','c'}){app.entity("n1").object["properties"].object["text"]=parse(quote(std::string(40000,letter)));commit(app);revisions.push_back(text(changes(app,""),"revision"));}
        auto after=start;
        for(const auto& revision:revisions){auto page=changes(app,after);word(page,"page");require(field(page,"changes").array.size()==1&&text(page,"revision")==revision,"bounded changes skipped/aggregated steps or named current revision");after=revision;}
        auto quiet=changes(app,after);require(field(quiet,"changes").array.empty()&&text(quiet,"revision")==after,"quiet changes cursor changed");
    }
}

inline void blind_result_case(const std::filesystem::path& directory){
    auto declared=base_application(directory);auto& spec=declared.object["commands"].array[0];spec.object["class"]=parse("\"read\"");spec.object["undoable"]=parse("false");spec.object["proposable"]=parse("false");
    Declared app(declared);auto before=revision(app);rec::CommandResult expected{};expected.outcome=rec::CommandOutcome::Applied;expected.revision=before;expected.effects="{\"blob\":\"\"}";
    auto overhead=rec::to_json(expected).size();std::string effects="{\"blob\":"+quote(std::string(262144-overhead,'x'))+'}';
    app.callback_override=[&](const auto& event,const auto&){if(event.kind!=OA_APPMODEL_COMMAND)return false;oa_appmodel_completion out{};out.effects=span(effects);out.projection=app.projection();ok(oa_appmodel_complete(app.core,event.call,&out,nullptr));return true;};
    auto answer=app.call("note.set_text",invocation(app,"apply","",""));word(answer,"applied");require(answer.raw.size()==262144,"result boundary fixture size");
    effects.insert(effects.size()-2,1,'x');word(app.call("note.set_text",invocation(app,"apply","","")),"unknown","internal");
    {Declared changed(base_application(directory));auto start=revision(changed);changed.callback_override=[&](const auto& event,const auto&){if(event.kind!=OA_APPMODEL_COMMAND)return false;changed.entity("n1").object["properties"].object["text"]=parse("\"step before overflow\"");ok(oa_appmodel_commit(changed.core,changed.context,event.call,changed.projection(),nullptr));oa_appmodel_completion out{};out.effects=span(effects);out.undo=993;out.projection=changed.projection();ok(oa_appmodel_complete(changed.core,event.call,&out,nullptr));return true;};auto result=changed.call("note.set_text",invocation(changed,"apply","overflow",start));word(result,"unknown","internal");require(text(result,"undo_group").empty()&&field(changes(changed,start),"changes").array.size()==1,"oversized applied result loses step/keeps group");}
    auto jobs=base_application(directory);jobs.object["extensions"].array.push_back(parse("\"async\""));auto& command=jobs.object["commands"].array[0];command.object["class"]=parse("\"spend\"");command.object["undoable"]=parse("false");command.object["proposable"]=parse("false");command.object["long_running"]=parse("true");Declared owner(jobs);uint64_t job=0;std::string job_id;
    owner.callback_override=[&](const auto& event,const auto&){if(event.kind!=OA_APPMODEL_COMMAND)return false;oa_appmodel_buffer id{owner.buffer.data(),owner.buffer.size(),0};ok(oa_appmodel_job_start(owner.core,owner.context,&job,&id,nullptr));job_id.assign(id.data,id.size);complete(owner,event,{}, {},0,job);return true;};
    word(owner.call("note.set_text",invocation(owner,"apply","job-size",revision(owner))),"accepted");const std::string empty;oa_appmodel_error error{};
    auto huge="{\"blob\":"+quote(std::string(262144,'x'))+'}';require(oa_appmodel_job_finish(owner.core,job,span(huge),span(empty),&error)==OA_APPMODEL_INVALID&&std::string(error.word)=="effects","oversized job report accepted");
    auto query=parse("{\"instance\":\"i1\",\"job\":"+quote(job_id)+'}');word(owner.call("app_job",query),"accepted");
    const std::string small="{}";ok(oa_appmodel_job_finish(owner.core,job,span(small),span(empty),nullptr));word(owner.call("app_job",query),"applied");ok(oa_appmodel_job_release(owner.core,job,nullptr));
    word(owner.call("note.set_text",invocation(owner,"apply","job-exact",revision(owner))),"accepted");
    auto initial_revision=revision(owner);rec::CommandResult boundary{};boundary.outcome=rec::CommandOutcome::Applied;boundary.revision=initial_revision;boundary.job=job_id;boundary.effects="{\"blob\":\"\"}";
    auto exact="{\"blob\":"+quote(std::string(262144-rec::to_json(boundary).size(),'x'))+'}';boundary.effects=exact;require(rec::to_json(boundary).size()==262144,"exact current job result fixture size");
    require(oa_appmodel_job_finish(owner.core,job,span(exact),span(empty),&error)==OA_APPMODEL_INVALID&&std::string(error.word)=="effects","exact current result accepted without future revision space");
    query=parse("{\"instance\":\"i1\",\"job\":"+quote(job_id)+'}');word(owner.call("app_job",query),"accepted");
    boundary.revision="r"+std::to_string(std::numeric_limits<uint64_t>::max());boundary.effects="{\"blob\":\"\"}";
    auto safe="{\"blob\":"+quote(std::string(262144-rec::to_json(boundary).size(),'x'))+'}';boundary.effects=safe;require(rec::to_json(boundary).size()==262144,"maximum future revision fixture size");
    auto one_more=safe;one_more.insert(one_more.size()-2,1,'x');require(oa_appmodel_job_finish(owner.core,job,span(one_more),span(empty),&error)==OA_APPMODEL_INVALID&&std::string(error.word)=="effects","one-byte unsafe future result accepted");word(owner.call("app_job",query),"accepted");
    ok(oa_appmodel_job_finish(owner.core,job,span(safe),span(empty),nullptr));auto at_finish=owner.call("app_job",query);word(at_finish,"applied");
    std::string later_revision;
    for(size_t n=0;n<64;++n){owner.entity("n1").object["properties"].object["text"]=parse(quote("revision-growth-"+std::to_string(n)));commit(owner);later_revision=text(changes(owner,""),"revision");if(later_revision.size()>initial_revision.size())break;}
    require(later_revision.size()>initial_revision.size(),"revision growth fixture did not cross width");auto later=owner.call("app_job",query);
    std::cerr<<"job result revision boundary before="<<at_finish.raw.size()<<" after="<<later.raw.size()<<" revisions="<<initial_revision<<"->"<<later_revision<<'\n';
    word(later,"applied");require(later.raw.size()<=262144&&field(later,"effects").raw==safe,"finished job result exceeded cap/changed effects after revision growth");ok(oa_appmodel_job_release(owner.core,job,nullptr));
}

inline void registration_case(const std::filesystem::path& directory){
    Declared app(base_application(directory));auto before=app.request("app_describe","{}");NativeFlow flow{app};flow.pump();flow.notices.clear();auto kind=field(base_application(directory),"kinds").array[0].encode();oa_appmodel_error error{};require(oa_appmodel_kind(app.core,span(kind),&error)==OA_APPMODEL_INVALID,"duplicate kind accepted");flow.pump();require(flow.notices.empty(),"duplicate kind emits registry notice");require(app.request("app_describe","{}")==before,"duplicate kind replaces registration");
    auto original=field(base_application(directory),"commands").array[0];original.object.erase("effect");editable(original);original.object["class"]=parse("\"read\"");original.object["proposable"]=parse("false");original.object["undoable"]=parse("false");
    for(int n=1;n<128;++n){auto spec=original;spec.object["name"]=parse(quote("note.c"+std::to_string(n)));auto raw=spec.encode();ok(oa_appmodel_command(app.core,span(raw),1000+n,nullptr));}original.object["name"]=parse("\"note.c128\"");auto raw=original.encode();require(oa_appmodel_command(app.core,span(raw),9999,&error)==OA_APPMODEL_INVALID,"129th command accepted");
    for(const auto& name:std::vector<std::string>{"",std::string(65,'w')}){oa_appmodel_context context=0;require(oa_appmodel_context_open(app.core,span(name),span(name),app.projection(),&context,&error)==OA_APPMODEL_INVALID,"bad context name accepted");}
    const std::string duplicate="board",replacement="replacement";oa_appmodel_context context=0;require(oa_appmodel_context_open(app.core,span(duplicate),span(replacement),app.projection(),&context,&error)==OA_APPMODEL_INVALID,"duplicate context accepted");std::vector<oa_appmodel_context> contexts;for(int n=1;n<32;++n){auto name="w"+std::to_string(n);ok(oa_appmodel_context_open(app.core,span(name),span(name),app.projection(),&context,nullptr));contexts.push_back(context);}const std::string last="w32";require(oa_appmodel_context_open(app.core,span(last),span(last),app.projection(),&context,&error)==OA_APPMODEL_INVALID,"33rd context accepted");ok(oa_appmodel_context_close(app.core,contexts[0],nullptr));ok(oa_appmodel_context_open(app.core,span(last),span(last),app.projection(),&context,nullptr));
    Declared kinds(base_application(directory));for(int n=1;n<64;++n){auto k=field(base_application(directory),"kinds").array[0];editable(k);k.object["name"]=parse(quote("k"+std::to_string(n)));auto bytes=k.encode();ok(oa_appmodel_kind(kinds.core,span(bytes),nullptr));}auto k=field(base_application(directory),"kinds").array[0];editable(k);k.object["name"]=parse("\"k64\"");raw=k.encode();require(oa_appmodel_kind(kinds.core,span(raw),&error)==OA_APPMODEL_INVALID,"65th kind accepted");
}
inline void registration_boundaries_case(const std::filesystem::path& directory){
    Declared app(base_application(directory));auto original=field(base_application(directory),"commands").array[0];editable(original);original.object.erase("effect");original.object["proposable"]=parse("false");original.object["undoable"]=parse("false");original.object["targets"]=parse("[]");original.object["name"]=parse("\"note.bound\"");oa_appmodel_error error{};std::vector<std::string> failures;
    Declared* target=&app;auto refused=[&](Json spec,const std::string& word){auto raw=spec.encode();auto status=oa_appmodel_command(target->core,span(raw),7001,&error);if(status!=OA_APPMODEL_INVALID||!error.word||error.word!=word){failures.push_back(word);std::cerr<<"registration want "<<word<<" got "<<(error.word?error.word:"no refusal")<<'\n';}};
    for(const auto& name:{"note.set\n","note\n.set"}){auto spec=original;spec.object["name"]=parse(quote(name));refused(spec,"name");}
    auto kind=field(base_application(directory),"kinds").array[0];editable(kind);kind.object["name"]=parse("\"ok\\n\"");auto raw=kind.encode();require(oa_appmodel_kind(app.core,span(raw),&error)==OA_APPMODEL_INVALID&&std::string(error.word)=="kind","newline kind accepted");
    for(bool description:{false,true}){auto spec=original;spec.object[description?"description":"title"]=parse(quote(std::string(description?4097:257,'x')));refused(spec,"title");}
    auto valid=original;valid.object["title"]=parse(quote(std::string(256,'t')));valid.object["description"]=parse(quote(std::string(4096,'d')));raw=valid.encode();ok(oa_appmodel_command(app.core,span(raw),7001,nullptr));
    auto no_proposal=base_application(directory);no_proposal.object["extensions"]=parse(R"(["undo"])");no_proposal.object["commands"].array[0].object["proposable"]=parse("false");Declared missing_extension(no_proposal);target=&missing_extension;
    for(int flag=0;flag<3;++flag){auto spec=original;spec.object["name"]=parse(quote("note.flag"+std::to_string(flag)));spec.object["class"]=parse("\"commit\"");if(flag==0)spec.object["proposable"]=parse("true");if(flag<=1)spec.object["undoable"]=parse("true");spec.object["long_running"]=parse("true");refused(spec,flag==0?"proposable":flag==1?"undoable":"long_running");}target=&app;
    // Actual generated Description byte boundary, including multibyte UTF-8.
    auto description_size=[&](size_t bytes){auto declared=base_application(directory);for(int n=0;n<5;++n){auto kind=declared.object["kinds"].array[0];kind.object["name"]=parse(quote("padding"+std::to_string(n)));kind.object["schema"].object["description"]=parse("\"\"");declared.object["kinds"].array.push_back(kind);}Declared calibration(declared);auto description=rec::from_json<rec::DescriptionResult>(calibration.request("app_describe","{}"));auto base=rec::to_json(*description.description).size();require(bytes>=base,"description calibration");auto padding=bytes-base;for(size_t index=1;index<declared.object["kinds"].array.size();++index){auto size=std::min<size_t>(padding,60000);std::string fill;for(size_t n=0;n<size/2;++n)fill+="\xce\xa9";if(size%2)fill+='x';declared.object["kinds"].array[index].object["schema"].object["description"]=parse(quote(fill));padding-=size;}require(padding==0,"description fixture schema bounds");return declared;};
    {Declared exact(description_size(262144));auto reply=rec::from_json<rec::DescriptionResult>(exact.request("app_describe","{}"));require(reply.description&&rec::to_json(*reply.description).size()==262144,"exact UTF8 description refused");}
    {Declared over(description_size(262145));const std::string method="app_describe",empty="{}";auto id=oa_appmodel_request_id(over.core);auto status=oa_appmodel_submit(over.core,id,span(method),span(empty),&error);if(status==OA_APPMODEL_OK){NativeFlow flow{over};require(text(flow.receive(id),"outcome")!="page","oversized description served");}else require(status==OA_APPMODEL_INVALID,"oversized description unexpected native refusal");}
    require(failures.empty(),"registration boundary variants failed: "+std::to_string(failures.size()));
}
inline void admission_case(const std::filesystem::path& directory){
    auto declared=base_application(directory);set_bound(declared,"calls_in_flight",1);Declared app(declared);NativeFlow flow{app};auto r=revision(app),ref=reference(app);auto wait="{\"context\":"+ref+",\"after_revision\":"+quote(r)+",\"wait_ms\":1000}";auto waiting=flow.send("app_changes",wait);flow.pump();require(!flow.replies.count(waiting),"waiting admission not held");
    const std::vector<std::pair<std::string,std::string>> asks={{"app_read","{\"context\":"+ref+",\"entities\":[],\"cursor\":\"\",\"limit\":10}"},{"app_changes","{\"context\":"+ref+",\"after_revision\":"+quote(r)+",\"wait_ms\":0}"},{"app_reveal","{\"context\":"+ref+",\"entities\":[\"n1\"],\"style\":\"frame\"}"},{"app_undo","{\"context\":"+ref+",\"undo_group\":\"missing\",\"expected_revision\":"+quote(r)+",\"idempotency_key\":\"u\"}"},{"note.set_text",invocation(app,"apply","held",r).encode()}};
    for(const auto& ask:asks){auto response=flow.receive(flow.send(ask.first,ask.second));word(response,"exhausted","bound:calls_in_flight");require(text(response,"revision")==r,"bound loses current revision");}word(flow.receive(flow.send("app_describe","{}")),"page");word(flow.receive(flow.send("app_contexts","{}")),"page");word(flow.receive(flow.send("app_job",R"({"instance":"i1","job":"missing"})")),"not_found","job");
    auto invalid=parse(asks[0].second);editable(invalid);invalid.object["limit"]=parse("0");word(flow.receive(flow.send("app_read",invalid.encode())),"invalid","limit");invalid.object["entities"]=parse("[]");invalid.object["entities"].modified=true;for(int n=0;n<257;++n)invalid.object["entities"].array.push_back(parse(quote("e"+std::to_string(n))));word(flow.receive(flow.send("app_read",invalid.encode())),"invalid","entities");
    const std::string other_name="other",empty="[]";oa_appmodel_context other=0;ok(oa_appmodel_context_open(app.core,span(other_name),span(other_name),{span(empty),span(empty)},&other,nullptr));oa_appmodel_buffer buffer{app.buffer.data(),app.buffer.size(),0};ok(oa_appmodel_context_ref(app.core,other,&buffer,nullptr));auto other_ref=std::string(buffer.data,buffer.size);word(flow.receive(flow.send("app_read","{\"context\":"+other_ref+",\"entities\":[],\"cursor\":\"\",\"limit\":10}")),"page");
    const std::string other_entities=R"([{"id":"other","kind":"note","label":"Other","properties":{"text":"person"}}])";ok(oa_appmodel_commit(app.core,other,0,{span(other_entities),span(empty)},nullptr));flow.pump();auto contexts=flow.receive(flow.send("app_contexts","{}"));require(text(field(field(contexts,"contexts").array[0],"context"),"context")=="other","waiting reader re-touches its context on another context's step");
    app.person(parse(R"({"person":"set","entity":"n1","property":"text","value":"wake"})"));word(flow.receive(waiting),"page");contexts=app.call("app_contexts",parse("{}"));require(text(field(field(contexts,"contexts").array[0],"context"),"context")=="board","person step not most recently used");
    auto missing=app.ref();missing.context="absent";for(const auto& ask:asks){auto raw=parse(ask.second);editable(raw);raw.object["context"]=parse(rec::to_json(missing));word(parse(app.request(ask.first,raw.encode())),"not_found","context");}
    bool revealed=false;app.callback_override=[&](const auto& event,const auto&){if(event.kind==OA_APPMODEL_REVEAL)revealed=true;return false;};auto refused=app.call("app_reveal",parse("{\"context\":"+reference(app)+",\"entities\":[\"n1\",\"missing\"],\"style\":\"frame\"}"));word(refused,"not_found","entity");require(!revealed&&text(refused,"revision")==revision(app),"missing reveal reaches callback/loses revision");
}
inline void reentrant_case(const std::filesystem::path& directory){
    Declared app(base_application(directory));NativeFlow flow{app};auto initial=revision(app);auto outer=flow.send("note.set_text",invocation(app,"apply","outer",initial).encode());flow.pump(false);require(flow.held.size()==1,"outer callback missing");auto callback=flow.held[0];auto inner=oa_appmodel_request_id(app.core);auto input=invocation(app,"apply","inner",initial,R"({"note":"n2","text":"inner"})").encode();const std::string method="note.set_text";ok(oa_appmodel_submit_from_call(app.core,callback.first.call,inner,span(method),span(input),nullptr));word(flow.receive(inner),"applied");app.callback(callback.first,callback.second);auto result=flow.receive(outer);word(result,"applied");auto undo_group=text(result,"undo_group");require(!undo_group.empty(),"outer reentrant call loses undo ownership");auto request=parse("{\"context\":"+reference(app)+",\"undo_group\":"+quote(undo_group)+",\"expected_revision\":"+quote(revision(app))+",\"idempotency_key\":\"undo-outer\"}");word(app.call("app_undo",request),"applied");require(text(field(app.entity("n1"),"properties"),"text")=="a"&&text(field(app.entity("n2"),"properties"),"text")=="inner","outer undo loses ownership after reentrant call");
}
inline void undo_paths_case(const std::filesystem::path& directory){
    auto declared=base_application(directory);declared.object["kinds"].array[0].object["schema"]=parse(R"({"type":"object"})");declared.object["commands"].array[0].object["input_schema"].object["properties"].object["text"]=parse("{}");declared.object["entities"].array[0].object["properties"].object["text"]=parse("[1,2]");
    {Declared array(declared);auto before=revision(array);array.person(parse(R"({"person":"set","entity":"n1","property":"text","value":[1,3]})"));auto batch=changes(array,before);require(field(batch,"changes").array.size()==1&&rec::core::equal(field(field(batch,"changes").array[0],"patch"),parse(R"([{"op":"replace","path":"/entities/n1/properties/text","value":[1,3]}])")),"array Change must replace exactly one property path");}
    Declared app(declared);auto result=app.call("note.set_text",invocation(app,"apply","array",revision(app),R"({"note":"n1","text":[3,2]})"));word(result,"applied");app.person(parse(R"({"person":"set","entity":"n1","property":"text","value":[3,4]})"));auto undo=app.call("app_undo",parse("{\"context\":"+reference(app)+",\"undo_group\":"+quote(text(result,"undo_group"))+",\"expected_revision\":"+quote(revision(app))+",\"idempotency_key\":\"u\"}"));word(undo,"conflict","undo_group");
    // Numeric equality is mathematical; JSON type transitions are actual edits.
    auto r=revision(app);for(const auto& value:{"true","1","\"1\"","null","[1]","{\"a\":1}"}){app.entity("n1").object["properties"].object["text"]=parse(value);commit(app);auto next=revision(app);require(next!=r,"JSON type edit is lost");r=next;}
    app.entity("n1").object["properties"].object["text"]=parse("2");commit(app);r=revision(app);app.entity("n1").object["properties"].object["text"]=parse("2.0");commit(app);require(revision(app)==r,"numerically equal JSON creates step");
    for(bool overlap:{false,true}){Declared added(base_application(directory));added.callback_override=[&](const auto& event,const auto&){if(event.kind!=OA_APPMODEL_COMMAND)return false;added.entities.array.push_back(parse(R"({"id":"added","kind":"note","label":"Added","properties":{"text":"new"}})"));added.undos[990]=[&]{auto& values=added.entities.array;values.erase(std::remove_if(values.begin(),values.end(),[](const auto& value){return text(value,"id")=="added";}),values.end());};complete(added,event,{}, {},990);return true;};auto result=added.call("note.set_text",invocation(added,"apply","add",revision(added)));word(result,"applied");added.person(parse("{\"person\":\"set\",\"entity\":"+quote(overlap?"added":"n2")+",\"property\":\"text\",\"value\":\"person\"}"));auto out=added.call("app_undo",parse("{\"context\":"+reference(added)+",\"undo_group\":"+quote(text(result,"undo_group"))+",\"expected_revision\":"+quote(revision(added))+",\"idempotency_key\":\"undo-add\"}"));word(out,overlap?"conflict":"applied",overlap?"undo_group":"");}
    {Declared failed(base_application(directory));auto result=failed.call("note.set_text",invocation(failed,"apply","change",revision(failed)));word(result,"applied");auto before=revision(failed);failed.callback_override=[&](const auto& event,const auto&){if(event.kind!=OA_APPMODEL_UNDO)return false;complete(failed,event,"unknown","internal");return true;};auto input=parse("{\"context\":"+reference(failed)+",\"undo_group\":"+quote(text(result,"undo_group"))+",\"expected_revision\":"+quote(before)+",\"idempotency_key\":\"throw-undo\"}");auto answer=failed.call("app_undo",input);word(answer,"unknown","internal");require(revision(failed)==before&&rec::core::equal(failed.call("app_undo",input),answer),"failed undo changes/reexecutes projection");}
}
inline void corpus_assertions_case(const std::filesystem::path& directory){
    std::cerr<<"corpus assertions member-undo BEGIN\n";
    auto session=load(directory/"answers.json");Declared app(field(session,"application"));auto r=revision(app);auto applied=app.call("node.set_sampler",parse("{\"context\":"+reference(app)+",\"arguments\":{\"node\":\"7\",\"value\":3},\"mode\":\"apply\",\"expected_revision\":"+quote(r)+",\"idempotency_key\":\"member\"}"));word(applied,"applied");app.person(parse(R"({"person":"set","entity":"7","property":"sampler","value":{"a":3,"b":5}})"));auto undone=app.call("app_undo",parse("{\"context\":"+reference(app)+",\"undo_group\":"+quote(text(applied,"undo_group"))+",\"expected_revision\":"+quote(revision(app))+",\"idempotency_key\":\"member-undo\"}"));word(undone,"applied");require(rec::core::equal(field(field(app.entity("7"),"properties"),"sampler"),parse(R"({"a":1,"b":5})")),"member undo overwrote sibling");
    for(const auto& member:{"reason","revision","entities","effects"}){std::cerr<<"corpus assertions "<<member<<" BEGIN\n";auto wrong=load(directory/"session.json");editable(wrong);for(auto& step:wrong.object["steps"].array)if(text(step,"tool")=="app_read"){step.object[member]=parse(std::string(member)=="entities"?"[\"bogus\"]":std::string(member)=="effects"?"{\"bogus\":1}":"\"bogus\"");break;}bool refused=false;try{Declared fixture(field(wrong,"application"));replay(fixture,wrong,"wrong "+std::string(member));}catch(const std::exception&){refused=true;}require(refused,"corpus silently ignores stated "+std::string(member));}
    for(const auto& raw:{R"({"tool":"app_read","bogus":1})",R"({"tool":"app_read","during":[{"person":"set","bogus":1}]})",R"({"tool":"app_read","then":{"bogus":1}})"}){bool refused=false;try{check_members(parse(raw));}catch(const std::exception& error){refused=std::string(error.what()).find("bogus")!=std::string::npos;}require(refused,"unknown step member not named");}
}
// Direct port of test/helpers.mjs applyPatch: an independent test oracle for
// the already specified JSON Patch output, never a production state algorithm.
inline Json apply_patch(Json doc,const Json& operations){
    editable(doc);
    auto parts=[](const std::string& path){require(!path.empty()&&path[0]=='/',"patch path");std::vector<std::string> result;size_t start=1;for(;;){auto end=path.find('/',start);auto word=path.substr(start,end-start);std::string decoded;for(size_t n=0;n<word.size();++n){if(word[n]=='~'&&n+1<word.size()){auto next=word[++n];require(next=='0'||next=='1',"patch pointer escape");decoded+=next=='0'?'~':'/';}else decoded+=word[n];}result.push_back(decoded);if(end==std::string::npos)return result;start=end+1;}};
    auto parent=[&](const std::string& path){auto keys=parts(path);auto key=keys.back();keys.pop_back();Json* node=&doc;for(const auto& part:keys)node=node->type=='['?&node->array.at(static_cast<size_t>(std::stoull(part))):&node->object.at(part);return std::make_pair(node,key);};
    auto take=[&](const std::string& path){auto place=parent(path);auto& node=*place.first;Json value;if(node.type=='['){auto index=static_cast<size_t>(std::stoull(place.second));value=node.array.at(index);node.array.erase(node.array.begin()+index);}else{value=node.object.at(place.second);node.object.erase(place.second);}return value;};
    auto put=[&](const std::string& path,Json value,bool replace){editable(value);if(path.empty()){doc=std::move(value);return;}auto place=parent(path);auto& node=*place.first;if(node.type=='['){auto index=place.second=="-"?node.array.size():static_cast<size_t>(std::stoull(place.second));require(index<=node.array.size(),"patch index past end");if(replace)node.array.at(index)=std::move(value);else node.array.insert(node.array.begin()+index,std::move(value));}else{require(!replace||node.object.count(place.second),"patch replace absent");node.object[place.second]=std::move(value);}};
    for(const auto& op:operations.array){auto name=text(op,"op"),path=text(op,"path");if(name=="add")put(path,field(op,"value"),false);else if(name=="remove")take(path);else if(name=="replace")put(path,field(op,"value"),true);else if(name=="move")put(path,take(text(op,"from")),false);else throw std::runtime_error("unknown patch op "+name);}return doc;
}
inline Json projection_of(const Json& snapshot){
    Json result=parse(R"({"entities":{},"collections":{}})");editable(result);for(auto entity:field(snapshot,"entities").array){editable(entity);entity.object["properties"].object.erase("hover");auto id=text(entity,"id");result.object["entities"].object[id]=std::move(entity);}for(const auto& collection:field(snapshot,"collections").array){auto& parent=result.object["collections"].object[text(collection,"parent")];if(parent.type!='{')parent=object();parent.object[text(collection,"kind")]=field(collection,"ids");}return result;
}
inline void patch_roundtrip_case(const std::filesystem::path& directory){
    Declared app(base_application(directory));auto before=snapshot(app);auto r=text(before,"revision");word(app.call("note.set_text",invocation(app,"apply","patch",r)),"applied");app.person(parse(R"({"person":"set","entity":"n2","property":"text","value":"person"})"));auto after=snapshot(app),batch=changes(app,r);auto projected=projection_of(before);for(const auto& change:field(batch,"changes").array)projected=apply_patch(std::move(projected),field(change,"patch"));require(rec::core::equal(projected,projection_of(after)),"ordered patches do not reconstruct current projection");
}
using Runner=std::function<void(const Json&,const std::string&)>;
inline void run_all(const std::filesystem::path& directory,const Runner& runner){
    configure_envelope_schema(directory);
    capture_cases();
    std::vector<std::string> failures;
    std::vector<std::pair<std::string,std::function<void(const std::filesystem::path&)>>> native={{"ephemeral",ephemeral_case},{"pages",pages_case},{"unicode",unicode_case},{"waits",waits_case},{"proposals",proposal_case},{"keys",key_case},{"projection",projection_case},{"collections",collection_case},{"jobs",jobs_case},{"completion",completion_case},{"registration",registration_case},{"registration-boundaries",registration_boundaries_case},{"admission",admission_case},{"reentrant",reentrant_case},{"undo-paths",undo_paths_case},{"corpus-assertions",corpus_assertions_case},{"causes",cause_case},{"patch-roundtrip",patch_roundtrip_case}};
    native.emplace_back("blind-completion",blind_completion_case);native.emplace_back("blind-bounds",blind_bounds_case);native.emplace_back("blind-result",blind_result_case);
    for(const auto& scenario:native)try{std::cerr<<"native/"<<scenario.first<<" BEGIN\n";scenario.second(directory);std::cout<<"native/"<<scenario.first<<" PASS\n";}catch(const std::exception& e){failures.push_back("native/"+scenario.first+": "+e.what());std::cerr<<failures.back()<<'\n';}
    auto run=[&](const Json& session,const std::string& name){try{runner(session,name);std::cout<<name<<" PASS\n";}catch(const std::exception& e){failures.push_back(name+": "+e.what());std::cerr<<failures.back()<<'\n';}};
    for(const auto& item:session_files(directory))run(item.second,item.first);
    auto classes=load(directory/"classes.json");for(const auto& row:field(classes,"rows").array)run(class_session(row),"classes/"+text(row,"verb")+'/'+text(row,"mode"));
    std::cout.flush();require(failures.empty(),"common native corpus failures: "+std::to_string(failures.size()));
}
} // namespace appmodel_corpus
