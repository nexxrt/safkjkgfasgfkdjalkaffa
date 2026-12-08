fn main() {
    println!("cargo:rerun-if-changed=../VERSION");
    let version = std::fs::read_to_string("../VERSION")
        .expect("Failed to read root ../VERSION")
        .trim()
        .to_string();
    assert!(!version.is_empty(), "../VERSION must not be empty");
    println!("cargo:rustc-env=HYPERCORD_VERSION={version}");

    #[cfg(feature = "tauri-gui")]
    tauri_build::build();
}
