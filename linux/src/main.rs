use hypercord_linux::config::DesktopConfig;
use hypercord_linux::url_policy;

#[cfg(feature = "tauri-gui")]
fn run_desktop_app() {
    use std::sync::{Arc, Mutex};
    use tauri::menu::{Menu, MenuItem, PredefinedMenuItem};
    use tauri::tray::TrayIconBuilder;
    use tauri::{Manager, Url, WebviewUrl, WebviewWindowBuilder};
    use tauri_plugin_global_shortcut::{GlobalShortcutExt, ShortcutState};
    use tauri_plugin_opener::OpenerExt;

    let mut cfg = DesktopConfig::load();
    let args: Vec<String> = std::env::args().collect();
    if let Some(pos) = args.iter().position(|a| a == "--server") {
        if let Some(url) = args.get(pos + 1) {
            if cfg.set_server_url(url) {
                let _ = cfg.save();
            }
        }
    }
    let active_server = Arc::new(Mutex::new(cfg.server_url.clone()));
    let ptt_pressed = Arc::new(Mutex::new(false));

    tauri::Builder::default()
        .plugin(tauri_plugin_notification::init())
        .plugin(tauri_plugin_opener::init())
        .plugin(
            tauri_plugin_global_shortcut::Builder::new()
                .with_handler({
                    let ptt_state = Arc::clone(&ptt_pressed);
                    let mute_sc = cfg.mute_shortcut.clone();
                    let ptt_sc = cfg.ptt_shortcut.clone();
                    move |app, shortcut, event| {
                        let shortcut_str = shortcut.to_string();
                        if let Some(win) = app.get_webview_window("main") {
                            match hypercord_linux::config::classify_shortcut(&shortcut_str, &mute_sc, &ptt_sc) {
                                Some(hypercord_linux::config::ShortcutAction::ToggleMic)
                                    if event.state() == ShortcutState::Pressed =>
                                {
                                    let _ = win.eval("window.__hcNativeToggleMic && window.__hcNativeToggleMic();");
                                }
                                Some(hypercord_linux::config::ShortcutAction::PushToTalk) => {
                                    let pressed = event.state() == ShortcutState::Pressed;
                                    if let Ok(mut guard) = ptt_state.lock() {
                                        *guard = pressed;
                                    }
                                    let js = format!(
                                        "window.__hcNativePttState && window.__hcNativePttState({});",
                                        if pressed { "true" } else { "false" }
                                    );
                                    let _ = win.eval(&js);
                                }
                                _ => {}
                            }
                        }
                    }
                })
                .build(),
        )
        .setup({
            let active_server = Arc::clone(&active_server);
            move |app| {
                let initial_url = active_server
                    .lock()
                    .map(|g| g.clone())
                    .unwrap_or_else(|_| url_policy::DEFAULT_SERVER_URL.to_string());
                let parsed = Url::parse(&initial_url)
                    .unwrap_or_else(|_| Url::parse(url_policy::DEFAULT_SERVER_URL).expect("valid default url"));

                let nav_server = Arc::clone(&active_server);
                let app_handle_nav = app.handle().clone();
                let main_win = WebviewWindowBuilder::new(app, "main", WebviewUrl::External(parsed))
                    .title("HyperCord")
                    .inner_size(cfg.window_width as f64, cfg.window_height as f64)
                    .min_inner_size(420.0, 600.0)
                    .user_agent("Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/605.1.15 (KHTML, like Gecko) HyperCordLinux/2.0")
                    .on_navigation(move |target| {
                        let target_str = target.as_str();
                        let current_origin = nav_server.lock().ok().map(|g| g.clone());
                        if url_policy::is_allowed_navigation(target_str, current_origin.as_deref()) {
                            true
                        } else {
                            if url_policy::is_safe_external_url(target_str) {
                                let _ = app_handle_nav.opener().open_url(target_str, None::<&str>);
                            }
                            false
                        }
                    })
                    .build()?;

                // Register global voice shortcuts (best effort on X11/Wayland)
                let _ = app.global_shortcut().register(cfg.mute_shortcut.as_str());
                let _ = app.global_shortcut().register(cfg.ptt_shortcut.as_str());

                // Build native system tray menu
                let open_item = MenuItem::with_id(app, "open", "Открыть HyperCord", true, None::<&str>)?;
                let prod_item = MenuItem::with_id(app, "server_prod", "Сервер: Production", true, None::<&str>)?;
                let staging_item = MenuItem::with_id(app, "server_staging", "Сервер: Staging", true, None::<&str>)?;
                let reload_item = MenuItem::with_id(app, "reload", "Перезагрузить", true, None::<&str>)?;
                let sep = PredefinedMenuItem::separator(app)?;
                let quit_item = MenuItem::with_id(app, "quit", "Выход", true, None::<&str>)?;
                let tray_menu = Menu::with_items(
                    app,
                    &[&open_item, &prod_item, &staging_item, &reload_item, &sep, &quit_item],
                )?;

                let tray_server = Arc::clone(&active_server);
                let mut tray_builder = TrayIconBuilder::new()
                    .menu(&tray_menu)
                    .tooltip("HyperCord")
                    .on_menu_event(move |app, event| match event.id.as_ref() {
                        "open" => {
                            if let Some(w) = app.get_webview_window("main") {
                                let _ = w.show();
                                let _ = w.set_focus();
                            }
                        }
                        "server_prod" => switch_server(app, &tray_server, url_policy::DEFAULT_SERVER_URL),
                        "server_staging" => switch_server(app, &tray_server, url_policy::STAGING_SERVER_URL),
                        "reload" => {
                            if let Some(w) = app.get_webview_window("main") {
                                let _ = w.eval("window.location.reload();");
                            }
                        }
                        "quit" => app.exit(0),
                        _ => {}
                    });
                if let Some(icon) = app.default_window_icon().cloned() {
                    tray_builder = tray_builder.icon(icon);
                }
                tray_builder.build(app)?;

                let _ = main_win.show();
                Ok(())
            }
        })
        .on_window_event(|window, event| match event {
            tauri::WindowEvent::CloseRequested { api, .. } => {
                let _ = window.hide();
                api.prevent_close();
            }
            tauri::WindowEvent::Resized(size) => {
                if size.width >= 420 && size.height >= 600 {
                    let mut c = DesktopConfig::load();
                    c.window_width = size.width;
                    c.window_height = size.height;
                    let _ = c.save();
                }
            }
            _ => {}
        })
        .run(tauri::generate_context!())
        .expect("error while running HyperCord Linux desktop application");
}

#[cfg(feature = "tauri-gui")]
fn switch_server(app: &tauri::AppHandle, active_server: &std::sync::Arc<std::sync::Mutex<String>>, url: &str) {
    use tauri::{Manager, Url};
    let mut cfg = DesktopConfig::load();
    if !cfg.set_server_url(url) {
        return;
    }
    let _ = cfg.save();
    if let Ok(mut guard) = active_server.lock() {
        *guard = cfg.server_url.clone();
    }
    if let (Some(w), Ok(parsed)) = (app.get_webview_window("main"), Url::parse(&cfg.server_url)) {
        let _ = w.navigate(parsed);
        let _ = w.show();
        let _ = w.set_focus();
    }
}

#[cfg(not(feature = "tauri-gui"))]
fn run_cli_helper() {
    let args: Vec<String> = std::env::args().collect();
    let mut cfg = DesktopConfig::load();
    if args.iter().any(|a| a == "--print-config") {
        println!("{}", serde_json::to_string_pretty(&cfg).unwrap_or_default());
        return;
    }
    if let Some(pos) = args.iter().position(|a| a == "--set-server") {
        let Some(url) = args.get(pos + 1) else {
            eprintln!("Usage: hypercord-linux --set-server <https://host>");
            std::process::exit(2);
        };
        if cfg.set_server_url(url) {
            let _ = cfg.save();
            println!("Updated HyperCord Linux server URL to {}", cfg.server_url);
            return;
        }
        eprintln!("Invalid HTTPS server URL: {url}");
        std::process::exit(2);
    }
    if let Some(pos) = args.iter().position(|a| a == "--verify-sha256") {
        let (Some(sums_path), Some(bin_path)) = (args.get(pos + 1), args.get(pos + 2)) else {
            eprintln!("Usage: hypercord-linux --verify-sha256 <SHA256SUMS> <file>");
            std::process::exit(2);
        };
        let sums = std::fs::read_to_string(sums_path).unwrap_or_default();
        let path = std::path::Path::new(bin_path);
        let file_name = path.file_name().and_then(|s| s.to_str()).unwrap_or_default();
        match url_policy::sha256_file_hex(path) {
            Ok(actual) if url_policy::verify_sha256_sums(&sums, file_name, &actual) => {
                println!("OK: {file_name} matches SHA-256 {actual}");
                return;
            }
            Ok(actual) => {
                eprintln!("SHA-256 mismatch for {file_name}: got {actual}");
                std::process::exit(1);
            }
            Err(err) => {
                eprintln!("Failed to hash {bin_path}: {err}");
                std::process::exit(1);
            }
        }
    }
    println!(
        "HyperCord Linux v{} (server: {}). Build with `--features tauri-gui` on Linux for the WebKitGTK desktop UI.",
        env!("HYPERCORD_VERSION"),
        cfg.server_url
    );
}

fn main() {
    #[cfg(feature = "tauri-gui")]
    run_desktop_app();
    #[cfg(not(feature = "tauri-gui"))]
    run_cli_helper();
}
