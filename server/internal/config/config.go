package config

import (
	"math"
	"os"
	"strconv"
	"strings"
	"unicode"
)

type Config struct {
	HTTPAddr             string
	DataDir              string
	WebDir               string
	AllowedOrigins       []string
	SetupToken           string
	MaxUsers             int
	MaxBots              int
	MCPEnabled           bool
	MCPBootstrapKey      string
	TurnSecret           string
	TurnRealm            string
	TurnHost             string
	SFUTurnHost          string
	SFUForceTurn         bool
	TurnPort             int
	TurnTLSPort          int
	TurnTTLHours         int
	TurnstileSiteKey     string
	TurnstileSecretKey   string
	TurnstileHostnames   []string
	StorageQuotaBytes    int64
	MaxFileBytes         int64
	FileTTLDays          int
	MessageRetentionDays int
	LogLevel             string
	AppVersion           string
	SSHAuthLogPath       string
}

func Load() Config {
	return Config{
		HTTPAddr:             envStr("HTTP_ADDR", ":8080"),
		DataDir:              envStr("DATA_DIR", "./data"),
		WebDir:               envStr("WEB_DIR", ""),
		AllowedOrigins:       envList("CORS_ALLOWED_ORIGINS"),
		SetupToken:           envStr("SETUP_TOKEN", ""),
		MaxUsers:             envInt("MAX_USERS", 10),
		MaxBots:              envInt("MAX_BOTS", 10),
		MCPEnabled:           envBool("MCP_ENABLED", true),
		MCPBootstrapKey:      strings.TrimSpace(os.Getenv("MCP_BOOTSTRAP_KEY")),
		TurnSecret:           envStr("TURN_SECRET", ""),
		TurnRealm:            envStr("TURN_REALM", "localhost"),
		TurnHost:             envStr("TURN_HOST", "localhost"),
		SFUTurnHost:          strings.TrimSpace(os.Getenv("SFU_TURN_HOST")),
		SFUForceTurn:         envBool("SFU_FORCE_TURN", false),
		TurnPort:             envInt("TURN_PORT", 3478),
		TurnTLSPort:          envInt("TURN_TLS_PORT", 5349),
		TurnTTLHours:         envInt("TURN_TTL_HOURS", 12),
		TurnstileSiteKey:     strings.TrimSpace(os.Getenv("TURNSTILE_SITE_KEY")),
		TurnstileSecretKey:   strings.TrimSpace(os.Getenv("TURNSTILE_SECRET_KEY")),
		TurnstileHostnames:   envList("TURNSTILE_HOSTNAMES"),
		StorageQuotaBytes:    int64(envInt("STORAGE_QUOTA_GB", 20)) * 1024 * 1024 * 1024,
		MaxFileBytes:         int64(envInt("MAX_FILE_GB", 4)) * 1024 * 1024 * 1024,
		FileTTLDays:          envInt("FILE_TTL_DAYS", 30),
		MessageRetentionDays: envInt("MESSAGE_RETENTION_DAYS", 0),
		LogLevel:             envStr("LOG_LEVEL", "info"),
		AppVersion:           envStr("HYPERCORD_VERSION", ""),
		SSHAuthLogPath:       strings.TrimSpace(os.Getenv("SSH_AUTH_LOG_PATH")),
	}
}

func envStr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func envInt(key string, def int) int {
	if v := os.Getenv(key); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return def
}

func envBool(key string, def bool) bool {
	v := strings.TrimSpace(strings.ToLower(os.Getenv(key)))
	switch v {
	case "1", "true", "yes", "on":
		return true
	case "0", "false", "no", "off":
		return false
	default:
		return def
	}
}

// MCPBootstrapKeyValid requires a high-entropy break-glass credential (>= 32 chars,
// no whitespace, at least 10 distinct characters, and Shannon entropy >= 3.2 bits/char)
// so trivial or repeated static values like "aaaa..." are rejected fail-closed.
func (c Config) MCPBootstrapKeyValid() bool {
	key := c.MCPBootstrapKey
	if len(key) < 32 {
		return false
	}
	counts := make(map[rune]int)
	total := 0
	for _, r := range key {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return false
		}
		counts[r]++
		total++
	}
	if len(counts) < 10 || total < 32 {
		return false
	}
	var entropy float64
	fTotal := float64(total)
	for _, cnt := range counts {
		p := float64(cnt) / fTotal
		entropy -= p * math.Log2(p)
	}
	return entropy >= 3.2
}

func envList(key string) []string {
	value := strings.TrimSpace(os.Getenv(key))
	if value == "" {
		return nil
	}
	var out []string
	for _, item := range strings.Split(value, ",") {
		item = strings.TrimRight(strings.TrimSpace(item), "/")
		if item != "" {
			out = append(out, item)
		}
	}
	return out
}

func (c Config) TurnstileConfigured() bool {
	return c.TurnstileSiteKey != "" && c.TurnstileSecretKey != "" && len(c.TurnstileHostnames) > 0
}

func (c Config) TurnstileMisconfigured() bool {
	anyConfigured := c.TurnstileSiteKey != "" || c.TurnstileSecretKey != "" || len(c.TurnstileHostnames) > 0
	return anyConfigured && !c.TurnstileConfigured()
}
