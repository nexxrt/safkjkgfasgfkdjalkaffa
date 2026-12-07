package config

import (
	"reflect"
	"strings"
	"testing"
)

func TestLoadParsesExplicitCORSOrigins(t *testing.T) {
	t.Setenv("CORS_ALLOWED_ORIGINS", "https://client.example/, http://localhost:3000, ,")
	cfg := Load()
	want := []string{"https://client.example", "http://localhost:3000"}
	if !reflect.DeepEqual(cfg.AllowedOrigins, want) {
		t.Fatalf("AllowedOrigins = %#v, want %#v", cfg.AllowedOrigins, want)
	}
}

func TestLoadParsesTurnstileSettings(t *testing.T) {
	t.Setenv("TURNSTILE_SITE_KEY", "  site-key  ")
	t.Setenv("TURNSTILE_SECRET_KEY", " secret-key ")
	t.Setenv("TURNSTILE_HOSTNAMES", "chat.example.com, localhost ,")
	cfg := Load()
	if !cfg.TurnstileConfigured() || cfg.TurnstileMisconfigured() {
		t.Fatalf("Turnstile configuration state is wrong: %#v", cfg)
	}
	if cfg.TurnstileSiteKey != "site-key" || cfg.TurnstileSecretKey != "secret-key" {
		t.Fatalf("Turnstile credentials were not trimmed: %#v", cfg)
	}
	want := []string{"chat.example.com", "localhost"}
	if !reflect.DeepEqual(cfg.TurnstileHostnames, want) {
		t.Fatalf("TurnstileHostnames = %#v, want %#v", cfg.TurnstileHostnames, want)
	}
}

func TestTurnstileRejectsPartialConfiguration(t *testing.T) {
	t.Setenv("TURNSTILE_SITE_KEY", "site-key")
	t.Setenv("TURNSTILE_SECRET_KEY", "")
	cfg := Load()
	if cfg.TurnstileConfigured() || !cfg.TurnstileMisconfigured() {
		t.Fatalf("partial Turnstile config should be marked misconfigured: %#v", cfg)
	}
}

func TestTurnstileRequiresExplicitHostnameAllowlist(t *testing.T) {
	t.Setenv("TURNSTILE_SITE_KEY", "site-key")
	t.Setenv("TURNSTILE_SECRET_KEY", "secret-key")
	t.Setenv("TURNSTILE_HOSTNAMES", "")
	cfg := Load()
	if cfg.TurnstileConfigured() || !cfg.TurnstileMisconfigured() {
		t.Fatalf("Turnstile must require an explicit hostname allowlist: %#v", cfg)
	}
}

func TestLoadParsesMCPAndBotSettings(t *testing.T) {
	t.Setenv("MCP_ENABLED", "false")
	t.Setenv("MAX_BOTS", "25")
	t.Setenv("MCP_BOOTSTRAP_KEY", "  short-key  ")
	cfg := Load()
	if cfg.MCPEnabled {
		t.Fatal("expected MCP_ENABLED=false to disable MCP")
	}
	if cfg.MaxBots != 25 {
		t.Fatalf("MaxBots = %d, want 25", cfg.MaxBots)
	}
	if cfg.MCPBootstrapKeyValid() {
		t.Fatal("bootstrap key shorter than 32 chars must be rejected")
	}

	t.Setenv("MCP_ENABLED", "true")
	t.Setenv("MCP_BOOTSTRAP_KEY", strings.Repeat("a", 32))
	cfg = Load()
	if cfg.MCPBootstrapKeyValid() {
		t.Fatal("low-entropy repeated bootstrap key must be rejected")
	}

	t.Setenv("MCP_BOOTSTRAP_KEY", "hc_boot_9f8e7d6c5b4a3210_ZyXwVuTsRqPo")
	cfg = Load()
	if !cfg.MCPEnabled || !cfg.MCPBootstrapKeyValid() {
		t.Fatalf("expected valid high-entropy MCP config, got %#v", cfg)
	}
}
