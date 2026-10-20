#pragma once
#ifdef NDEBUG
#error AppModel canonical receiving requires always-enabled assertions
#endif
#include <abstraction/facade/appmodel.h>
#include <abstraction/facade/appmodel/rec.h>
#include "appmodel_json.hpp"
#include <cassert>
#include <iostream>
#include <stdexcept>
#include <vector>
#include <functional>

namespace rec = abstraction::facade::appmodel;
inline oa_appmodel_bytes span(const std::string& s) { return {s.data(), s.size()}; }
inline void ok(oa_appmodel_status s) { if (s != OA_APPMODEL_OK) throw std::runtime_error("native status " + std::to_string(s)); }
struct Fixture {
    oa_appmodel* core = nullptr;
    oa_appmodel_context context = 0;
    std::string entities, collections = "[]";
    int value = 12, setter_calls = 0, callback_calls = 0;
    std::vector<char> buffer = std::vector<char>(1048576);
    std::function<std::string(const std::string&, const std::string&, bool)> transport;
    Fixture() {
        const std::string instance = "owned-graph-fixture", extensions = "[\"proposal\",\"undo\"]";
        auto bounds = rec::to_json(rec::ContextBounds{262144, 65536, 256, 16, 16});
        ok(oa_appmodel_create(span(instance), span(bounds), span(extensions), &core, nullptr));
        rec::Kind kind{"node", "Node", "{\"type\":\"object\",\"properties\":{\"steps\":{\"type\":\"integer\",\"minimum\":1,\"maximum\":10000}},\"required\":[\"steps\"]}", {}};
        auto raw = rec::to_json(kind); ok(oa_appmodel_kind(core, span(raw), nullptr));
        rec::CommandSpec command{}; command.name = "node.set_widget"; command.title = "Set steps";
        command.class_ = rec::CommandClass::Edit;
        command.input_schema = "{\"type\":\"object\",\"properties\":{\"node\":{\"type\":\"string\"},\"value\":{\"type\":\"integer\",\"minimum\":1,\"maximum\":10000}},\"required\":[\"node\",\"value\"],\"additionalProperties\":false}";
        command.output_schema = "{\"type\":\"object\"}"; command.targets = {"node"}; command.proposable = true;
        raw = rec::to_json(command); ok(oa_appmodel_command(core, span(raw), 41, nullptr));
        update(); const std::string name = "graph", title = "Workflow";
        ok(oa_appmodel_context_open(core, span(name), span(title), projection(), &context, nullptr));
    }
    ~Fixture() { oa_appmodel_destroy(core); }
    void update() {
        rec::Entity e{"object:1", "node", "KSampler", "", "{\"steps\":" + std::to_string(value) + "}"};
        entities = '[' + rec::to_json(e) + ']';
    }
    oa_appmodel_projection projection() { return {span(entities), span(collections)}; }
    rec::ContextRef ref() {
        oa_appmodel_buffer out{buffer.data(), buffer.size(), 0};
        ok(oa_appmodel_context_ref(core, context, &out, nullptr));
        return rec::from_json<rec::ContextRef>({buffer.data(), out.size});
    }
    std::string request(const std::string& method, const std::string& raw, bool execute = true) {
        if (transport) return transport(method, raw, execute);
        auto id = oa_appmodel_request_id(core);
        ok(oa_appmodel_submit(core, id, span(method), span(raw), nullptr));
        for (size_t n = 0; n < 64; ++n) {
            oa_appmodel_event event{}; oa_appmodel_buffer out{buffer.data(), buffer.size(), 0};
            auto status = oa_appmodel_next(core, &event, &out, nullptr);
            if (status == OA_APPMODEL_EMPTY) throw std::runtime_error("missing response");
            ok(status); std::string body(buffer.data(), out.size);
            if (event.kind == OA_APPMODEL_REPLY && event.request == id) return body;
            callback(event, body, execute);
        }
        throw std::runtime_error("event bound");
    }
    bool callback(const oa_appmodel_event& event, const std::string& body, bool execute) {
            if (event.kind == OA_APPMODEL_READ) {
                ok(oa_appmodel_complete_read(core, event.call, projection(), nullptr)); return true;
            }
            if (event.kind == OA_APPMODEL_COMMAND) {
                if (!execute) throw std::runtime_error("refused call reached setter");
                ++callback_calls;
                auto inv = rec::from_json<rec::Invocation>(body);
                oa_appmodel_completion completion{};
                const std::string summary = "Set steps", effects = "{}";
                if (inv.mode == rec::InvokeMode::Apply) { ++setter_calls; value = 20; update(); }
                completion.summary = span(summary); completion.effects = span(effects); completion.projection = projection();
                ok(oa_appmodel_complete(core, event.call, &completion, nullptr));
            } else if (event.kind == OA_APPMODEL_REVEAL) {
                oa_appmodel_completion completion{}; completion.projection = projection();
                ok(oa_appmodel_complete(core, event.call, &completion, nullptr));
            } else return false;
            return true;
    }
    rec::ContextSnapshot read() {
        return rec::from_json<rec::ContextSnapshot>(request("app_read", rec::to_json(rec::ReadRequest{ref(), {}, "", 1024})));
    }
};

inline void command_name_boundary_cases(Fixture& f) {
    const std::string kind(64, 'a');
    auto raw = rec::to_json(rec::Kind{kind, "Long kind", "{}", {}});
    ok(oa_appmodel_kind(f.core, span(raw), nullptr));
    bool valid = true;
    for (size_t length : {127u, 128u, 129u}) {
        rec::CommandSpec command{}; command.name = kind + '.' + std::string(length - 65, 'b');
        command.title = "Boundary"; command.class_ = rec::CommandClass::Read;
        command.input_schema = command.output_schema = "{}"; command.targets = {kind};
        oa_appmodel_error prefix_error{};
        const std::string cls = length == 129 ? "invalid" : "read";
        auto prefix_status = oa_appmodel_declaration_prefix(f.core, span(command.name), span(cls), &prefix_error);
        valid = valid && prefix_status == (length <= 128 ? OA_APPMODEL_OK : OA_APPMODEL_INVALID);
        if (length == 129) valid = valid && prefix_error.word && std::string(prefix_error.word) == "name";
        if (length == 129) {
          for (bool targets : {true, false}) {
            auto bad = command;
            if (targets) bad.targets = {"absent"}; else bad.input_schema = R"({"$ref":"unsupported"})";
            raw = rec::to_json(bad); oa_appmodel_error error{};
            auto status = oa_appmodel_command(f.core, span(raw), 800, &error);
            std::cout << "command name 129 before " << (targets ? "targets" : "schema") << " status=" << status << " reason=" << (error.word ? error.word : "") << '\n';
            valid = valid && status == OA_APPMODEL_INVALID && error.word && std::string(error.word) == "name";
          }
        }
        raw = rec::to_json(command); oa_appmodel_error error{};
        auto status = oa_appmodel_command(f.core, span(raw), 800 + length, &error);
        std::cout << "command name " << length << " status=" << status << " reason=" << (error.word ? error.word : "") << '\n';
        valid = valid && status == (length <= 128 ? OA_APPMODEL_OK : OA_APPMODEL_INVALID);
        if (length == 129) valid = valid && error.word && std::string(error.word) == "name";
    }
    auto description = rec::from_json<rec::DescriptionResult>(f.request("app_describe", "{}"));
    if (!description.description) throw std::runtime_error("missing boundary description");
    bool found127 = false, found128 = false, found129 = false;
    for (const auto& command : description.description->commands) {
        if (command.name.substr(0, 64) != kind) continue;
        found127 |= command.name.size() == 127; found128 |= command.name.size() == 128; found129 |= command.name.size() == 129;
    }
    std::cout << "command description 127=" << found127 << " 128=" << found128 << " 129=" << found129 << std::endl;
    if (!valid || description.outcome != rec::ReadingOutcome::Page || !found127 || !found128 || found129)
        throw std::runtime_error("command total name boundary/precedence");
}

inline void schema_cases() {
    // Existing authoritative gateway vocabulary, received once in the common
    // core corpus. These cases perform native admission and real callbacks.
    struct Case { const char* schema; const char* value; bool valid; };
    const Case cases[] = {
        {R"({"type":"integer"})", "1.0", true},
        {R"({"type":"integer"})", "1e0", true},
        {R"({"type":"integer"})", "1.5", false},
        {R"({"enum":[{"a":1,"b":2}]})", R"({"b":2,"a":1.0})", true},
        {R"({"minimum":9007199254740993})", "9007199254740992", false},
        {R"({"minimum":9007199254740993})", "9007199254740993", true},
        {R"({"minimum":1e999999999999999999999999})", "1", false},
        {R"({"minimum":-1e999999999999999999999999})", "0", true},
        {R"({"maximum":1e-999999999999999999999999})", "1", false},
        {R"({"type":["string","null"]})", "null", true},
        {R"({"const":{"x":[1,2]}})", R"({"x":[1,3]})", false},
        {R"({"type":"string","minLength":2,"maxLength":2})", "\"\xf0\x9f\x98\x80" "a\"", true},
        {R"({"type":"string","minLength":2})", "\"\xf0\x9f\x98\x80\"", false},
        {R"({"type":"array","minItems":1,"maxItems":2,"items":false})", "[]", false},
        {R"({"type":"object","additionalProperties":{"type":"integer"}})", R"({"n":1})", true},
        {R"({"type":"object","additionalProperties":{"type":"integer"}})", R"({"n":false})", false},
    };
    Fixture f; size_t n = 0;
    for (const auto& c : cases) {
        rec::CommandSpec spec{}; spec.name = "node.schema" + std::to_string(n++); spec.title = spec.name;
        spec.class_ = rec::CommandClass::Edit; spec.proposable = true; spec.output_schema = "{}";
        spec.input_schema = std::string(R"({"type":"object","properties":{"value":)") + c.schema + R"(},"required":["value"],"additionalProperties":false})";
        auto raw = rec::to_json(spec); ok(oa_appmodel_command(f.core, span(raw), 100 + n, nullptr));
        rec::Invocation input{f.ref(), std::string("{\"value\":") + c.value + '}', rec::InvokeMode::Propose, "", "", ""};
        auto calls = f.callback_calls;
        auto answer = rec::from_json<rec::CommandResult>(f.request(spec.name, rec::to_json(input), c.valid));
        assert(answer.outcome == (c.valid ? rec::CommandOutcome::Proposed : rec::CommandOutcome::Invalid));
        assert(f.callback_calls == calls + (c.valid ? 1 : 0));
    }
    for (const auto* schema : {R"({"$ref":"https://example.invalid/schema"})", R"({"pattern":".*"})", R"({"oneOf":[{}]})", R"({"required":["x","x"]})", R"({"minimum":"1"})"}) {
        rec::CommandSpec spec{}; spec.name = "node.unsupported"; spec.title = spec.name;
        spec.class_ = rec::CommandClass::Read; spec.input_schema = schema; spec.output_schema = "{}";
        auto raw = rec::to_json(spec); oa_appmodel_error error{};
        assert(oa_appmodel_command(f.core, span(raw), 999, &error) == OA_APPMODEL_INVALID);
        assert(std::string(error.word) == "schema");
    }
}

inline std::pair<oa_appmodel_event, std::string> next_command(Fixture& f) {
    for (size_t n = 0; n < 64; ++n) {
        oa_appmodel_event event{}; oa_appmodel_buffer out{f.buffer.data(), f.buffer.size(), 0};
        ok(oa_appmodel_next(f.core, &event, &out, nullptr));
        if (event.kind == OA_APPMODEL_COMMAND) return {event, std::string(f.buffer.data(), out.size)};
    }
    throw std::runtime_error("missing callback");
}

inline void bytes_and_lifetime_cases() {
    Fixture f;
    const std::string properties = R"({ "steps" : 12, "z" : [ 1e400, {"x": 3} ], "a":2 })";
    rec::Entity entity{"object:1", "node", "KSampler", "", properties};
    f.entities = '[' + rec::to_json(entity) + ']';
    ok(oa_appmodel_commit(f.core, f.context, 0, f.projection(), nullptr));
    assert(f.read().entities[0].properties == properties);
    auto initial = f.read();
    rec::Invocation input{f.ref(), "{ \"node\" : \"object:1\", \"value\" : 20 }", rec::InvokeMode::Apply, initial.revision, "held", ""};
    auto request = oa_appmodel_request_id(f.core); const std::string method = "node.set_widget", raw = rec::to_json(input);
    ok(oa_appmodel_submit(f.core, request, span(method), span(raw), nullptr));
    auto held = next_command(f);
    assert(rec::from_json<rec::Invocation>(held.second).arguments == input.arguments);
    assert(oa_appmodel_destroy(f.core) == OA_APPMODEL_BUSY);
    f.value = 40; f.update(); ok(oa_appmodel_replace(f.core, f.context, f.projection(), nullptr));
    const auto replacement = f.read();
    f.value = 99; f.update(); oa_appmodel_error error{};
    assert(oa_appmodel_commit(f.core, f.context, held.first.call, f.projection(), &error) == OA_APPMODEL_INVALID);
    assert(std::string(error.word) == "stale");
    oa_appmodel_completion completion{}; completion.projection = f.projection();
    ok(oa_appmodel_complete(f.core, held.first.call, &completion, nullptr));
    bool answered = false;
    for (size_t n = 0; n < 64; ++n) {
        oa_appmodel_event event{}; oa_appmodel_buffer out{f.buffer.data(), f.buffer.size(), 0};
        auto status = oa_appmodel_next(f.core, &event, &out, nullptr);
        if (status == OA_APPMODEL_EMPTY) break;
        ok(status);
        if (event.kind == OA_APPMODEL_REPLY && event.request == request) {
            auto answer = rec::from_json<rec::CommandResult>({f.buffer.data(), out.size});
            assert(answer.outcome == rec::CommandOutcome::Stale && answer.reason == "epoch" && answer.revision.empty()); answered = true;
        }
    }
    assert(answered);
    const auto after = f.read();
    assert(after.revision == replacement.revision && after.entities[0].properties == replacement.entities[0].properties);
    // Hidden-field removal rebuilds only its containing object; every retained
    // descendant span remains opaque and exact.
    rec::Kind secret{"secret", "Secret", "{\"type\":\"object\"}", {{"token", rec::FieldRole::Secret}}};
    auto secret_raw = rec::to_json(secret); ok(oa_appmodel_kind(f.core, span(secret_raw), nullptr));
    rec::Entity hidden{"opaque", "secret", "", "", R"({"token":"hidden-value","keep":{ "n" : 1e400 }})"};
    f.entities = '[' + rec::to_json(hidden) + ']';
    ok(oa_appmodel_commit(f.core, f.context, 0, f.projection(), nullptr));
    auto filtered = f.read().entities[0].properties;
    assert(filtered.find("hidden-value") == std::string::npos && filtered.find("{ \"n\" : 1e400 }") != std::string::npos);
}

inline void selection_projection_cases() {
    Fixture f; auto original=f.read().revision;
    const std::string good=R"([{"view":"canvas","entities":["object:1"],"focus":"object:1"}])";
    ok(oa_appmodel_set_selections(f.core,f.context,0,span(good),nullptr));
    assert(f.read().selections.size()==1);
    const std::string malformed=R"([{"view":"other","entities":[],"focus":""},{"view":7}])";
    assert(oa_appmodel_set_selections(f.core,f.context,0,span(malformed),nullptr)==OA_APPMODEL_INVALID);
    assert(f.read().selections[0].view=="canvas" && f.read().revision==original);
    assert(oa_appmodel_set_selections(f.core,999999,0,span("[]"),nullptr)==OA_APPMODEL_INVALID);
    rec::ReadRequest read;read.context=f.ref();read.limit=1024;auto request=oa_appmodel_request_id(f.core);
    ok(oa_appmodel_submit(f.core,request,span("app_read"),span(rec::to_json(read)),nullptr));
    oa_appmodel_event event{};oa_appmodel_buffer out{f.buffer.data(),f.buffer.size(),0};
    do {out.size=0;ok(oa_appmodel_next(f.core,&event,&out,nullptr));} while(event.kind!=OA_APPMODEL_READ);
    ok(oa_appmodel_replace(f.core,f.context,f.projection(),nullptr));
    assert(oa_appmodel_set_selections(f.core,f.context,event.call,span("[]"),nullptr)==OA_APPMODEL_INVALID);
    ok(oa_appmodel_complete_read(f.core,event.call,f.projection(),nullptr));
    ok(oa_appmodel_set_selections(f.core,f.context,0,span("[]"),nullptr));
    assert(f.read().selections.empty());
    ok(oa_appmodel_context_close(f.core,f.context,nullptr));
    assert(oa_appmodel_set_selections(f.core,f.context,0,span(good),nullptr)==OA_APPMODEL_INVALID);
    std::cout << "atomic selection callback projection PASS\n";
}
inline void registration_priority_cases() {
    Fixture f;rec::CommandSpec spec{};spec.name="node.other";spec.title="Other";spec.class_=rec::CommandClass::Edit;spec.input_schema=spec.output_schema="{}";
    for(const auto& test:std::vector<std::pair<std::string,std::string>>{{"Bad","name"},{"node.set_widget","name"},{"absent.other","kind"},{"node.other","class"}}) {
        auto name=span(test.first);const std::string unknown="unknown";auto cls=span(unknown);oa_appmodel_error prefix{};
        assert(oa_appmodel_declaration_prefix(f.core,name,cls,&prefix)==OA_APPMODEL_INVALID && std::string(prefix.word)==test.second);
        spec.name=test.first;auto value=abstraction::facade::appmodel::core::Json::parse(rec::to_json(spec));
        value.modified=true;value.object["class"]=abstraction::facade::appmodel::core::Json::parse("\"unknown\"");
        oa_appmodel_error error{};auto raw=value.encode();
        assert(oa_appmodel_command(f.core,span(raw),99,&error)==OA_APPMODEL_INVALID && std::string(error.word)==test.second);
    }
    spec.name="node.other";auto good=rec::to_json(spec);
    for(const auto& raw:std::vector<std::string>{"{",good.substr(0,good.size()-1)+",\"extra\":1}",good.substr(0,good.size()-1)+",\"name\":\"node.again\"}"})
        assert(oa_appmodel_command(f.core,span(raw),99,nullptr)==OA_APPMODEL_INVALID);
    auto description=rec::from_json<rec::DescriptionResult>(f.request("app_describe","{}"));assert(description.description && description.description->commands.size()==1);
    spec.name="node.commit";spec.class_=rec::CommandClass::Commit;spec.proposable=true;
    auto raw=rec::to_json(spec);ok(oa_appmodel_command(f.core,span(raw),99,nullptr));
    std::cout << "native registration priority and no-publication controls PASS\n";
}
inline void commit_patch_cases() {
    Fixture f;const auto before=f.read().revision;f.value=14;f.update();auto captured=f.entities;
    auto projection=oa_appmodel_projection{span(captured),span(f.collections)};char sentinel='!';oa_appmodel_buffer patch{&sentinel,1,0};
    assert(oa_appmodel_commit_patch(f.core,f.context,0,projection,&patch,nullptr)==OA_APPMODEL_BUFFER && sentinel=='!');
    assert(f.read().revision==before);oa_appmodel_event event{};oa_appmodel_buffer notice{f.buffer.data(),f.buffer.size(),0};assert(oa_appmodel_next(f.core,&event,&notice,nullptr)==OA_APPMODEL_EMPTY);
    std::vector<char> storage(patch.size);patch.data=storage.data();patch.capacity=storage.size();
    f.value=16;f.update();ok(oa_appmodel_commit(f.core,f.context,0,f.projection(),nullptr));const auto concurrent=f.read().revision;
    ok(oa_appmodel_commit_patch(f.core,f.context,0,projection,&patch,nullptr));auto returned=abstraction::facade::appmodel::core::Json::parse({patch.data,patch.size});assert(returned.array.size()==1 && returned.array[0].member_text("op")=="replace");
    auto after=f.read();assert(after.revision!=concurrent && after.entities[0].properties.find("14")!=std::string::npos);
    ok(oa_appmodel_commit_patch(f.core,f.context,0,projection,&patch,nullptr));assert(patch.size==0 && f.read().revision==after.revision);
    const std::string invalid_text="invalid";auto invalid=oa_appmodel_projection{span(invalid_text),span(f.collections)};
    assert(oa_appmodel_commit_patch(f.core,f.context,0,invalid,&patch,nullptr)==OA_APPMODEL_INVALID && f.read().revision==after.revision);
    std::cout << "commit patch capacity-before-publication and current-state retry PASS\n";
}
inline void pointer_host_cases() {
    const std::string instance_text="pointer-host",extension_text="[]",application_text="panel",version_text="0",response_text="{\"outcome\":\"applied\",\"reason\":\"\"}";
    std::string bounds=rec::to_json(rec::ContextBounds{262144,65536,256,16,16});auto instance=span(instance_text),limits=span(bounds),extensions=span(extension_text);
    oa_appmodel* model=nullptr;assert(oa_appmodel_create_p(nullptr,&limits,&extensions,&model,nullptr)==OA_APPMODEL_INVALID && !model);
    ok(oa_appmodel_create_p(&instance,&limits,&extensions,&model,nullptr));
    const std::string declaration=R"({"name":"open","class":"reveal","input_schema":{"type":"object","properties":{},"additionalProperties":false}})";
    auto app=span(application_text),verb=span(declaration);
    oa_appmodel_session* session=nullptr;auto version=span(version_text);assert(oa_appmodel_session_create_p(model,nullptr,&version,&session)==OA_APPMODEL_INVALID && !session);ok(oa_appmodel_session_create_p(model,&app,&version,&session));
    assert(oa_appmodel_session_activation_p(session,nullptr,&verb,7,nullptr)==OA_APPMODEL_INVALID);ok(oa_appmodel_session_activation_p(session,&app,&verb,7,nullptr));
    const std::string request=R"({"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"open","arguments":{}}})";auto frame=span(request);int responding=0;
    assert(oa_appmodel_session_receive_p(session,99,nullptr,&responding)==OA_APPMODEL_INVALID);ok(oa_appmodel_session_receive_p(session,99,&frame,&responding));assert(responding);
    std::vector<char> storage(1048576);bool replied=false;
    for(size_t n=0;n<64 && !replied;++n){oa_appmodel_event event{};oa_appmodel_buffer out{storage.data(),storage.size(),0};ok(oa_appmodel_next(model,&event,&out,nullptr));auto canonical=oa_appmodel_bytes{out.data,out.size};int consumed=0;uint64_t ticket=0;
        assert(oa_appmodel_session_accept_p(session,&event,nullptr,&consumed,&ticket)==OA_APPMODEL_INVALID);ok(oa_appmodel_session_accept_p(session,&event,&canonical,&consumed,&ticket));
        if(event.kind==OA_APPMODEL_ACTIVATE){assert(!consumed && ticket==99);assert(oa_appmodel_complete_activation_p(model,event.call,nullptr,nullptr)==OA_APPMODEL_INVALID);auto result=span(response_text);ok(oa_appmodel_complete_activation_p(model,event.call,&result,nullptr));}
        if(event.kind==OA_APPMODEL_REPLY){assert(consumed);oa_appmodel_buffer result{storage.data(),storage.size(),0};ok(oa_appmodel_session_next(session,&ticket,&result));assert(ticket==99 && std::string(result.data,result.size).find("applied")!=std::string::npos);replied=true;}
    }
    assert(replied);ok(oa_appmodel_session_destroy(session));ok(oa_appmodel_destroy(model));std::cout << "pointer-only native host forwarding PASS\n";
}
inline void callback_fault_replay_cases() {
    Fixture f;auto initial=f.read().revision;
    auto raw=rec::to_json(rec::Invocation{f.ref(),R"({"node":"object:1","value":20})",rec::InvokeMode::Apply,initial,"fault-key",""});
    const std::string method="node.set_widget";auto request=oa_appmodel_request_id(f.core);
    ok(oa_appmodel_submit(f.core,request,span(method),span(raw),nullptr));bool failed=false;uint64_t call=0;
    while(!failed){oa_appmodel_event event{};oa_appmodel_buffer out{f.buffer.data(),f.buffer.size(),0};ok(oa_appmodel_next(f.core,&event,&out,nullptr));
        if(event.kind==OA_APPMODEL_COMMAND){call=event.call;f.value=18;f.update();ok(oa_appmodel_commit(f.core,f.context,call,f.projection(),nullptr));ok(oa_appmodel_callback_fault(f.core,call,nullptr));}
        if(event.kind==OA_APPMODEL_FAULT){assert(event.request==request);failed=true;}}
    assert(call && oa_appmodel_callback_fault(f.core,call,nullptr)==OA_APPMODEL_INVALID);auto committed=f.read().revision;assert(committed!=initial);
    request=oa_appmodel_request_id(f.core);ok(oa_appmodel_submit(f.core,request,span(method),span(raw),nullptr));failed=false;
    while(!failed){oa_appmodel_event event{};oa_appmodel_buffer out{f.buffer.data(),f.buffer.size(),0};ok(oa_appmodel_next(f.core,&event,&out,nullptr));
        assert(event.kind!=OA_APPMODEL_COMMAND);if(event.kind==OA_APPMODEL_FAULT){assert(event.request==request);failed=true;}}
    assert(f.read().revision==committed && f.callback_calls==0);std::cout<<"callback fault terminal replay and committed-step retention PASS\n";
}
inline void callback_slice(Fixture& f) {
    const auto initial = f.read();
    auto description = rec::from_json<rec::DescriptionResult>(f.request("app_describe", "{}"));
    assert(description.description && description.description->commands.size() == 1);
    rec::Invocation inv{f.ref(), "{ \"node\":\"object:1\", \"value\":20 }", rec::InvokeMode::Propose, initial.revision, "", ""};
    auto proposed = rec::from_json<rec::CommandResult>(f.request("node.set_widget", rec::to_json(inv)));
    assert(proposed.outcome == rec::CommandOutcome::Proposed && !proposed.proposal.empty());
    assert(f.setter_calls == 0 && f.read().revision == initial.revision);
    inv.mode = rec::InvokeMode::Apply; inv.idempotency_key = "apply-once";
    auto applied = rec::from_json<rec::CommandResult>(f.request("node.set_widget", rec::to_json(inv)));
    assert(applied.outcome == rec::CommandOutcome::Applied && applied.revision != initial.revision && applied.undo_group.empty());
    auto replay = rec::from_json<rec::CommandResult>(f.request("node.set_widget", rec::to_json(inv), false));
    assert(rec::to_json(replay) == rec::to_json(applied) && f.setter_calls == 1);
    inv.idempotency_key = "conflict";
    assert(rec::from_json<rec::CommandResult>(f.request("node.set_widget", rec::to_json(inv), false)).outcome == rec::CommandOutcome::Conflict);
    rec::Selection selection{"canvas", {"object:1"}, "object:1"}; auto raw = rec::to_json(selection);
    ok(oa_appmodel_select(f.core, f.context, span(raw), nullptr));
    const auto before_reveal = f.read();
    auto revealed = rec::from_json<rec::CommandResult>(f.request("app_reveal", rec::to_json(rec::Reveal{f.ref(), {"object:1"}, "highlight"})));
    auto after_reveal = f.read();
    assert(revealed.outcome == rec::CommandOutcome::Applied && after_reveal.revision == before_reveal.revision);
    assert(after_reveal.selections.size() == 1 && after_reveal.selections[0].focus == "object:1");
    f.value = 30; f.update(); ok(oa_appmodel_commit(f.core, f.context, 0, f.projection(), nullptr));
    auto edited = f.read(); assert(edited.revision != applied.revision);
    auto old_ref = f.ref(); ok(oa_appmodel_replace(f.core, f.context, f.projection(), nullptr));
    inv.context = old_ref; inv.idempotency_key = "old-workflow";
    assert(rec::from_json<rec::CommandResult>(f.request("node.set_widget", rec::to_json(inv), false)).outcome == rec::CommandOutcome::Stale);
    ok(oa_appmodel_close(f.core, nullptr));
    assert(rec::from_json<rec::CommandResult>(f.request("node.set_widget", rec::to_json(inv), false)).outcome == rec::CommandOutcome::Unavailable);
    assert(f.setter_calls == 1);
    std::cout << "shared AppModel graph callback slice PASS\n";
}
