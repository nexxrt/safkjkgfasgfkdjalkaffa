use std::fs;
use std::process::Command;

#[test]
fn cli_print_set_server_and_verify_sha256_end_to_end() {
    let bin = env!("CARGO_BIN_EXE_hypercord-linux");
    let tmp_dir = std::env::temp_dir().join(format!("hc-linux-cli-test-{}", std::process::id()));
    let _ = fs::remove_dir_all(&tmp_dir);
    fs::create_dir_all(&tmp_dir).expect("mkdir");

    // 1. --print-config outputs default JSON cleanly.
    let out = Command::new(bin)
        .arg("--print-config")
        .env("XDG_CONFIG_HOME", &tmp_dir)
        .output()
        .expect("run --print-config");
    assert!(out.status.success());
    let stdout = String::from_utf8_lossy(&out.stdout);
    assert!(stdout.contains("https://hc.nexxrt.com"));

    // 2. --set-server with missing URL exits non-zero (code 2).
    let missing = Command::new(bin)
        .arg("--set-server")
        .env("XDG_CONFIG_HOME", &tmp_dir)
        .output()
        .expect("run --set-server missing");
    assert_eq!(missing.status.code(), Some(2));

    // 3. --set-server with insecure HTTP URL exits non-zero (code 2).
    let bad = Command::new(bin)
        .args(["--set-server", "http://evil.example"])
        .env("XDG_CONFIG_HOME", &tmp_dir)
        .output()
        .expect("run --set-server bad");
    assert_eq!(bad.status.code(), Some(2));

    // 4. --set-server with valid HTTPS URL persists and --print-config reflects it.
    let ok = Command::new(bin)
        .args(["--set-server", "https://custom.nexxrt.com:8443/"])
        .env("XDG_CONFIG_HOME", &tmp_dir)
        .output()
        .expect("run --set-server valid");
    assert!(ok.status.success());

    let out2 = Command::new(bin)
        .arg("--print-config")
        .env("XDG_CONFIG_HOME", &tmp_dir)
        .output()
        .expect("run --print-config after set");
    assert!(out2.status.success());
    assert!(String::from_utf8_lossy(&out2.stdout).contains("https://custom.nexxrt.com:8443"));

    // 5. --verify-sha256: missing args -> exit 2, valid -> exit 0, mismatch -> exit 1.
    let missing_sha = Command::new(bin)
        .args(["--verify-sha256", "only-one-arg"])
        .output()
        .expect("run --verify-sha256 missing");
    assert_eq!(missing_sha.status.code(), Some(2));

    let payload_path = tmp_dir.join("hypercord-test.AppImage");
    fs::write(&payload_path, b"verified-binary-bytes").expect("write payload");
    let expected = hypercord_linux::url_policy::sha256_file_hex(&payload_path).expect("hash");
    let sums_path = tmp_dir.join("SHA256SUMS");
    fs::write(&sums_path, format!("{expected}  hypercord-test.AppImage\n")).expect("write sums");

    let verify_ok = Command::new(bin)
        .args(["--verify-sha256", sums_path.to_str().unwrap(), payload_path.to_str().unwrap()])
        .output()
        .expect("run --verify-sha256 valid");
    assert!(verify_ok.status.success(), "stderr={}", String::from_utf8_lossy(&verify_ok.stderr));

    fs::write(&payload_path, b"tampered-binary-bytes").expect("tamper payload");
    let verify_fail = Command::new(bin)
        .args(["--verify-sha256", sums_path.to_str().unwrap(), payload_path.to_str().unwrap()])
        .output()
        .expect("run --verify-sha256 tampered");
    assert_eq!(verify_fail.status.code(), Some(1));

    let _ = fs::remove_dir_all(&tmp_dir);
}
