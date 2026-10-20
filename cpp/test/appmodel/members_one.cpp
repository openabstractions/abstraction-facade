// members = "one" (RULINGS-2026-11-24-generated-only.md, 2; FAC-M33): the
// generated decoder refuses an Envelope with no member or two with
// member_count at byte 0.
#include <abstraction/facade/appmodel/rec.h>
#include <cstring>
#include <iostream>
#include <string>

namespace am = abstraction::facade::appmodel;

int main() {
    const std::string job = R"("job": {"instance": "i1", "job": "j1"})";
    const std::string reveal = R"("reveal": {"context": {"instance": "i1", "context": "w1", "epoch": "e1"}, "entities": ["9"], "style": "frame"})";
    // decode, decode_envelope and from_json<Envelope> are the document decoders; decode_envelope_at
    // reads an envelope inside another record and leaves the count to its caller.
    for (const std::string& doc : {std::string("{}\n"), "{" + reveal + ", " + job + "}\n"}) {
        for (int which = 0; which < 3; ++which) {
            try {
                (void)(which == 0 ? am::decode(doc) : which == 1 ? am::decode_envelope(doc) : am::from_json<am::Envelope>(doc));
                std::cerr << "accepted " << doc;
                return 1;
            } catch (const am::Refusal& refused) {
                if (std::strcmp(refused.word, "member_count") != 0 || refused.offset != 0) {
                    std::cerr << refused.what() << "\n";
                    return 2;
                }
            }
        }
        std::size_t consumed = 0;
        (void)am::detail::decode_envelope_at(doc, 0, 1000, consumed);
    }
    if (!am::decode("{" + job + "}\n").job || am::decode("{" + job + "}\n").job->instance != "i1") return 3;
    if (!am::decode_envelope("{" + job + "}").job) return 4;
    if (!am::from_json<am::Envelope>("{" + job + "}").job) return 5;
    std::cout << "PASS members = one\n";
    return 0;
}
