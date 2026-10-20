#include <abstraction/facade/appmodel_mcp.h>
#include "fixture.hpp"
#include "corpus.hpp"
#include "appmodel_json.hpp"
#include <chrono>
#include <thread>

using Session = rec::McpSession;
using Json = rec::core::Json;
static std::string quote(const std::string& s) { return rec::core::quote(s); }
static std::string metadata() { return R"({"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientCapabilities":{}})"; }
static const Json& at(const Json& v, const std::string& name) { auto p=v.get(name); if(!p) throw std::runtime_error("missing "+name+" in "+v.raw); return *p; }
static std::string raw_arguments(rec::Invocation input,const std::string& arguments) {
    input.arguments="{}";auto raw=rec::to_json(input);auto key=raw.find("\"arguments\"");auto start=raw.find(':',key)+1;
    rec::detail::Reader reader{raw};reader.pos=start;reader.skip_ws();start=reader.pos;reader.skip_value();raw.replace(start,reader.pos-start,arguments);return raw;
}

// The same real native Fixture and callback_slice used by the core test. This
// adapter changes transport only; host effects and semantic expectations stay
// in that one fixture rather than being reimplemented as a second model.
template<class Host=Fixture> struct McpFixture {
    Host fixture;
    Session session{fixture.core,"native-mcp-fixture","1"};
    uint64_t serial = 0;
    std::vector<std::string> notices;
    std::string detail;  // the last tools/call answer's _meta org.openabstractions/appmodel detail
    template<class... Args> explicit McpFixture(Args&&... args):fixture(std::forward<Args>(args)...) {
        pump();
        fixture.transport=[&](const auto& method,const auto& raw,bool execute){ return invoke(method,raw,execute); };
    }
    void pump(bool execute=true) {
        for(size_t n=0;n<4096;++n) {
            oa_appmodel_event event{};oa_appmodel_buffer out{fixture.buffer.data(),fixture.buffer.size(),0};
            auto status=oa_appmodel_next(fixture.core,&event,&out,nullptr);
            if(status==OA_APPMODEL_EMPTY)return;
            ok(status);std::string body(out.data,out.size);
            if(session.accept(event,body))continue;
            fixture.callback(event,body,execute);
        }
        throw std::runtime_error("MCP fixture event bound");
    }
    Json rpc(const std::string& frame,bool execute=true) {
        session.receive(frame);
        auto deadline=std::chrono::steady_clock::now()+std::chrono::seconds(2);
        do {
            pump(execute);
            while(auto raw=session.next_frame()) { auto parsed=Json::parse(*raw);if(parsed.get("id"))return parsed;notices.push_back(*raw); }
            std::this_thread::sleep_for(std::chrono::milliseconds(1));
        }while(std::chrono::steady_clock::now()<deadline);
        throw std::runtime_error("MCP reply deadline");
    }
    std::string invoke(const std::string& method,const std::string& raw,bool execute=true,const std::string& meta={}) {
        auto answer=rpc("{\"jsonrpc\":\"2.0\",\"id\":"+std::to_string(++serial)+",\"method\":\"tools/call\",\"params\":{\"name\":"+quote(method)+",\"arguments\":"+raw+(meta.empty()?"":",\"_meta\":"+meta)+"}}",execute);
        if(answer.get("error"))throw std::runtime_error("MCP error "+at(answer,"error").raw);
        auto result=at(answer,"result");auto text=at(at(result,"content").array.at(0),"text").text();detail.clear();
        if(auto found=result.object.find("_meta");found!=result.object.end()){detail=at(at(found->second,"org.openabstractions/appmodel"),"detail").text();result.object.erase(found);}
        auto compact=[](const std::string& s){std::string out;bool quoted=false,escaped=false;for(char c:s){if(quoted){out+=c;if(escaped)escaped=false;else if(c=='\\')escaped=true;else if(c=='"')quoted=false;}else if(c=='"'){quoted=true;out+=c;}else if(c!=' '&&c!='\t'&&c!='\r'&&c!='\n')out+=c;}return out;};
        assert(compact(text)==compact(at(result,"structuredContent").raw));
        const std::map<std::string,std::string> kinds={{"app_describe","DescriptionResult"},{"app_contexts","ContextPage"},{"app_read","ContextSnapshot"},{"app_changes","ChangeBatch"}};
        auto found=kinds.find(method);std::string kind=found==kinds.end()?"CommandResult":found->second;
        oa_appmodel_buffer projected{};assert(oa_appmodel_tool_result(span(kind),span(text),&projected)==OA_APPMODEL_BUFFER);
        std::vector<char> storage(projected.size);projected.data=storage.data();projected.capacity=storage.size();assert(oa_appmodel_tool_result(span(kind),span(text),&projected)==OA_APPMODEL_OK);
        auto helper=Json::parse(std::string(projected.data,projected.size));assert(rec::core::equal(helper,result));assert(at(at(helper,"content").array.at(0),"text").text()==text);
        return text;
    }
    rec::Invocation input(const std::string& key) {
        auto current=fixture.read();return {fixture.ref(),R"({"node":"object:1","value":20})",rec::InvokeMode::Apply,current.revision,key,""};
    }
    std::pair<oa_appmodel_event,std::string> callback_event() {
        for(size_t n=0;n<64;++n){oa_appmodel_event event{};oa_appmodel_buffer out{fixture.buffer.data(),fixture.buffer.size(),0};ok(oa_appmodel_next(fixture.core,&event,&out,nullptr));std::string body(out.data,out.size);if(event.kind==OA_APPMODEL_COMMAND||event.kind==OA_APPMODEL_ACTIVATE){assert(!session.accept(event,body));return {event,body};}session.accept(event,body);}
        throw std::runtime_error("missing callback");
    }
};

static void malformed_envelopes() {
    McpFixture f;auto inv=rec::to_json(f.input("bad-envelope"));auto before=f.fixture.read().revision;
    for(const auto& id: {"null","true","false","{}","[]","1.25"}) {
        auto reply=f.rpc("{\"jsonrpc\":\"2.0\",\"id\":"+std::string(id)+",\"method\":\"tools/call\",\"params\":{\"name\":\"node.set_widget\",\"arguments\":"+inv+"}}",false);
        assert(at(reply,"id").raw=="null"&&at(at(reply,"error"),"code").raw=="-32600");
        reply=f.rpc("{\"jsonrpc\":\"2.0\",\"id\":"+std::string(id)+",\"method\":\"initialize\"}",false);
        assert(at(at(reply,"error"),"code").raw=="-32600");
    }
    for(const auto& version: {"null","1","\"1.0\""}) {
        auto reply=f.rpc("{\"jsonrpc\":"+std::string(version)+",\"id\":1,\"method\":\"tools/call\",\"params\":{\"name\":\"node.set_widget\",\"arguments\":"+inv+"}}",false);
        assert(at(at(reply,"error"),"code").raw=="-32600");
    }
    for(const auto& response: {R"({"jsonrpc":"2.0","id":null,"error":{}})",R"({"jsonrpc":"2.0","id":true,"result":{}})"}) {f.session.receive(response);f.pump(false);assert(!f.session.next_frame());}
    f.session.receive("{\"jsonrpc\":\"2.0\",\"method\":\"tools/call\",\"params\":{\"name\":\"node.set_widget\",\"arguments\":"+inv+"}}");f.pump(false);assert(!f.session.next_frame());
    oa_appmodel_event notice{};notice.kind=OA_APPMODEL_TOOLS;f.session.accept(notice,{});assert(!f.session.next_frame());
    assert(f.fixture.callback_calls==0&&f.fixture.setter_calls==0&&f.fixture.read().revision==before);
    auto applied=f.rpc("{\"jsonrpc\":\"2.0\",\"id\":\"valid\",\"method\":\"tools/call\",\"params\":{\"name\":\"node.set_widget\",\"arguments\":"+inv+"}}");
    assert(at(applied,"id").text()=="valid"&&at(at(at(applied,"result"),"structuredContent"),"outcome").text()=="applied"&&f.fixture.setter_calls==1);
    std::cout<<"MCP malformed envelope before callback PASS\n";
}

static void typed_refusals() {
    const std::string malformed="{}",kind="CommandResult",unknown="unknown";oa_appmodel_buffer out{};
    assert(oa_appmodel_tool_result(span(kind),span(malformed),&out)==OA_APPMODEL_INVALID);
    assert(oa_appmodel_tool_result(span(unknown),span(malformed),&out)==OA_APPMODEL_INVALID);
    assert(oa_appmodel_tool_result({nullptr,1},span(malformed),&out)==OA_APPMODEL_INVALID);
    // Direct tool bytes have their generated record owner even when they cannot
    // be nested in a syntactically valid JSON-RPC envelope.
    Fixture direct;
    const std::vector<std::pair<std::string,std::string>> empty_cases={{R"({"x":1})","unknown_field"},{R"({"a":1,"a":2})","unknown_field"},{"{} x","trailing_bytes"},{"{}}","trailing_bytes"},{"[]","wrong_type"},{"{\"a\"","malformed"},{R"({"job":{"instance":"i1","job":"j1"}})","unknown_field"},{"{\"a\":"+std::string(1200,'['),"unknown_field"},{"{\"\\u0000","malformed"}};
    for(const auto& method:{"app_describe","app_contexts"}){for(const auto& test:empty_cases){auto answer=Json::parse(direct.request(method,test.first,false));assert(at(answer,"outcome").text()=="invalid"&&at(answer,"reason").text()==test.second);}auto valid=Json::parse(direct.request(method," { \n} ",false));assert(at(valid,"outcome").text()=="page");}
    McpFixture f;
    for(const auto& method:{"app_describe","app_contexts"}) {
        auto answer=Json::parse(f.invoke(method,R"({"extra":1})",false));assert(at(answer,"outcome").text()=="invalid"&&at(answer,"reason").text()=="unknown_field");
        answer=Json::parse(f.invoke(method,"[]",false));assert(at(answer,"outcome").text()=="invalid"&&at(answer,"reason").text()=="wrong_type");
    }
    auto ref=rec::to_json(f.fixture.ref());
    for(const auto& test:std::vector<std::pair<std::string,std::string>>{{"[]","wrong_type"},{"{\"context\":"+ref+",\"context\":"+ref+",\"entities\":[],\"cursor\":\"\",\"limit\":10}","duplicate_field"}}) {
        auto answer=Json::parse(f.invoke("app_read",test.first,false));assert(at(answer,"outcome").text()=="invalid"&&at(answer,"reason").text()==test.second);
    }
    auto inv=f.input("typed-refusal");
    for(const auto& test:std::vector<std::pair<std::string,std::string>>{{R"({"node":"object:1","value":20,"value":30})","duplicate_key"},{R"({"node":"object:1","value":"\ud800"})","bad_string"},{R"({"node":"object:1","value":"\q"})","bad_string"}}) {
        auto answer=Json::parse(f.invoke("node.set_widget",raw_arguments(inv,test.first),false));assert(at(answer,"outcome").text()=="invalid"&&at(answer,"reason").text()==test.second);
    }
    // Build the MCP argument bytes directly: the OA generated reader, rather
    // than the envelope, owns its 64-level refusal and typed invalid answer.
    auto raw=raw_arguments(inv,std::string(1100,'[')+"0"+std::string(1100,']'));
    auto answer=Json::parse(f.invoke("node.set_widget",raw,false));assert(at(answer,"outcome").text()=="invalid"&&at(answer,"reason").text()=="depth_exceeded");
    assert(f.fixture.callback_calls==0);
    std::cout<<"MCP core-owned typed refusals PASS\n";
}

static void versions_subscriptions_and_resources() {
    char untouched_class='!';oa_appmodel_buffer classes{&untouched_class,1,0};assert(oa_appmodel_tool_classes(&classes)==OA_APPMODEL_BUFFER&&untouched_class=='!');std::vector<char> class_bytes(classes.size);classes.data=class_bytes.data();classes.capacity=class_bytes.size();assert(oa_appmodel_tool_classes(&classes)==OA_APPMODEL_OK);auto bindings=Json::parse(std::string(classes.data,classes.size));assert(bindings.object.size()==rec::kBindingTools.size()&&!bindings.get("unknown"));for(const auto& name:rec::kBindingTools)assert(at(bindings,name).text()==(name=="app_undo"?"edit":name=="app_reveal"?"reveal":"read"));assert(oa_appmodel_tool_classes(nullptr)==OA_APPMODEL_INVALID);
    oa_appmodel_buffer versions{};assert(oa_appmodel_protocol_versions(&versions)==OA_APPMODEL_BUFFER&&versions.size>0);
    std::vector<char> version_bytes(versions.size);versions.data=version_bytes.data();versions.capacity=version_bytes.size();assert(oa_appmodel_protocol_versions(&versions)==OA_APPMODEL_OK);
    auto supported=Json::parse(std::string(versions.data,versions.size));assert(supported.array.size()==5&&supported.array.front().text()=="2026-07-28");
    assert(oa_appmodel_protocol_versions(nullptr)==OA_APPMODEL_INVALID);
    for(const auto& cls:{"read","reveal","propose","create","change","destroy","spend","send","unknown"})for(int idempotent:{0,1}){
        std::string name=cls;char untouched='!';oa_appmodel_buffer annotation{&untouched,1,0};
        assert(oa_appmodel_annotations(span(name),idempotent,&annotation)==OA_APPMODEL_BUFFER&&untouched=='!');
        std::vector<char> bytes(annotation.size);annotation.data=bytes.data();annotation.capacity=bytes.size();assert(oa_appmodel_annotations(span(name),idempotent,&annotation)==OA_APPMODEL_OK);
        auto hints=Json::parse(std::string(annotation.data,annotation.size));bool read=name=="read"||name=="reveal"||name=="propose";
        assert(at(hints,"readOnlyHint").raw==(read?"true":"false"));assert(at(hints,"idempotentHint").raw==(idempotent?"true":"false"));
        assert(at(hints,"openWorldHint").raw==((name=="spend"||name=="send")?"true":"false"));assert(bool(hints.get("destructiveHint"))==!read);
        if(!read)assert(at(hints,"destructiveHint").raw==(name=="destroy"?"true":"false"));
    }
    assert(oa_appmodel_annotations({nullptr,1},0,&versions)==OA_APPMODEL_INVALID);
    McpFixture f;
    auto discover=f.rpc("{\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"server/discover\",\"params\":{\"_meta\":"+metadata()+"}}");
    const auto& result=at(discover,"result");assert(at(result,"resultType").text()=="complete");const auto& meta=at(result,"_meta");assert(meta.get("org.openabstractions/appmodel")&&meta.get("io.modelcontextprotocol/serverInfo"));
    auto mismatch=f.rpc(R"({"jsonrpc":"2.0","id":2,"method":"server/discover"})");assert(at(at(mismatch,"error"),"code").raw=="-32601");
    for(bool modern:{false,true}) {
        auto suffix=modern?",\"_meta\":"+metadata():"";
        auto missing=f.rpc("{\"jsonrpc\":\"2.0\",\"id\":3,\"method\":\"resources/read\",\"params\":{\"uri\":\"appmodel://absent\""+suffix+"}}");
        assert(at(at(missing,"error"),"code").raw==(modern?"-32602":"-32002"));
    }
    auto list=f.rpc(R"({"jsonrpc":"2.0","id":4,"method":"tools/list"})");assert(at(at(list,"result"),"tools").array.front().member_text("name")=="app_describe");
    auto resource=f.rpc(R"({"jsonrpc":"2.0","id":5,"method":"resources/read","params":{"uri":"appmodel://graph/entity/object%3A1"}})");assert(at(at(resource,"result"),"contents").array.size()==1);
    f.session.receive("{\"jsonrpc\":\"2.0\",\"id\":1.0,\"method\":\"subscriptions/listen\",\"params\":{\"_meta\":"+metadata()+",\"notifications\":{\"toolsListChanged\":true}}}");
    auto ack=f.session.next_frame();assert(ack&&Json::parse(*ack).member_text("method")=="notifications/subscriptions/acknowledged");assert(!f.session.next_frame());
    oa_appmodel_event notice{};notice.kind=OA_APPMODEL_TOOLS;f.session.accept(notice,{});assert(f.session.next_frame());
    auto invalid=f.rpc(R"({"jsonrpc":"1.0","method":"notifications/cancelled","params":{"requestId":1}})");assert(at(at(invalid,"error"),"code").raw=="-32600");
    f.session.accept(notice,{});assert(f.session.next_frame());
    f.session.receive(R"({"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":1}})");f.session.accept(notice,{});assert(!f.session.next_frame());
    std::cout<<"MCP versions subscriptions resources PASS\n";
}

static void cancellation_and_retirement() {
    for(int mode=0;mode<3;++mode) {
        McpFixture f;auto inv=rec::to_json(f.input("continue-owned-call"));auto suffix=mode==1?",\"_meta\":"+metadata():"";
        f.session.receive("{\"jsonrpc\":\"2.0\",\"id\":\"running\",\"method\":\"tools/call\",\"params\":{\"name\":\"node.set_widget\",\"arguments\":"+inv+suffix+"}}");
        auto event=f.callback_event();
        if(mode==2)f.session.retire();else f.session.receive(R"({"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":"running"}})");
        assert(f.fixture.setter_calls==0);assert(f.fixture.callback(event.first,event.second,true));f.pump();
        auto reply=f.session.next_frame();assert(bool(reply)==(mode==0));assert(f.fixture.setter_calls==1);
        if(mode==2){f.fixture.transport={};assert(f.fixture.read().outcome==rec::ReadingOutcome::Page);}
    }
    std::cout<<"MCP cancellation and EOF preserve owned call PASS\n";
}

static void host_tickets() {
    McpFixture f;
    assert(f.session.receive(R"({"jsonrpc":"2.0","id":1,"method":"ping"})",41));
    assert(f.session.receive(R"({"jsonrpc":"2.0","id":1,"method":"missing"})",42));
    auto first=f.session.next_output(),second=f.session.next_output();
    assert(first&&second&&first->ticket==41&&second->ticket==42);
    assert(Json::parse(first->bytes).get("result")&&Json::parse(second->bytes).get("error"));
    assert(!f.session.receive(R"({"jsonrpc":"2.0","method":"notifications/initialized"})",43));
    assert(!f.session.receive(R"({"jsonrpc":"2.0","id":null,"result":{}})",44));
    assert(f.session.receive("{",45));auto malformed=f.session.next_output();assert(malformed&&malformed->ticket==45&&!malformed->bytes.empty());
    assert(!f.session.receive("{\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"subscriptions/listen\",\"params\":{\"_meta\":"+metadata()+",\"notifications\":{\"toolsListChanged\":true}}}",46));
    auto ack=f.session.next_output();assert(ack&&ack->ticket==0&&!ack->bytes.empty());
    for(bool eof:{false,true}) {
        McpFixture pending;auto invocation=rec::to_json(pending.input("ticket-call"));
        assert(pending.session.receive("{\"jsonrpc\":\"2.0\",\"id\":\"owned\",\"method\":\"tools/call\",\"params\":{\"name\":\"node.set_widget\",\"arguments\":"+invocation+",\"_meta\":"+metadata()+"}}",71));
        auto callback=pending.callback_event();assert(!pending.session.next_output());
        uint64_t callback_ticket=999;assert(!pending.session.accept(callback.first,callback.second,&callback_ticket));assert(callback_ticket==71);
        oa_appmodel_event unrelated=callback.first;unrelated.request=0;assert(!pending.session.accept(unrelated,callback.second,&callback_ticket));assert(callback_ticket==0);
        if(eof)pending.session.retire();else assert(!pending.session.receive(R"({"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":"owned"}})",72));
        assert(!pending.session.next_output()&&pending.fixture.setter_calls==0);
        assert(pending.fixture.callback(callback.first,callback.second,true));pending.pump();
        auto completed=pending.session.next_output();assert(completed&&completed->ticket==71&&completed->bytes.empty());
        assert(!pending.session.next_output()&&pending.fixture.setter_calls==1);
    }
    assert(f.session.receive(R"({"jsonrpc":"2.0","id":2,"method":"ping"})",81));
    oa_appmodel_event notice{};notice.kind=OA_APPMODEL_TOOLS;f.session.accept(notice,{});
    f.session.retire();auto silent=f.session.next_output();assert(silent&&silent->ticket==81&&silent->bytes.empty());assert(!f.session.next_output());
    McpFixture compatibility;assert(compatibility.session.receive(R"({"jsonrpc":"2.0","id":1,"method":"ping"})",91));compatibility.session.retire();assert(!compatibility.session.next_frame());
    std::cout<<"MCP opaque host tickets and silent terminal completion PASS\n";
}

static void dynamic_notifications() {
    McpFixture f;
    auto drain=[&](){std::vector<std::string> names;while(auto raw=f.session.next_frame()){auto message=Json::parse(*raw);auto params=message.get("params");names.push_back(message.member_text("method")+(params&&params->get("_meta")?" on 3":""));}return names;};
    f.rpc(R"({"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}})");
    f.rpc(R"({"jsonrpc":"2.0","id":2,"method":"resources/subscribe","params":{"uri":"appmodel://graph"}})");
    assert(!f.session.receive("{\"jsonrpc\":\"2.0\",\"id\":3,\"method\":\"subscriptions/listen\",\"params\":{\"_meta\":"+metadata()+",\"notifications\":{\"toolsListChanged\":true,\"resourcesListChanged\":true,\"resourceSubscriptions\":[\"appmodel://graph\"]}}}"));drain();
    auto assert_notices=[&](std::vector<std::string> expected){f.pump();assert(drain()==expected);};
    rec::CommandSpec command{};command.name="node.extra";command.title="Extra";command.class_=rec::CommandClass::Read;command.input_schema="{}";command.output_schema="{}";auto raw=rec::to_json(command);ok(oa_appmodel_command(f.fixture.core,span(raw),601,nullptr));assert_notices({"notifications/tools/list_changed","notifications/tools/list_changed on 3"});
    ok(oa_appmodel_withdraw_command(f.fixture.core,span(command.name),nullptr));assert_notices({"notifications/tools/list_changed","notifications/tools/list_changed on 3"});
    oa_appmodel_context other=0;const std::string name="sketch",empty="[]";ok(oa_appmodel_context_open(f.fixture.core,span(name),span(name),{span(empty),span(empty)},&other,nullptr));assert_notices({"notifications/resources/list_changed","notifications/resources/list_changed on 3"});
    ok(oa_appmodel_replace(f.fixture.core,f.fixture.context,f.fixture.projection(),nullptr));assert_notices({"notifications/resources/updated","notifications/resources/updated on 3"});
    ok(oa_appmodel_context_close(f.fixture.core,other,nullptr));assert_notices({"notifications/resources/list_changed","notifications/resources/list_changed on 3"});
    ok(oa_appmodel_context_close(f.fixture.core,f.fixture.context,nullptr));assert_notices({"notifications/resources/updated","notifications/resources/updated on 3","notifications/resources/list_changed","notifications/resources/list_changed on 3"});
    f.session.retire();const std::string kind=rec::to_json(rec::Kind{"extra","Extra","{}",{}});ok(oa_appmodel_kind(f.fixture.core,span(kind),nullptr));assert_notices({});
    for(const auto& version:{"2025-11-25","2025-06-18","2025-03-26","2024-11-05"}){McpFixture legacy;auto answer=legacy.rpc("{\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"initialize\",\"params\":{\"protocolVersion\":"+quote(version)+"}}");assert(at(at(answer,"result"),"protocolVersion").text()==version);}
    {McpFixture empty;auto result=empty.rpc("{\"jsonrpc\":\"2.0\",\"id\":9,\"method\":\"subscriptions/listen\",\"params\":{\"_meta\":"+metadata()+",\"notifications\":{\"unknown\":true}}}");assert(at(at(result,"result"),"resultType").text()=="complete");assert(!empty.notices.empty());oa_appmodel_event event{};event.kind=OA_APPMODEL_TOOLS;empty.session.accept(event,{});assert(!empty.session.next_frame());}
    {McpFixture legacy;legacy.rpc(R"({"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}})");legacy.rpc(R"({"jsonrpc":"2.0","id":2,"method":"resources/subscribe","params":{"uri":"appmodel://graph"}})");legacy.rpc(R"({"jsonrpc":"2.0","id":3,"method":"resources/unsubscribe","params":{"uri":"appmodel://graph"}})");++legacy.fixture.value;legacy.fixture.update();ok(oa_appmodel_commit(legacy.fixture.core,legacy.fixture.context,0,legacy.fixture.projection(),nullptr));legacy.pump();assert(!legacy.session.next_frame());}
    {McpFixture unsupported;auto meta=metadata();auto pos=meta.find("2026-07-28");meta.replace(pos,10,"2026-08-01");auto result=unsupported.rpc("{\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"server/discover\",\"params\":{\"_meta\":"+meta+"}}");const auto& error=at(result,"error");assert(at(error,"code").raw=="-32022"&&at(at(error,"data"),"supported").array.size()==5&&at(at(error,"data"),"requested").text()=="2026-08-01");}
    std::cout<<"MCP real registry and context notices PASS\n";
}
static void exact_numeric_projection() {
    for(const auto& number:{"9007199254740993","0.12345678901234567890123456789","1e400","1e-400","1.2300e+2","-0"}){
        McpFixture f;auto invocation=rec::to_json(f.input("number"));f.session.receive("{\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"tools/call\",\"params\":{\"name\":\"node.set_widget\",\"arguments\":"+invocation+"}}");auto event=f.callback_event();
        const std::string effects="{\r\n \"n\": "+std::string(number)+", \"text\":\"<>& café 雪\\u0061\\n\" }";oa_appmodel_completion completion{};completion.effects=span(effects);completion.projection=f.fixture.projection();ok(oa_appmodel_complete(f.fixture.core,event.first.call,&completion,nullptr));f.pump();auto wire=f.session.next_frame();assert(wire);auto result=at(Json::parse(*wire),"result");auto canonical=at(at(result,"content").array[0],"text").text();auto structured=at(result,"structuredContent");auto record=Json::parse(canonical);assert(at(at(record,"effects"),"n").raw==number);assert(at(at(structured,"effects"),"n").raw==number);assert(at(record,"effects").raw==effects);
    }
    const std::string kind="CommandResult";rec::CommandResult result{};result.outcome=rec::CommandOutcome::Applied;result.effects="{}";auto raw=rec::to_json(result);auto key=raw.find("\"effects\"");auto start=raw.find(':',key)+1;rec::detail::Reader reader{raw};reader.pos=start;reader.skip_ws();start=reader.pos;reader.skip_value();
    for(const auto& bad:std::vector<std::string>{R"({"n":1,"n":2})",R"(0,"injected":true)",std::string("{\"x\":\"")+char(255)+"\"}"}){auto malformed=raw;malformed.replace(start,reader.pos-start,bad);char sentinel='!';oa_appmodel_buffer out{&sentinel,1,0};assert(oa_appmodel_tool_result(span(kind),span(malformed),&out)==OA_APPMODEL_INVALID&&sentinel=='!');}
    std::cout<<"MCP exact opaque numbers and invalid projection refusal PASS\n";
}
static void encoded_resources() {
    auto application=appmodel_corpus::field(appmodel_corpus::class_session(Json::parse(R"({"verb":"touch","mode":"apply","class":"edit","proposable":false,"outcome":"applied"})")),"application");appmodel_corpus::editable(application);
    const std::string context="canvas /+Ω",id="node /+雪",uri="appmodel://canvas%20%2F%2B%CE%A9",entity_uri=uri+"/entity/node%20%2F%2B%E9%9B%AA";
    application.object["context"].object["context"]=Json::parse(quote(context));application.object["entities"]=Json::parse("[{\"id\":"+quote(id)+",\"kind\":\"item\",\"properties\":{}}]");McpFixture<appmodel_corpus::Declared> f(application);
    for(bool modern:{false,true}){
        auto suffix=modern?",\"_meta\":"+metadata():"";
        auto present=f.rpc("{\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"resources/read\",\"params\":{\"uri\":"+quote(entity_uri)+suffix+"}}");auto record=Json::parse(at(at(at(present,"result"),"contents").array[0],"text").text());assert(at(record,"entities").array.size()==1&&at(at(record,"entities").array[0],"id").text()==id);assert(at(at(record,"entities").array[0],"properties").object.empty());
        for(const auto& missing:std::vector<std::string>{uri+"/entity/missing%2F%E9%9B%AA",uri+"/entity/%FF",uri+"/entity/%",uri+"/entity/node+%2F%2B%E9%9B%AA"}){auto absent=f.rpc("{\"jsonrpc\":\"2.0\",\"id\":2,\"method\":\"resources/read\",\"params\":{\"uri\":"+quote(missing)+suffix+"}}");assert(at(at(absent,"error"),"code").raw==(modern?"-32602":"-32002"));assert(at(at(at(absent,"error"),"data"),"uri").text()==missing);}
    }
    std::cout<<"MCP percent-encoded context and empty-property entity resources PASS\n";
}
static void numeric_id_cancellation() {
    for(const auto& spelling:std::vector<std::pair<std::string,std::string>>{{"1.0","1"},{"1","1.0"}}){
        McpFixture f;auto listen=[&](const std::string& id){assert(!f.session.receive("{\"jsonrpc\":\"2.0\",\"id\":"+id+",\"method\":\"subscriptions/listen\",\"params\":{\"_meta\":"+metadata()+",\"notifications\":{\"toolsListChanged\":true}}}"));assert(f.session.next_frame());};listen(spelling.first);listen("\"1\"");
        f.session.receive("{\"jsonrpc\":\"2.0\",\"method\":\"notifications/cancelled\",\"params\":{\"requestId\":"+spelling.second+"}}");oa_appmodel_event event{};event.kind=OA_APPMODEL_TOOLS;f.session.accept(event,{});auto survivor=f.session.next_frame();assert(survivor);auto parsed=Json::parse(*survivor);auto id=at(at(at(parsed,"params"),"_meta"),"io.modelcontextprotocol/subscriptionId");assert(id.type=='"'&&id.text()=="1"&&!f.session.next_frame());
        f.session.receive(R"({"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":"1"}})");
        auto input=rec::to_json(f.input("numeric-cancel"));assert(f.session.receive("{\"jsonrpc\":\"2.0\",\"id\":"+spelling.first+",\"method\":\"tools/call\",\"params\":{\"name\":\"node.set_widget\",\"arguments\":"+input+",\"_meta\":"+metadata()+"}}"));auto callback=f.callback_event();f.session.receive("{\"jsonrpc\":\"2.0\",\"method\":\"notifications/cancelled\",\"params\":{\"requestId\":"+spelling.second+"}}");assert(f.fixture.callback(callback.first,callback.second,true));f.pump();assert(f.fixture.setter_calls==1&&!f.session.next_frame());
    }
    std::cout<<"MCP numeric ID reverse cancellation preserves string ID PASS\n";
}
static void opaque_snapshot_resources() {
    for(const auto& number:{"9007199254740993","0.12345678901234567890123456789","1e400","1e-400","1.2300e+2","-0"}){
        McpFixture f;const std::string kind=rec::to_json(rec::Kind{"opaque","Opaque","{}",{}});ok(oa_appmodel_kind(f.fixture.core,span(kind),nullptr));
        const std::string properties="{\r\n \"n\": "+std::string(number)+", \"text\":\"<>& café 雪\\u0061\\n\" }",entities="[{\"id\":\"n\",\"kind\":\"opaque\",\"label\":\"\",\"properties\":"+properties+"}]",name="opaque",empty="[]";oa_appmodel_context context=0;ok(oa_appmodel_context_open(f.fixture.core,span(name),span(name),{span(entities),span(empty)},&context,nullptr));f.pump();
        auto answer=f.rpc(R"({"jsonrpc":"2.0","id":1,"method":"resources/read","params":{"uri":"appmodel://opaque/entity/n"}})");auto text=at(at(at(answer,"result"),"contents").array[0],"text").text();auto snapshot=rec::from_json<rec::ContextSnapshot>(text);assert(snapshot.entities.size()==1&&snapshot.entities[0].properties==properties&&rec::to_json(snapshot)==text);assert(at(Json::parse(snapshot.entities[0].properties),"n").raw==number);
        for(const auto& bad:std::vector<std::string>{R"({"n":1,"n":2})",R"(0,"injected":true)",std::string("{\"text\":\"")+char(255)+"\"}"}){
            const std::string invalid="[{\"id\":\"n\",\"kind\":\"opaque\",\"label\":\"\",\"properties\":"+bad+"}]",missing="malformed";oa_appmodel_context refused=0;assert(oa_appmodel_context_open(f.fixture.core,span(missing),span(missing),{span(invalid),span(empty)},&refused,nullptr)==OA_APPMODEL_INVALID);auto absent=f.rpc(R"({"jsonrpc":"2.0","id":2,"method":"resources/read","params":{"uri":"appmodel://malformed/entity/n"}})");assert(at(at(absent,"error"),"code").raw=="-32002"&&!absent.get("result"));
        }
    }
    std::cout<<"MCP opaque Snapshot resource text and pre-publication refusal PASS\n";
}

static void session_activation_catalogues() {
    McpFixture host;
    Session a{host.fixture.core,"a"},b{host.fixture.core,"b"},plain{host.fixture.core,"plain"};
    const std::string verb=R"({"name":"launch","class":"reveal","input_schema":{"type":"object","required":["x"],"properties":{"x":{"type":"integer"}},"additionalProperties":false}})";
    oa_appmodel_error refused{};
    assert(a.activation("first",R"({"name":"bad","class":"unknown","input_schema":{}})",503,&refused)==OA_APPMODEL_INVALID);
    assert(refused.word&&std::string(refused.word)=="bad_enum");
    ok(a.activation("first",verb,501));ok(b.activation("second",verb,502));
    assert(a.activation("first",verb,501)==OA_APPMODEL_INVALID);
    assert(a.activation("first",R"({"name":"app_read","class":"read","input_schema":{}})",503)==OA_APPMODEL_INVALID);
    assert(a.activation("first",R"({"name":"bad","class":"read","input_schema":{"unknown":true}})",503)==OA_APPMODEL_INVALID);
    assert(a.tool_kind("launch")=="HostActivationResult"&&b.tool_kind("launch")=="HostActivationResult");
    assert(plain.tool_kind("launch").empty()&&plain.tool_kind("node.set_widget")=="CommandResult"&&plain.tool_kind("unknown").empty());
    std::vector<std::pair<oa_appmodel_event,std::string>> callbacks;
    std::vector<uint64_t> released;
    auto pump=[&] {
        for(size_t n=0;n<128;++n){
            oa_appmodel_event e{};oa_appmodel_buffer out{host.fixture.buffer.data(),host.fixture.buffer.size(),0};
            auto status=oa_appmodel_next(host.fixture.core,&e,&out,nullptr);if(status==OA_APPMODEL_EMPTY)return;ok(status);
            std::string body(out.data,out.size);a.accept(e,body);b.accept(e,body);plain.accept(e,body);
            if(e.kind==OA_APPMODEL_ACTIVATE)callbacks.push_back({e,body});
            if(e.kind==OA_APPMODEL_RELEASE)released.push_back(e.callback);
        }
        throw std::runtime_error("activation fixture event bound");
    };
    auto reply=[](Session& session){while(auto frame=session.next_frame()){auto value=Json::parse(*frame);if(value.get("id"))return value;}throw std::runtime_error("activation reply absent");};
    auto list=[&](Session& session){session.receive(R"({"jsonrpc":"2.0","id":1,"method":"tools/list"})");pump();return reply(session);};
    auto has_launch=[](const Json& response){for(const auto& tool:at(at(response,"result"),"tools").array)if(at(tool,"name").text()=="launch")return true;return false;};
    assert(has_launch(list(a))&&has_launch(list(b))&&!has_launch(list(plain)));
    a.receive(R"({"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"launch","arguments":{"x":"wrong"}}})");
    assert(at(at(reply(a),"error"),"code").raw=="-32602");pump();assert(callbacks.empty());
    plain.receive(R"({"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"launch","arguments":{"x":1}}})");
    assert(at(at(reply(plain),"error"),"code").raw=="-32602");
    a.receive(R"({"jsonrpc":"2.0","id":11,"method":"tools/call","params":{"name":"launch","arguments":{"x": 1}}})",101);
    b.receive(R"({"jsonrpc":"2.0","id":12,"method":"tools/call","params":{"name":"launch","arguments":{"x": 2}}})",102);
    pump();assert(callbacks.size()==2&&callbacks[0].first.callback==501&&callbacks[1].first.callback==502);
    assert(callbacks[0].second==R"({"x": 1})"&&callbacks[1].second==R"({"x": 2})");
    a.retire();pump();assert(std::find(released.begin(),released.end(),501)==released.end());
    const std::string applied=R"({"outcome":"applied","reason":""})";
    for(const auto& call:callbacks)ok(oa_appmodel_complete_activation(host.fixture.core,call.first.call,span(applied),nullptr));
    pump();auto silent=a.next_output();assert(silent&&silent->ticket==101&&silent->bytes.empty()&&!a.next_output());
    auto visible=b.next_output();assert(visible&&visible->ticket==102&&at(Json::parse(visible->bytes),"id").raw=="12");
    assert(std::find(released.begin(),released.end(),501)!=released.end());
    b.receive(R"({"jsonrpc":"2.0","id":13,"method":"tools/call","params":{"name":"launch","arguments":{"x":3}}})");
    pump();assert(callbacks.size()==3&&callbacks.back().first.callback==502);
    ok(oa_appmodel_complete_activation(host.fixture.core,callbacks.back().first.call,span(applied),nullptr));pump();assert(reply(b).get("result"));
    // Shared opaque tokens have one core registration reference per session.
    Session c{host.fixture.core,"c"},d{host.fixture.core,"d"};ok(c.activation("same",verb,503));ok(d.activation("same",verb,503));
    c.retire();pump();assert(std::find(released.begin(),released.end(),503)==released.end());
    d.retire();pump();assert(std::count(released.begin(),released.end(),503)==1);
    std::cout<<"MCP per-session activation catalogue and callback retention PASS\n";
}

static void callback_fault_projection() {
    for(int retirement=0;retirement<3;++retirement){
        McpFixture f;Session other{f.fixture.core,"other"};
        auto raw=rec::to_json(f.input("fault"));
        auto meta=retirement==1?",\"_meta\":"+metadata():"";
        assert(f.session.receive("{\"jsonrpc\":\"2.0\",\"id\":41,\"method\":\"tools/call\",\"params\":{\"name\":\"node.set_widget\",\"arguments\":"+raw+meta+"}}",700+retirement));
        auto callback=f.callback_event();
        if(retirement==1)f.session.receive(R"({"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":41}})");
        if(retirement==2)f.session.retire();
        ok(oa_appmodel_callback_fault(f.fixture.core,callback.first.call,nullptr));
        bool received=false;
        for(size_t n=0;n<64;++n){oa_appmodel_event e{};oa_appmodel_buffer out{f.fixture.buffer.data(),f.fixture.buffer.size(),0};auto status=oa_appmodel_next(f.fixture.core,&e,&out,nullptr);if(status==OA_APPMODEL_EMPTY)break;ok(status);std::string body(out.data,out.size);
            uint64_t ticket=999;assert(!other.accept(e,body,&ticket)&&ticket==0);
            if(e.kind==OA_APPMODEL_FAULT){assert(body.empty()&&e.request==callback.first.request);received=f.session.accept(e,body);}
            else f.session.accept(e,body);
        }
        assert(received);auto frame=f.session.next_output();assert(frame&&frame->ticket==uint64_t(700+retirement));
        if(retirement)assert(frame->bytes.empty());
        else {auto response=Json::parse(frame->bytes);assert(at(response,"id").raw=="41"&&at(at(response,"error"),"code").raw=="-32603"&&!response.get("result"));}
        assert(!f.session.next_output()&&f.fixture.setter_calls==0);
    }
    std::cout<<"MCP scalar callback fault own-call and silent terminal completion PASS\n";
}

static void aggregate_changes_pages(const std::filesystem::path& directory) {
    McpFixture<appmodel_corpus::Declared> host(appmodel_corpus::base_application(directory));
    auto& app=host.fixture;auto after=appmodel_corpus::revision(app);std::vector<std::string> revisions;
    for(char letter:{'a','b','c'}){app.entity("n1").object["properties"].object["text"]=Json::parse(quote(std::string(40000,letter)));appmodel_corpus::commit(app);revisions.push_back(appmodel_corpus::revision(app));}
    for(const auto& revision:revisions){
        auto arguments="{\"context\":"+appmodel_corpus::reference(app)+",\"after_revision\":"+quote(after)+",\"wait_ms\":0}";
        auto reply=host.rpc("{\"jsonrpc\":\"2.0\",\"id\":"+std::to_string(++host.serial)+",\"method\":\"tools/call\",\"params\":{\"name\":\"app_changes\",\"arguments\":"+arguments+"}}");
        assert(reply.raw.size()<1048576&&!reply.get("error"));const auto& result=at(reply,"result");
        auto canonical=at(at(result,"content").array.at(0),"text").text();auto page=Json::parse(canonical);
        assert(rec::core::equal(page,at(result,"structuredContent"))&&at(page,"changes").array.size()==1&&at(page,"revision").text()==revision);
        after=revision;
    }
    auto quiet=appmodel_corpus::changes(app,after);assert(at(quiet,"changes").array.empty()&&at(quiet,"revision").text()==after);
    auto alive=host.rpc(R"({"jsonrpc":"2.0","id":"still-open","method":"tools/list"})");assert(alive.get("result")&&!alive.get("error"));
    std::cout<<"MCP bounded aggregate changes preserve canonical/structured body and live session PASS\n";
}

static std::string escaped_budget(const std::string& pattern,size_t budget) {
    auto cost=quote(pattern).size()-2;assert(cost>0);std::string out;
    for(size_t n=0;n<budget/cost;++n)out+=pattern;
    out.append(budget%cost,'x');assert(quote(out).size()==budget+2);return out;
}

static Json changes_rpc(McpFixture<appmodel_corpus::Declared>& host,const std::string& after) {
    auto args="{\"context\":"+appmodel_corpus::reference(host.fixture)+",\"after_revision\":"+quote(after)+",\"wait_ms\":0}";
    return host.rpc("{\"jsonrpc\":\"2.0\",\"id\":"+std::to_string(++host.serial)+",\"method\":\"tools/call\",\"params\":{\"name\":\"app_changes\",\"arguments\":"+args+"}}");
}

static void maximum_owned_wrappers(const std::filesystem::path& directory) {
    const std::vector<std::pair<std::string,std::string>> patterns={{"quotes","\""},{"backslashes","\\"},{"html","<>&"},{"separators","\xe2\x80\xa8\xe2\x80\xa9"},{"non-ascii","caf\xc3\xa9\xe9\x9b\xaa"},{"controls",std::string("\x01\n\t\r\b\f",6)},{"mixed","\"\\<&\xe2\x80\xa8\x01"}};
    std::vector<std::string> failures;
    for(const auto& pattern:patterns)try{
        auto declared=appmodel_corpus::base_application(directory);auto& spec=declared.object["commands"].array[0];spec.object["class"]=Json::parse("\"read\"");spec.object["undoable"]=Json::parse("false");spec.object["proposable"]=Json::parse("false");
        McpFixture<appmodel_corpus::Declared> host(declared);auto& app=host.fixture;auto before=appmodel_corpus::revision(app);
        rec::CommandResult expected{};expected.outcome=rec::CommandOutcome::Applied;expected.revision=before;expected.effects="{\"blob\":\"\"}";
        auto effects="{\"blob\":"+quote(escaped_budget(pattern.second,262144-rec::to_json(expected).size()))+'}';
        app.callback_override=[&](const auto& event,const auto&){if(event.kind!=OA_APPMODEL_COMMAND)return false;oa_appmodel_completion out{};out.effects=span(effects);out.projection=app.projection();ok(oa_appmodel_complete(app.core,event.call,&out,nullptr));return true;};
        auto arguments=appmodel_corpus::invocation(app,"apply","","").encode();
        auto reply=host.rpc("{\"jsonrpc\":\"2.0\",\"id\":\"max-result\",\"method\":\"tools/call\",\"params\":{\"name\":\"note.set_text\",\"arguments\":"+arguments+"}}");
        appmodel_corpus::require(!reply.get("error"),"maximum result produced MCP error");const auto& result=at(reply,"result");auto canonical=at(at(result,"content").array.at(0),"text").text();auto record=Json::parse(canonical);
        std::cout<<"MCP max-result "<<pattern.first<<" record="<<canonical.size()<<" body="<<reply.raw.size()<<'\n';
        appmodel_corpus::require(canonical.size()==262144&&at(record,"outcome").text()=="applied"&&rec::core::equal(record,at(result,"structuredContent")),"maximum result reference/projection changed");
        appmodel_corpus::require(reply.raw.size()<=1048576,"max-result body exceeds IPC-F1: "+std::to_string(reply.raw.size()));
        auto alive=host.rpc(R"({"jsonrpc":"2.0","id":"alive","method":"tools/list"})");appmodel_corpus::require(alive.get("result")!=nullptr,"maximum result ended session");
    }catch(const std::exception& error){failures.push_back("max-result "+pattern.first+": "+error.what());std::cerr<<failures.back()<<'\n';}
    for(const auto& pattern:patterns)try{
        // Measure the maximum accepted encoded change against the actual core.
        // Fresh fixtures keep every probe independent; no private revision name
        // or patch-size formula supplies the boundary.
        auto probe=[&](size_t budget,bool report){
            auto declared=appmodel_corpus::base_application(directory);appmodel_corpus::set_bound(declared,"snapshot_bytes",4096);appmodel_corpus::set_bound(declared,"change_bytes",262144);
            McpFixture<appmodel_corpus::Declared> host(declared);auto& app=host.fixture;auto before=appmodel_corpus::revision(app);
            app.entity("n1").object["properties"].object["text"]=Json::parse(quote(escaped_budget(pattern.second,budget)));appmodel_corpus::commit(app);
            auto reply=changes_rpc(host,before);appmodel_corpus::require(!reply.get("error"),"maximum change produced MCP error");const auto& result=at(reply,"result");auto canonical=at(at(result,"content").array.at(0),"text").text();auto page=Json::parse(canonical);
            appmodel_corpus::require(rec::core::equal(page,at(result,"structuredContent")),"maximum change canonical/structured views differ");
            if(at(page,"outcome").text()=="gap")return false;
            appmodel_corpus::require(at(page,"changes").array.size()==1,"first-change exception dropped change");auto size=rec::to_json(rec::from_json<rec::Change>(at(page,"changes").array[0].raw)).size();
            appmodel_corpus::require(reply.raw.size()<=1048576,"max-change body exceeds IPC-F1: "+std::to_string(reply.raw.size()));
            if(report){std::cout<<"MCP max-change "<<pattern.first<<" change="<<size<<" batch="<<canonical.size()<<" body="<<reply.raw.size()<<'\n';appmodel_corpus::require(size==262144,"maximum change did not reach exact boundary");auto alive=host.rpc(R"({"jsonrpc":"2.0","id":"alive","method":"tools/list"})");appmodel_corpus::require(alive.get("result")!=nullptr,"maximum change ended session");}
            return true;
        };
        size_t lo=0,hi=262145;while(lo+1<hi){auto mid=(lo+hi)/2;if(probe(mid,false))lo=mid;else hi=mid;}appmodel_corpus::require(probe(lo,true),"maximum change unavailable");
    }catch(const std::exception& error){failures.push_back("max-change "+pattern.first+": "+error.what());std::cerr<<failures.back()<<'\n';}
    appmodel_corpus::require(failures.empty(),"maximum owned wrapper failures: "+std::to_string(failures.size()));
}

static void source_record_frame(const std::string& kind,const std::string& method,const std::string& canonical,size_t A,size_t L) {
    // The generated record reader and the native owned-reply encoder are the
    // boundaries under test. The sizing record replaces a correlated fixture
    // reply; SDK stdio serialization is not an IPC-F1 encoder.
    oa_appmodel_buffer checked{};assert(oa_appmodel_tool_result(span(kind),span(canonical),&checked)==OA_APPMODEL_BUFFER);
    std::vector<char> storage(checked.size);checked.data=storage.data();checked.capacity=storage.size();ok(oa_appmodel_tool_result(span(kind),span(canonical),&checked));
    McpFixture host;std::string arguments="{}";
    if(method=="node.set_widget")arguments=rec::to_json(host.input("source-frame"));
    else if(method=="app_read")arguments=rec::to_json(rec::ReadRequest{host.fixture.ref(),{},"",1024});
    else if(method=="app_changes")arguments="{\"context\":"+rec::to_json(host.fixture.ref())+",\"after_revision\":\"\",\"wait_ms\":0}";
    const std::string id="oa-"+std::to_string(std::numeric_limits<uint64_t>::max());
    host.session.receive("{\"jsonrpc\":\"2.0\",\"id\":"+quote(id)+",\"method\":\"tools/call\",\"params\":{\"name\":"+quote(method)+",\"arguments\":"+arguments+"}}");
    bool delivered=false;
    for(size_t n=0;n<64&&!delivered;++n){oa_appmodel_event event{};oa_appmodel_buffer out{host.fixture.buffer.data(),host.fixture.buffer.size(),0};ok(oa_appmodel_next(host.fixture.core,&event,&out,nullptr));std::string body(out.data,out.size);
        if(event.kind==OA_APPMODEL_REPLY){delivered=host.session.accept(event,canonical);assert(delivered);}
        else if(!host.session.accept(event,body))host.fixture.callback(event,body,true);
    }
    assert(delivered);auto frame=host.session.next_frame();assert(frame);auto reply=Json::parse(*frame);const auto& result=at(reply,"result");
    const auto& text=at(at(result,"content").array.at(0),"text");const auto& structured=at(result,"structuredContent");
    appmodel_corpus::require(text.text()==canonical&&rec::core::equal(Json::parse(canonical),structured),"native frame changed canonical/structured record");
    const size_t T=text.raw.size()-2,S=structured.raw.size(),E=frame->size()-T-S,bound=3*A+2*L+E;
    std::cout<<"FAC-M31 source "<<kind<<" A="<<A<<" L="<<L<<" T="<<T<<" S="<<S<<" E="<<E<<" body="<<frame->size()<<" bound="<<bound<<'\n';
    appmodel_corpus::require(E<=115+std::to_string(std::numeric_limits<uint64_t>::max()).size(),"native envelope exceeded source header bound");
    appmodel_corpus::require(frame->size()<=bound&&bound<=1048576,"native generated worst record exceeded IPC-F1 source bound");
    auto ping=host.rpc(R"({"jsonrpc":"2.0","id":"next-ping","method":"ping"})");appmodel_corpus::require(ping.get("result")!=nullptr&&!ping.get("error"),"native worst record ended owned session");
}

static void source_worst_records() {
    std::vector<std::string> failures;
    auto run=[&](const std::string& name,const std::function<void()>& test){try{test();}catch(const std::exception& error){failures.push_back(name+": "+error.what());std::cerr<<failures.back()<<'\n';}};
    run("CommandResult",[]{rec::CommandResult record{};record.outcome=rec::CommandOutcome::Applied;record.revision="r1";record.effects="{\"blob\":\"\"}";auto baseline=rec::to_json(record).size();record.effects="{\"blob\":"+quote(escaped_budget("\\",262144-baseline))+'}';auto raw=rec::to_json(record);assert(raw.size()==262144);source_record_frame("CommandResult","node.set_widget",raw,raw.size(),0);});
    run("ContextSnapshot",[]{rec::ContextSnapshot record{};record.outcome=rec::ReadingOutcome::Page;record.context={"i1","graph","e1"};record.revision="r1";record.entities.push_back({"object:1","node",std::string(256,'\\'),"","{\"steps\":12,\"blob\":\"\"}"});auto baseline=rec::to_json(record).size();record.entities[0].properties="{\"steps\":12,\"blob\":"+quote(escaped_budget("\\",262144-baseline))+'}';auto raw=rec::to_json(record);assert(raw.size()==262144);source_record_frame("ContextSnapshot","app_read",raw,raw.size(),0);});
    run("ChangeBatch",[]{rec::ChangeBatch record{};record.outcome=rec::ReadingOutcome::Page;record.context={"i1","graph","e1"};record.revision="r1";record.changes.push_back({"r0","r1",R"([{"op":"add","path":"/entities/object:1/properties/blob","value":""}])"});auto baseline=rec::to_json(record).size();record.changes[0].patch="[{\"op\":\"add\",\"path\":\"/entities/object:1/properties/blob\",\"value\":"+quote(escaped_budget("\\",262144-baseline))+"}]";auto raw=rec::to_json(record);assert(raw.size()==262144);source_record_frame("ChangeBatch","app_changes",raw,raw.size(),0);});
    run("DescriptionResult",[]{rec::Description description{};description.version="appmodel@1";description.bounds={262144,262144,16,16,16};description.kinds.push_back({"a",std::string(256,'\\'),"{}",{}});rec::CommandSpec command{};command.name="a.a";command.title=std::string(256,'\\');command.class_=rec::CommandClass::Read;command.input_schema=command.output_schema="{}";command.targets={"a"};description.commands.push_back(command);description.extensions={"a"};
        // Unknown one-byte extensions are carried by the generated profile;
        // readers ignore them. Targets name the declared one-byte kind. Short
        // entries maximize description lines while remaining valid records.
        auto baseline=rec::to_json(description).size();description.extensions.push_back("a");description.commands[0].targets.push_back("a");auto step=rec::to_json(description).size()-baseline;description.extensions.pop_back();description.commands[0].targets.pop_back();
        auto count=(262144-baseline)/step;description.extensions.insert(description.extensions.end(),count,"a");description.commands[0].targets.insert(description.commands[0].targets.end(),count,"a");auto remaining=262144-rec::to_json(description).size();description.commands[0].description=escaped_budget("\\",remaining);assert(description.commands[0].description.size()<=4096);
        auto raw_description=rec::to_json(description);assert(raw_description.size()==262144);size_t lines=static_cast<size_t>(std::count(raw_description.begin(),raw_description.end(),'\n'))+1;assert(lines<=65536);rec::DescriptionResult record{};record.outcome=rec::ReadingOutcome::Page;record.description=description;source_record_frame("DescriptionResult","app_describe",rec::to_json(record),raw_description.size(),lines);
    });
    appmodel_corpus::require(failures.empty(),"FAC-M31 source worst-record failures: "+std::to_string(failures.size()));
}

// FAC-M11: a core sends detail only to a gateway whose initialize lists the
// extension detail; the reason passes either way.
static void detail_negotiation() {
    for(int listed=0;listed<3;++listed){
        McpFixture f;
        if(listed==1)f.rpc(R"({"jsonrpc":"2.0","id":90,"method":"initialize","params":{"protocolVersion":"2025-06-18","_meta":{"org.openabstractions/appmodel":{"extensions":["detail"]}}}})");
        if(listed==2)f.rpc(R"({"jsonrpc":"2.0","id":90,"method":"initialize","params":{"protocolVersion":"2025-06-18"}})");
        auto ref=rec::to_json(f.fixture.ref());
        const std::string cause=R"({"reason":"app:page_unresponsive","detail":"The page stopped answering."})";
        ok(oa_appmodel_context_close_cause(f.fixture.core,f.fixture.context,span(cause),nullptr));
        auto text=f.invoke("app_read","{\"context\":"+ref+",\"entities\":[],\"cursor\":\"\",\"limit\":10}");
        auto read=rec::from_json<rec::ContextSnapshot>(text);
        assert(read.outcome==rec::ReadingOutcome::Unavailable&&read.reason=="app:page_unresponsive");
        assert(f.detail==(listed==1?"The page stopped answering.":""));
        auto call=rec::from_json<rec::CommandResult>(f.invoke("node.set_widget",rec::to_json(rec::Invocation{rec::from_json<rec::ContextRef>(ref),R"({"node":"object:1","value":20})",rec::InvokeMode::Apply,"r1","k",""})));
        assert(call.outcome==rec::CommandOutcome::Unavailable&&call.reason=="app:page_unresponsive");
        assert(f.detail==(listed==1?"The page stopped answering.":""));
    }
    struct CloseDetail { std::string cause, want; };
    const CloseDetail close_details[] = {
        {R"({"reason":"app:page_error","detail":"Escap\u0065d text."})", "Escaped text."},
        {R"({"reason":"app:page_error","detail":"Control\u0085character."})", ""},
    };
    for (const auto& row : close_details) {
        McpFixture f;
        f.rpc(R"({"jsonrpc":"2.0","id":90,"method":"initialize","params":{"protocolVersion":"2025-06-18","_meta":{"org.openabstractions/appmodel":{"extensions":["detail"]}}}})");
        auto ref = rec::to_json(f.fixture.ref());
        ok(oa_appmodel_context_close_cause(f.fixture.core, f.fixture.context, span(row.cause), nullptr));
        auto text = f.invoke("app_read", "{\"context\":" + ref + ",\"entities\":[],\"cursor\":\"\",\"limit\":10}");
        auto read = rec::from_json<rec::ContextSnapshot>(text);
        appmodel_corpus::require(read.outcome == rec::ReadingOutcome::Unavailable && read.reason == "app:page_error",
                                  "close detail changed the reason or failed to close the context");
        appmodel_corpus::require(f.detail == row.want, "close detail was not decoded and filtered");
    }
    // An application's refusal: its app: sentence passes; a sentence beside
    // another reason, or a malformed one, is dropped (FAC-M11).
    const std::string sentence="The page threw a TypeError while editing the canvas.";
    struct Row{std::string outcome,reason,detail,want;};
    for(const auto& row:std::vector<Row>{{"unknown","app:page_error",sentence,sentence},{"invalid","app:page_error",sentence,sentence},
            {"unknown","page_error",sentence,""},{"invalid","entity",sentence,""},{"unknown","app:page_error","line\nbreak",""},
            {"unknown","app:page_error",std::string(257,'a'),""},{"unknown","app:page_error","\xc2\x85",""},{"unknown","app:page_error","\xff",""}}){
        McpFixture f;f.rpc(R"({"jsonrpc":"2.0","id":90,"method":"initialize","params":{"protocolVersion":"2025-06-18","_meta":{"org.openabstractions/appmodel":{"extensions":["detail"]}}}})");
        f.session.receive("{\"jsonrpc\":\"2.0\",\"id\":91,\"method\":\"tools/call\",\"params\":{\"name\":\"node.set_widget\",\"arguments\":"+rec::to_json(f.input("row"))+"}}");
        auto event=f.callback_event();const std::string effects="{}";oa_appmodel_completion out{};out.outcome=span(row.outcome);out.reason=span(row.reason);out.effects=span(effects);out.detail=span(row.detail);out.projection=f.fixture.projection();
        ok(oa_appmodel_complete(f.fixture.core,event.first.call,&out,nullptr));f.pump();auto wire=f.session.next_frame();assert(wire);
        auto result=at(Json::parse(*wire),"result");auto meta=result.object.find("_meta");
        assert((meta==result.object.end()?std::string():at(at(meta->second,"org.openabstractions/appmodel"),"detail").text())==row.want);
    }
    std::cout<<"MCP detail negotiation PASS\n";
}

// FAC-M9: the gateway's by_person mark in a tools/call's _meta reaches the
// application as a property of the call, and a repeat that differs in it is
// a repeat with different arguments.
static void person_mark() {
    McpFixture f;int n=0;
    auto marked=[&](const std::string& key,bool person){
        auto meta=person?std::string(R"(,"_meta":{"org.openabstractions/appmodel":{"by_person":true}})"):std::string();
        f.session.receive("{\"jsonrpc\":\"2.0\",\"id\":"+std::to_string(100+n++)+",\"method\":\"tools/call\",\"params\":{\"name\":\"node.set_widget\",\"arguments\":"+rec::to_json(f.input(key))+meta+"}}");
        auto event=f.callback_event();int seen=-1;oa_appmodel_error e{};ok(oa_appmodel_call_by_person(f.fixture.core,event.first.call,&seen,&e));
        assert(f.fixture.callback(event.first,event.second,true));f.pump();assert(f.session.next_frame());return seen;
    };
    assert(marked("person",true)==1);assert(marked("agent",false)==0);
    auto repeat=rec::from_json<rec::CommandResult>(f.invoke("node.set_widget",rec::to_json(f.input("person"))));
    assert(repeat.outcome==rec::CommandOutcome::Invalid&&repeat.reason=="idempotency_key");
    std::cout<<"MCP person mark PASS\n";
}

int main(int argc,char** argv) {
    auto group=argc>1?std::string(argv[1]):"all";
    if(group=="all"||group=="callback"||group=="name-boundary"){McpFixture host;command_name_boundary_cases(host.fixture);}
    if(group=="all"||group=="envelopes")malformed_envelopes();
    if(group=="all"||group=="refusals")typed_refusals();
    if(group=="all"||group=="versions"){versions_subscriptions_and_resources();std::cerr<<"dynamic notifications BEGIN\n";dynamic_notifications();std::cerr<<"encoded resources BEGIN\n";encoded_resources();numeric_id_cancellation();}
    if(group=="all"||group=="retirement"){cancellation_and_retirement();host_tickets();session_activation_catalogues();callback_fault_projection();}
    if(group=="all"||group=="callback"){McpFixture shared;callback_slice(shared.fixture);std::cout<<"shared native MCP callback slice PASS\n";}
    if(group=="all"||group=="refusals"){exact_numeric_projection();opaque_snapshot_resources();detail_negotiation();person_mark();}
    if(group=="corpus"){
        if(argc!=3)throw std::runtime_error("corpus directory required");
        appmodel_corpus::configure_envelope_schema(argv[2]);
        std::vector<std::string> failures;
        try{aggregate_changes_pages(argv[2]);}catch(const std::exception& error){failures.push_back(error.what());std::cerr<<"aggregate-pages: "<<error.what()<<'\n';}
        try{maximum_owned_wrappers(argv[2]);}catch(const std::exception& error){failures.push_back(error.what());std::cerr<<"maximum-wrappers: "<<error.what()<<'\n';}
        try{source_worst_records();}catch(const std::exception& error){failures.push_back(error.what());std::cerr<<"source-worst-records: "<<error.what()<<'\n';}
        try{appmodel_corpus::run_all(argv[2],[](const auto& session,const auto& name){McpFixture<appmodel_corpus::Declared> host(appmodel_corpus::field(session,"application"));appmodel_corpus::replay(host.fixture,session,name);});}catch(const std::exception& error){failures.push_back(error.what());std::cerr<<"retained-corpus: "<<error.what()<<'\n';}
        appmodel_corpus::require(failures.empty(),"MCP aggregate/corpus failures: "+std::to_string(failures.size()));
        std::cout<<"retained canonical corpus through shared native MCP PASS\n";
    }
}
