// Adds the folder named by OA_APPMODEL_LIB_DIR, which holds the core's import
// library abstraction_facade_appmodel, to the linker's search path.
fn main() {
    println!("cargo:rerun-if-env-changed=OA_APPMODEL_LIB_DIR");
    if let Ok(dir) = std::env::var("OA_APPMODEL_LIB_DIR") {
        println!("cargo:rustc-link-search=native={dir}");
    }
}
