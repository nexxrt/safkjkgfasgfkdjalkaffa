use crate::url_policy::{normalize_server_url, DEFAULT_SERVER_URL};
use serde::{Deserialize, Serialize};
use std::fs;
use std::path::PathBuf;

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq, Eq)]
pub struct DesktopConfig {
    pub server_url: String,
    pub window_width: u32,
    pub window_height: u32,
    pub window_maximized: bool,
    pub mute_shortcut: String,
    pub ptt_shortcut: String,
}

impl Default for DesktopConfig {
    fn default() -> Self {
        Self {
            server_url: DEFAULT_SERVER_URL.to_string(),
            window_width: 1280,
            window_height: 820,
            window_maximized: false,
            mute_shortcut: "CmdOrCtrl+Shift+M".to_string(),
            ptt_shortcut: "CmdOrCtrl+Shift+V".to_string(),
        }
    }
}

impl DesktopConfig {
    pub fn config_path() -> PathBuf {
        if let Ok(xdg) = std::env::var("XDG_CONFIG_HOME") {
            if !xdg.trim().is_empty() {
                return PathBuf::from(xdg).join("hypercord").join("desktop-config.json");
            }
        }
        if let Ok(home) = std::env::var("HOME") {
            if !home.trim().is_empty() {
                return PathBuf::from(home)
                    .join(".config")
                    .join("hypercord")
                    .join("desktop-config.json");
            }
        }
        PathBuf::from("hypercord-desktop-config.json")
    }

    pub fn load_from(path: &PathBuf) -> Self {
        let Ok(raw) = fs::read_to_string(path) else {
            return Self::default();
        };
        let mut cfg = serde_json::from_str::<Self>(&raw).unwrap_or_default();
        cfg.sanitize();
        cfg
    }

    pub fn load() -> Self {
        Self::load_from(&Self::config_path())
    }

    pub fn save_to(&self, path: &PathBuf) -> std::io::Result<()> {
        if let Some(parent) = path.parent() {
            if !parent.as_os_str().is_empty() {
                fs::create_dir_all(parent)?;
            }
        }
        let mut copy = self.clone();
        copy.sanitize();
        let json = serde_json::to_string_pretty(&copy)
            .map_err(|e| std::io::Error::new(std::io::ErrorKind::InvalidData, e))?;
        fs::write(path, json)
    }

    pub fn save(&self) -> std::io::Result<()> {
        self.save_to(&Self::config_path())
    }

    pub fn set_server_url(&mut self, candidate: &str) -> bool {
        if let Some(norm) = normalize_server_url(candidate) {
            self.server_url = norm;
            true
        } else {
            false
        }
    }

    pub fn sanitize(&mut self) {
        self.server_url = normalize_server_url(&self.server_url)
            .unwrap_or_else(|| DEFAULT_SERVER_URL.to_string());
        if self.window_width < 420 {
            self.window_width = 1280;
        }
        if self.window_height < 600 {
            self.window_height = 820;
        }
        if self.mute_shortcut.trim().is_empty() {
            self.mute_shortcut = "CmdOrCtrl+Shift+M".to_string();
        }
        if self.ptt_shortcut.trim().is_empty() {
            self.ptt_shortcut = "CmdOrCtrl+Shift+V".to_string();
        }
    }
}

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum ShortcutAction {
    ToggleMic,
    PushToTalk,
}

fn normalize_shortcut_key(s: &str) -> String {
    let mut parts: Vec<String> = s
        .split('+')
        .map(|p| {
            let t = p.trim().to_ascii_lowercase();
            match t.as_str() {
                "cmdorctrl" | "commandorcontrol" | "ctrl" | "control" | "super" | "cmd" | "command" => {
                    "ctrl".to_string()
                }
                other => other.strip_prefix("key").unwrap_or(other).to_string(),
            }
        })
        .filter(|p| !p.is_empty())
        .collect();
    parts.sort();
    parts.join("+")
}

/// Classifies an incoming OS global shortcut event against the user's configured mute and PTT bindings.
pub fn classify_shortcut(shortcut: &str, mute_cfg: &str, ptt_cfg: &str) -> Option<ShortcutAction> {
    let norm = normalize_shortcut_key(shortcut);
    if norm.is_empty() {
        return None;
    }
    if norm == normalize_shortcut_key(mute_cfg) {
        return Some(ShortcutAction::ToggleMic);
    }
    if norm == normalize_shortcut_key(ptt_cfg) {
        return Some(ShortcutAction::PushToTalk);
    }
    None
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn persists_and_sanitizes_server_config() {
        let tmp = std::env::temp_dir().join("hypercord-linux-config-test.json");
        let _ = fs::remove_file(&tmp);

        let mut cfg = DesktopConfig::default();
        assert!(!cfg.set_server_url("http://insecure.example"));
        assert!(cfg.set_server_url("https://gazenwagen.nexxrt.com/"));
        assert_eq!(cfg.server_url, "https://gazenwagen.nexxrt.com");

        cfg.window_width = 1440;
        cfg.window_height = 900;
        cfg.save_to(&tmp).expect("save config");

        let loaded = DesktopConfig::load_from(&tmp);
        assert_eq!(loaded, cfg);

        // Corrupt JSON recovers safely to defaults.
        fs::write(&tmp, "{broken json").expect("write corrupt");
        assert_eq!(DesktopConfig::load_from(&tmp), DesktopConfig::default());

        // Insecure HTTP + undersized bounds are sanitized.
        fs::write(
            &tmp,
            r#"{"server_url":"http://evil.example","window_width":100,"window_height":100,"window_maximized":false,"mute_shortcut":"","ptt_shortcut":""}"#,
        )
        .expect("write unsafe");
        let sanitized = DesktopConfig::load_from(&tmp);
        assert_eq!(sanitized.server_url, DEFAULT_SERVER_URL);
        assert_eq!(sanitized.window_width, 1280);
        assert_eq!(sanitized.window_height, 820);
        assert_eq!(sanitized.mute_shortcut, "CmdOrCtrl+Shift+M");
        assert_eq!(sanitized.ptt_shortcut, "CmdOrCtrl+Shift+V");

        let _ = fs::remove_file(&tmp);
    }

    #[test]
    fn classifies_global_shortcuts_without_cmd_m_substring_collision() {
        let cfg = DesktopConfig::default();
        // Regression: "CmdOrCtrl+Shift+V" contains 'm' in "Cmd", MUST classify as PushToTalk, NEVER ToggleMic!
        assert_eq!(
            classify_shortcut("CmdOrCtrl+Shift+V", &cfg.mute_shortcut, &cfg.ptt_shortcut),
            Some(ShortcutAction::PushToTalk)
        );
        assert_eq!(
            classify_shortcut("control+shift+KeyV", &cfg.mute_shortcut, &cfg.ptt_shortcut),
            Some(ShortcutAction::PushToTalk)
        );
        assert_eq!(
            classify_shortcut("CmdOrCtrl+Shift+M", &cfg.mute_shortcut, &cfg.ptt_shortcut),
            Some(ShortcutAction::ToggleMic)
        );
        assert_eq!(
            classify_shortcut("control+shift+KeyM", &cfg.mute_shortcut, &cfg.ptt_shortcut),
            Some(ShortcutAction::ToggleMic)
        );
        assert_eq!(
            classify_shortcut("Alt+Shift+X", &cfg.mute_shortcut, &cfg.ptt_shortcut),
            None
        );
    }
}
