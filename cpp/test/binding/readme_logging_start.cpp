// The "Adopt in one line" C++ block of abstraction-logging/README.md
// (<!-- adoption: cpp -->) is readme_logging_start_block.cpp byte for byte.
// The build compiles and links that file as its own program, never run: it
// needs a runtime. Given the README and the block file, this check fails when
// the README's block differs.
#include <fstream>
#include <iostream>
#include <iterator>
#include <string>

static bool read(const char* path, std::string& text) {
    std::ifstream in(path, std::ios::binary);
    if (!in) return false;
    text.assign(std::istreambuf_iterator<char>(in), std::istreambuf_iterator<char>());
    return true;
}

int main(int argc, char** argv) {
    if (argc < 3) return 0;
    std::string readme, block;
    if (!read(argv[1], readme) || !read(argv[2], block)) {
        std::cerr << "cannot read " << argv[1] << " or " << argv[2] << '\n';
        return 1;
    }
    if (readme.find("<!-- adoption: cpp -->\n```cpp\n" + block + "```\n") == std::string::npos) {
        std::cerr << "the README's adoption: cpp block differs from readme_logging_start_block.cpp\n";
        return 1;
    }
    std::cout << "PASS the README's adoption: cpp block is the compiled readme_logging_start_block.cpp\n";
    return 0;
}
