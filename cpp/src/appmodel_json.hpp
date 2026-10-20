#pragma once

#include <abstraction/facade/appmodel/rec.h>
#include <algorithm>
#include <optional>
#include <set>

namespace abstraction::facade::appmodel::core {
namespace wire = abstraction::facade::appmodel;

// This view retains each original value's bytes. Generated readers remain the
// sole syntax/UTF-8/depth/duplicate-key owner, including refusal byte offsets.
struct Json {
    std::string raw;
    std::map<std::string, Json> object;
    std::vector<Json> array;
    char type = 'n';
    bool modified = false;
    static Json read(wire::detail::Reader& r) {
        r.skip_ws();
        const auto begin = r.pos;
        Json v; v.type = static_cast<char>(r.at());
        if (v.type == '{') {
            auto members = r.raw_map();
            for (auto& p : members) v.object.emplace(p.first, parse(p.second));
        } else if (v.type == '[') {
            r.enter(); ++r.pos; r.skip_ws();
            if (r.at() != ']') for (;;) {
                v.array.push_back(read(r)); r.skip_ws();
                if (r.at() != ',') break;
                ++r.pos;
            }
            if (r.at() != ']') r.refuse("malformed");
            ++r.pos; --r.depth;
        } else r.skip_value();
        v.raw = std::string(r.buf.substr(begin, r.pos - begin));
        return v;
    }
    static Json parse(std::string_view bytes) {
        wire::detail::Reader r{bytes};
        // Validate the complete original input before traversing subspans, so
        // an inner refusal retains its offset in the original document.
        r.skip_ws(); r.skip_value(); r.skip_ws();
        if (r.pos != bytes.size()) r.refuse("trailing_bytes");
        r.pos = 0; r.depth = 0;
        return read(r);
    }
    std::string text() const {
        wire::detail::Reader r{raw}; return r.str();
    }
    bool number() const { return type == '-' || (type >= '0' && type <= '9'); }
    const Json* get(const std::string& name) const {
        auto i = object.find(name); return i == object.end() ? nullptr : &i->second;
    }
    std::string member_text(const std::string& name, std::string fallback = {}) const {
        auto p = get(name); return p && p->type == '"' ? p->text() : fallback;
    }
    std::string encode() const {
        if (!modified && !raw.empty()) return raw;
        if (type != '{' && type != '[') return raw;
        std::string out(1, type); bool comma = false;
        if (type == '{') for (const auto& p : object) {
            if (comma) out += ','; comma = true;
            wire::detail::esc(out, p.first); out += ':'; out += p.second.encode();
        } else for (const auto& p : array) {
            if (comma) out += ','; comma = true; out += p.encode();
        }
        out += type == '{' ? '}' : ']'; return out;
    }
};

// Read the cause's shape. The core applies its fail-open reason and detail
// rules after decoding, using the same JSON syntax checks as other records.
inline std::optional<wire::ApplicationCause> application_cause(std::string_view text) {
    const auto json = Json::parse(text);
    if (json.type != '{') return std::nullopt;
    wire::ApplicationCause out;
    bool reason = false;
    for (const auto& [key, value] : json.object) {
        if (value.type != '"' || (key != "reason" && key != "detail")) return std::nullopt;
        if (key == "reason") {
            out.reason = value.text();
            reason = true;
        } else {
            out.detail = value.text();
        }
    }
    if (!reason) return std::nullopt;
    return out;
}

// Exact decimal comparison, matching the existing gateway schema owner. An
// exponent is kept as a signed decimal spelling; 1e999999999 never allocates
// exponent-sized storage. Working storage is bounded by the input spelling.
struct Order {
    bool negative = false; std::string digits = "0";
    explicit Order(std::string s = "0") {
        if (!s.empty() && (s[0] == '-' || s[0] == '+')) { negative = s[0] == '-'; s.erase(0, 1); }
        auto first = s.find_first_not_of('0'); digits = first == std::string::npos ? "0" : s.substr(first);
        if (digits == "0") negative = false;
    }
    int compare(const Order& b) const {
        if (negative != b.negative) return negative ? -1 : 1;
        int c = digits.size() == b.digits.size() ? digits.compare(b.digits) : digits.size() < b.digits.size() ? -1 : 1;
        return negative ? -c : c;
    }
    void add(int64_t n) {
        Order b(std::to_string(n));
        if (negative == b.negative) {
            std::string out; int carry = 0;
            for (size_t i = 0; i < std::max(digits.size(), b.digits.size()) || carry; ++i) {
                int sum = carry + (i < digits.size() ? digits[digits.size() - 1 - i] - '0' : 0)
                    + (i < b.digits.size() ? b.digits[b.digits.size() - 1 - i] - '0' : 0);
                out += char('0' + sum % 10); carry = sum / 10;
            }
            std::reverse(out.begin(), out.end()); digits = out; return;
        }
        auto less = [](const std::string& a, const std::string& b) { return a.size() != b.size() ? a.size() < b.size() : a < b; };
        std::string a = digits, sub = b.digits;
        if (less(a, sub)) { std::swap(a, sub); negative = b.negative; }
        int borrow = 0;
        for (size_t i = 0; i < a.size(); ++i) {
            int value = a[a.size() - 1 - i] - '0' - borrow - (i < sub.size() ? sub[sub.size() - 1 - i] - '0' : 0);
            borrow = value < 0; a[a.size() - 1 - i] = char('0' + value + (borrow ? 10 : 0));
        }
        auto first = a.find_first_not_of('0'); digits = first == std::string::npos ? "0" : a.substr(first);
        if (digits == "0") negative = false;
    }
};
struct Decimal {
    int sign = 0; std::string digits; Order order;
    explicit Decimal(std::string raw) {
        sign = raw[0] == '-' ? -1 : 1; if (sign < 0) raw.erase(0, 1);
        auto e = raw.find_first_of("eE");
        order = Order(e == std::string::npos ? "0" : raw.substr(e + 1));
        auto mantissa = raw.substr(0, e); auto dot = mantissa.find('.');
        auto integer = dot == std::string::npos ? mantissa.size() : dot;
        if (dot != std::string::npos) mantissa.erase(dot, 1);
        auto leading = mantissa.find_first_not_of('0');
        if (leading == std::string::npos) { sign = 0; order = Order(); return; }
        order.add(static_cast<int64_t>(integer) - static_cast<int64_t>(leading));
        digits = mantissa.substr(leading); digits.erase(digits.find_last_not_of('0') + 1);
    }
    bool integer() const { return sign == 0 || order.compare(Order(std::to_string(digits.size()))) >= 0; }
    int compare(const Decimal& b) const {
        if (sign != b.sign) return sign < b.sign ? -1 : 1;
        if (!sign) return 0;
        if (auto c = order.compare(b.order)) return c * sign;
        for (size_t i = 0; i < std::max(digits.size(), b.digits.size()); ++i) {
            char a = i < digits.size() ? digits[i] : '0', v = i < b.digits.size() ? b.digits[i] : '0';
            if (a != v) return (a < v ? -1 : 1) * sign;
        }
        return 0;
    }
};
inline bool equal(const Json& a, const Json& b) {
    if (a.number() || b.number()) return a.number() && b.number() && Decimal(a.raw).compare(Decimal(b.raw)) == 0;
    if (a.type == '{' && b.type == '{') {
        if (a.object.size() != b.object.size()) return false;
        for (const auto& p : a.object) {
            auto q = b.get(p.first); if (!q || !equal(p.second, *q)) return false;
        }
        return true;
    }
    if (a.type == '[' && b.type == '[') {
        if (a.array.size() != b.array.size()) return false;
        for (size_t i = 0; i < a.array.size(); ++i) if (!equal(a.array[i], b.array[i])) return false;
        return true;
    }
    if (a.type == '"' && b.type == '"') return a.text() == b.text();
    return a.raw == b.raw;
}

inline bool typed(const std::string& type, const Json& value) {
    return type == "object" ? value.type == '{' : type == "array" ? value.type == '['
        : type == "string" ? value.type == '"' : type == "boolean" ? value.type == 't' || value.type == 'f'
        : type == "null" ? value.type == 'n' : type == "number" ? value.number()
        : type == "integer" && value.number() && Decimal(value.raw).integer();
}
inline bool schema_supported(const Json& schema) {
    if (schema.type == 't' || schema.type == 'f') return true;
    if (schema.type != '{') return false;
    for (const auto& p : schema.object) {
        const auto& k = p.first; const auto& v = p.second;
        if (k == "type") {
            auto valid = [](const Json& t) { if (t.type != '"') return false; auto s = t.text(); return s == "object" || s == "array" || s == "string" || s == "boolean" || s == "null" || s == "integer" || s == "number"; };
            if (v.type == '[') { if (v.array.empty()) return false; for (const auto& t : v.array) if (!valid(t)) return false; }
            else if (!valid(v)) return false;
        } else if (k == "enum") { if (v.type != '[' || v.array.empty()) return false; }
        else if (k == "const") {}
        else if (k == "properties") { if (v.type != '{') return false; for (const auto& child : v.object) if (!schema_supported(child.second)) return false; }
        else if (k == "required") {
            if (v.type != '[') return false; std::set<std::string> seen;
            for (const auto& name : v.array) if (name.type != '"' || !seen.insert(name.text()).second) return false;
        } else if (k == "additionalProperties" || k == "items") { if (!schema_supported(v)) return false; }
        else if (k == "minimum" || k == "maximum") { if (!v.number()) return false; }
        else if (k == "minLength" || k == "maxLength" || k == "minItems" || k == "maxItems") { if (!v.number() || !Decimal(v.raw).integer() || Decimal(v.raw).sign < 0) return false; }
        else if (k == "title" || k == "description") { if (v.type != '"') return false; }
        else return false;
    }
    return true;
}
inline bool schema_ok(const Json& schema, const Json& value) {
    if (schema.type == 't' || schema.type == 'f') return schema.type == 't';
    if (auto type = schema.get("type")) {
        if (type->type == '[') { if (std::none_of(type->array.begin(), type->array.end(), [&](const Json& t) { return typed(t.text(), value); })) return false; }
        else if (!typed(type->text(), value)) return false;
    }
    if (auto e = schema.get("enum")) {
        if (std::none_of(e->array.begin(), e->array.end(), [&](const Json& v) { return equal(v, value); })) return false;
    }
    if (auto c = schema.get("const")) if (!equal(*c, value)) return false;
    if (value.number()) {
        const Decimal n(value.raw);
        if (auto p = schema.get("minimum")) if (n.compare(Decimal(p->raw)) < 0) return false;
        if (auto p = schema.get("maximum")) if (n.compare(Decimal(p->raw)) > 0) return false;
    }
    auto within = [&](size_t n, const char* low, const char* high) {
        const Decimal size(std::to_string(n));
        auto l = schema.get(low), h = schema.get(high);
        return (!l || size.compare(Decimal(l->raw)) >= 0) && (!h || size.compare(Decimal(h->raw)) <= 0);
    };
    if (value.type == '"') { auto s = value.text(); size_t count = 0; for (unsigned char c : s) if ((c & 0xc0) != 0x80) ++count; if (!within(count, "minLength", "maxLength")) return false; }
    if (value.type == '[' && !within(value.array.size(), "minItems", "maxItems")) return false;
    if (value.type == '[') if (auto items = schema.get("items")) {
        for (const auto& item : value.array) if (!schema_ok(*items, item)) return false;
    }
    if (value.type == '{') {
        if (auto required = schema.get("required")) for (const auto& name : required->array)
            if (name.type != '"' || !value.get(name.text())) return false;
        auto properties = schema.get("properties");
        auto additional = schema.get("additionalProperties");
        for (const auto& item : value.object) {
            auto property = properties ? properties->get(item.first) : nullptr;
            if (property ? !schema_ok(*property, item.second) : additional && !schema_ok(*additional, item.second)) return false;
        }
    }
    return true;
}

inline std::string quote(const std::string& s) { std::string out; wire::detail::esc(out, s); return out; }
inline std::string pointer(const std::string& part) {
    std::string out;
    for (char c : part) out += c == '~' ? "~0" : c == '/' ? "~1" : std::string(1, c);
    return out;
}
inline void collection_ops(const Json& old, const Json& now, const std::string& path, std::vector<std::string>& ops) {
    std::vector<std::string> current, wanted;
    std::map<std::string,size_t> rank;
    for(const auto& id:old.array) current.push_back(id.text());
    for(const auto& id:now.array) {rank[id.text()]=wanted.size();wanted.push_back(id.text());}
    for(size_t i=current.size();i-->0;) if(!rank.count(current[i])) {
        ops.push_back("{\"op\":\"remove\",\"path\":"+quote(path+'/'+std::to_string(i))+"}");current.erase(current.begin()+i);
    }
    // Preserve a longest already-ordered subsequence, as the original binding
    // does, so a single moved member produces one move rather than resets.
    std::vector<size_t> tails, previous(current.size(),current.size());
    for(size_t i=0;i<current.size();++i) {
        auto at=std::lower_bound(tails.begin(),tails.end(),rank.at(current[i]),[&](size_t index,size_t value){return rank.at(current[index])<value;});
        size_t n=at-tails.begin();if(n)previous[i]=tails[n-1];if(at==tails.end())tails.push_back(i);else *at=i;
    }
    std::set<std::string> staying;
    for(size_t i=tails.empty()?current.size():tails.back();i<current.size();i=previous[i])staying.insert(current[i]);
    for(size_t i=0;i<wanted.size();++i) if(!staying.count(wanted[i])) {
        auto old_at=std::find(current.begin(),current.end(),wanted[i]);size_t from=old_at-current.begin();bool held=old_at!=current.end();
        if(held)current.erase(old_at);
        size_t to=i?std::find(current.begin(),current.end(),wanted[i-1])-current.begin()+1:0;
        if(!held)ops.push_back("{\"op\":\"add\",\"path\":"+quote(path+'/'+std::to_string(to))+",\"value\":"+quote(wanted[i])+"}");
        else if(from!=to)ops.push_back("{\"op\":\"move\",\"from\":"+quote(path+'/'+std::to_string(from))+",\"path\":"+quote(path+'/'+std::to_string(to))+"}");
        current.insert(current.begin()+to,wanted[i]);
    }
}
inline void diff(const Json& old, const Json& now, const std::string& path,
                 std::vector<std::string>& operations, std::vector<std::string>& paths, bool delta=false) {
    if (old.type == '{' && now.type == '{') {
        for (const auto& p : old.object) if (!now.get(p.first)) {
            auto at = path + '/' + pointer(p.first); paths.push_back(at);
            operations.push_back("{\"op\":\"remove\",\"path\":" + quote(at) + "}");
        }
        for (const auto& p : now.object) {
            auto at = path + '/' + pointer(p.first); auto before = old.get(p.first);
            if (before) diff(*before, p.second, at, operations, paths, delta);
            else {
                paths.push_back(at); operations.push_back("{\"op\":\"add\",\"path\":" + quote(at) + ",\"value\":" + p.second.encode() + "}");
            }
        }
    } else if (!equal(old, now)) {
        paths.push_back(path);
        if(delta && old.type=='[' && now.type=='[' && path.rfind("/collections/",0)==0 && std::count(path.begin(),path.end(),'/')==3) collection_ops(old,now,path,operations);
        else operations.push_back("{\"op\":\"replace\",\"path\":" + quote(path) + ",\"value\":" + now.encode() + "}");
    }
}
inline std::string joined(const std::vector<std::string>& values) {
    std::string out = "[";
    for (const auto& value : values) { if (out.size() > 1) out += ','; out += value; }
    return out + ']';
}
}
