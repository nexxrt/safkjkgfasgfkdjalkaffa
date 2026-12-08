package store

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

var (
	ErrNotFound                 = errors.New("not found")
	ErrConflict                 = errors.New("resource conflict")
	ErrInvalidChannelAccessList = errors.New("invalid channel access list")
	ErrChannelAccessDenied      = errors.New("channel access denied")
	ErrSessionAuthorityDenied   = errors.New("session authority denied")
	ErrMCPAuthorityDenied       = errors.New("mcp credential authority denied")
	ErrReadCursorOutOfRange     = errors.New("read cursor exceeds channel history")
	ErrQuotaExceeded            = errors.New("storage quota exceeded")
	ErrUploadLimitReached       = errors.New("upload count or concurrency limit reached")
	ErrAlreadyInitialized       = errors.New("server already initialized")
	ErrUserLimitReached         = errors.New("user limit reached")
	ErrBotLimitReached          = errors.New("bot limit reached")
	ErrLastAdmin                = errors.New("cannot disable or demote the last active admin")
	ErrInvalidAssignee          = errors.New("invalid or disabled assignee")
)

type Store struct {
	DB      *sql.DB
	DataDir string
}

type User struct {
	UserID          string          `json:"user_id"`
	Username        string          `json:"username"`
	DisplayName     string          `json:"display_name"`
	Bio             string          `json:"bio"`
	AvatarColor     string          `json:"avatar_color"`
	AvatarURL       string          `json:"avatar_url"`
	Role            string          `json:"role"`
	KdfSalt         string          `json:"kdf_salt"`
	AuthPubkey      []byte          `json:"auth_pubkey"`
	IdentityPubkey  []byte          `json:"identity_pubkey"`
	EncKeyBundle    string          `json:"enc_key_bundle"`
	BundleVersion   int             `json:"bundle_version"`
	SyncKey         string          `json:"-"`
	TotpSecret      string          `json:"-"`
	TotpVerified    bool            `json:"totp_verified"`
	StatusText      string          `json:"status_text"`
	StatusColor     string          `json:"status_color"`
	CreatedAt       int64           `json:"created_at"`
	Disabled        bool            `json:"disabled"`
	IsBot           bool            `json:"is_bot"`
	PermissionsJSON string          `json:"-"`
	Permissions     UserPermissions `json:"permissions"`
}

type Device struct {
	DeviceID       string `json:"device_id"`
	UserID         string `json:"user_id"`
	DeviceName     string `json:"device_name"`
	PushPlatform   string `json:"push_platform"`
	PushToken      string `json:"-"` // FCM credentials are server-side secrets; never serialize them.
	CreatedAt      int64  `json:"created_at"`
	LastSeenAt     int64  `json:"last_seen_at"`
	Revoked        bool   `json:"revoked"`
	ActiveSessions int    `json:"active_sessions"`
	IsCurrent      bool   `json:"is_current"`
}

type RoomKey struct {
	Epoch            int    `json:"epoch"`
	UserID           string `json:"user_id"`
	EncryptedRoomKey string `json:"encrypted_room_key"`
	GrantedBy        string `json:"granted_by"`
	CreatedAt        int64  `json:"created_at"`
}

type Channel struct {
	ChannelID       string   `json:"channel_id"`
	Name            string   `json:"name"`
	Kind            string   `json:"kind"`
	MaxParticipants int      `json:"max_participants,omitempty"`
	DMPeerKey       string   `json:"-"`
	CreatedBy       string   `json:"created_by"`
	CreatedAt       int64    `json:"created_at"`
	AllowedUsers    []string `json:"allowed_users"`
}

type Reaction struct {
	UserID string `json:"user_id"`
	Emoji  string `json:"emoji"`
}

type TodoCheck struct {
	ItemIdx int  `json:"item_idx"`
	Done    bool `json:"done"`
}

type Message struct {
	Seq            int64       `json:"seq"`
	MessageID      string      `json:"message_id"`
	ChannelID      string      `json:"channel_id"`
	SenderUserID   string      `json:"sender_user_id"`
	SenderDeviceID string      `json:"sender_device_id"`
	KeyEpoch       int         `json:"key_epoch"`
	Ciphertext     string      `json:"ciphertext"`
	Nonce          string      `json:"nonce"`
	CreatedAt      int64       `json:"created_at"`
	EditedAt       *int64      `json:"edited_at,omitempty"`
	Deleted        bool        `json:"deleted"`
	Pinned         bool        `json:"pinned"`
	HasFile        bool        `json:"has_file,omitempty"`
	Silent         bool        `json:"-"` // Original send hint, bound to retry identity only.
	IsSystem       bool        `json:"is_system,omitempty"`
	SystemType     string      `json:"system_type,omitempty"`
	ExpiresAt      *int64      `json:"expires_at,omitempty"`
	Reactions      []Reaction  `json:"reactions,omitempty"`
	TodoChecks     []TodoCheck `json:"todo_checks,omitempty"`
}

type Blob struct {
	BlobID         string `json:"blob_id"`
	UploaderUserID string `json:"uploader_user_id"`
	Size           int64  `json:"size"`
	Status         string `json:"status"`
	ChunkCount     int    `json:"chunk_count"`
	CreatedAt      int64  `json:"created_at"`
	ExpiresAt      *int64 `json:"expires_at,omitempty"`
}

type SharedMedia struct {
	MediaID        string
	ChannelID      string
	UploaderUserID string
	Size           int64
	CreatedAt      int64
	ExpiresAt      int64
}

func Open(dataDir string) (*Store, error) {
	if err := os.MkdirAll(filepath.Join(dataDir, "blobs"), 0o750); err != nil {
		return nil, fmt.Errorf("create data dir: %w", err)
	}
	if err := os.MkdirAll(filepath.Join(dataDir, "uploads"), 0o750); err != nil {
		return nil, fmt.Errorf("create uploads dir: %w", err)
	}
	if err := os.MkdirAll(filepath.Join(dataDir, "shared_media"), 0o700); err != nil {
		return nil, fmt.Errorf("create shared media dir: %w", err)
	}
	dbPath := filepath.Join(dataDir, "hypercord.db")
	db, err := sql.Open("sqlite", dbPath+"?_pragma=journal_mode(WAL)&_pragma=foreign_keys(ON)&_pragma=busy_timeout(5000)")
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	db.SetMaxOpenConns(1)

	s := &Store{DB: db, DataDir: dataDir}
	if err := s.migrate(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) Close() error {
	return s.DB.Close()
}

func (s *Store) migrate() error {
	schema := `
CREATE TABLE IF NOT EXISTS users (
  user_id          TEXT PRIMARY KEY,
  username         TEXT UNIQUE NOT NULL,
  role             TEXT NOT NULL,
  kdf_salt         TEXT NOT NULL,
  auth_pubkey      BLOB NOT NULL,
  identity_pubkey  BLOB NOT NULL,
  enc_key_bundle   TEXT NOT NULL,
  bundle_version  INTEGER NOT NULL DEFAULT 1,
  sync_key         TEXT NOT NULL DEFAULT '',
  totp_secret      TEXT NOT NULL DEFAULT '',
  totp_verified    INTEGER NOT NULL DEFAULT 0,
  totp_last_step   INTEGER NOT NULL DEFAULT 0,
  status_text      TEXT NOT NULL DEFAULT '',
  status_color     TEXT NOT NULL DEFAULT '#5865F2',
  created_at       INTEGER NOT NULL,
  disabled         INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS devices (
  device_id     TEXT PRIMARY KEY,
  user_id       TEXT NOT NULL REFERENCES users(user_id),
  device_name   TEXT NOT NULL,
  push_platform TEXT NOT NULL DEFAULT 'none',
  push_token    TEXT NOT NULL DEFAULT '',
  created_at    INTEGER NOT NULL,
  last_seen_at  INTEGER NOT NULL,
  revoked       INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS invites (
  code_hash   TEXT PRIMARY KEY,
  created_by  TEXT NOT NULL REFERENCES users(user_id),
  role        TEXT NOT NULL DEFAULT 'member',
  expires_at  INTEGER NOT NULL,
  used_by     TEXT,
  used_at     INTEGER
);

CREATE TABLE IF NOT EXISTS room_keys (
  epoch              INTEGER NOT NULL,
  user_id            TEXT NOT NULL REFERENCES users(user_id),
  encrypted_room_key TEXT NOT NULL,
  granted_by         TEXT NOT NULL,
  created_at         INTEGER NOT NULL,
  PRIMARY KEY (epoch, user_id)
);

CREATE TABLE IF NOT EXISTS channels (
  channel_id TEXT PRIMARY KEY,
  name       TEXT NOT NULL,
  created_by TEXT NOT NULL,
  created_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS messages (
  seq              INTEGER PRIMARY KEY AUTOINCREMENT,
  message_id       TEXT UNIQUE NOT NULL,
  channel_id       TEXT NOT NULL DEFAULT 'general',
  sender_user_id   TEXT NOT NULL,
  sender_device_id TEXT NOT NULL,
  key_epoch        INTEGER NOT NULL,
  ciphertext       TEXT NOT NULL,
  nonce            TEXT NOT NULL,
  created_at       INTEGER NOT NULL,
  edited_at        INTEGER,
  deleted          INTEGER NOT NULL DEFAULT 0,
  pinned           INTEGER NOT NULL DEFAULT 0,
  expires_at       INTEGER
);

CREATE INDEX IF NOT EXISTS idx_messages_channel_seq ON messages(channel_id, seq);
DROP INDEX IF EXISTS idx_messages_seq;

CREATE TABLE IF NOT EXISTS receipts (
  message_id   TEXT NOT NULL,
  user_id      TEXT NOT NULL,
  delivered_at INTEGER,
  read_at      INTEGER,
  PRIMARY KEY (message_id, user_id)
);

CREATE TABLE IF NOT EXISTS blobs (
  blob_id          TEXT PRIMARY KEY,
  uploader_user_id TEXT NOT NULL,
  size             INTEGER NOT NULL,
  status           TEXT NOT NULL,
  chunk_count      INTEGER NOT NULL,
  created_at       INTEGER NOT NULL,
  expires_at       INTEGER
);

CREATE TABLE IF NOT EXISTS shared_media (
  media_id         TEXT PRIMARY KEY,
  channel_id       TEXT NOT NULL,
  uploader_user_id TEXT NOT NULL,
  size_bytes       INTEGER NOT NULL CHECK (size_bytes > 0),
  created_at       INTEGER NOT NULL,
  expires_at       INTEGER NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_shared_media_channel ON shared_media(channel_id, created_at);
CREATE INDEX IF NOT EXISTS idx_shared_media_uploader ON shared_media(uploader_user_id, expires_at);
CREATE INDEX IF NOT EXISTS idx_shared_media_expiry ON shared_media(expires_at);

CREATE TABLE IF NOT EXISTS sessions (
  token_hash TEXT PRIMARY KEY,
  user_id    TEXT NOT NULL REFERENCES users(user_id),
  device_id  TEXT NOT NULL REFERENCES devices(device_id),
  expires_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS reactions (
  message_id TEXT NOT NULL,
  user_id    TEXT NOT NULL,
  emoji      TEXT NOT NULL,
  PRIMARY KEY (message_id, user_id, emoji)
);

CREATE TABLE IF NOT EXISTS todo_checks (
  message_id TEXT NOT NULL,
  item_idx   INTEGER NOT NULL,
  done       INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (message_id, item_idx)
);

CREATE TABLE IF NOT EXISTS soundpad (
  sound_id   TEXT PRIMARY KEY,
  name       TEXT NOT NULL,
  mime       TEXT NOT NULL,
  size       INTEGER NOT NULL,
  created_by TEXT NOT NULL,
  created_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS push_tokens (
  device_id  TEXT PRIMARY KEY,
  user_id    TEXT NOT NULL,
  fcm_token  TEXT NOT NULL,
  platform   TEXT NOT NULL DEFAULT 'android',
  updated_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS channel_reads (
  channel_id TEXT NOT NULL,
  user_id    TEXT NOT NULL,
  up_to_seq  INTEGER NOT NULL DEFAULT 0,
  updated_at INTEGER NOT NULL,
  PRIMARY KEY (channel_id, user_id)
);

CREATE TABLE IF NOT EXISTS whiteboard_elements (
  id         TEXT PRIMARY KEY,
  kind       TEXT NOT NULL,
  data_json  TEXT NOT NULL,
  updated_by TEXT NOT NULL,
  updated_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS kanban_tasks (
  task_id     TEXT PRIMARY KEY,
  title       TEXT NOT NULL,
  description TEXT NOT NULL DEFAULT '',
  column_id   TEXT NOT NULL DEFAULT 'todo',
  priority    TEXT NOT NULL DEFAULT 'medium',
  assignee_id TEXT NOT NULL DEFAULT '',
  position    INTEGER NOT NULL DEFAULT 0,
  created_by  TEXT NOT NULL,
  updated_by  TEXT NOT NULL DEFAULT '',
  created_at  INTEGER NOT NULL,
  updated_at  INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS kanban_events (
  event_id      INTEGER PRIMARY KEY AUTOINCREMENT,
  task_id       TEXT NOT NULL,
  action        TEXT NOT NULL,
  actor_user_id TEXT NOT NULL,
  before_json   TEXT NOT NULL DEFAULT '',
  after_json    TEXT NOT NULL DEFAULT '',
  created_at    INTEGER NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_kanban_events_task ON kanban_events(task_id, event_id);

CREATE TABLE IF NOT EXISTS bots (
  bot_id                TEXT PRIMARY KEY,
  user_id               TEXT UNIQUE NOT NULL REFERENCES users(user_id),
  owner_user_id         TEXT NOT NULL REFERENCES users(user_id),
  description           TEXT NOT NULL DEFAULT '',
  enabled               INTEGER NOT NULL DEFAULT 1,
  allowed_channels_json TEXT NOT NULL DEFAULT '[]',
  scopes_json           TEXT NOT NULL DEFAULT '[]',
  created_at            INTEGER NOT NULL,
  updated_at            INTEGER NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_bots_owner ON bots(owner_user_id);

CREATE TABLE IF NOT EXISTS mcp_api_keys (
  key_id                TEXT PRIMARY KEY,
  name                  TEXT NOT NULL,
  key_prefix            TEXT NOT NULL,
  key_hash              TEXT UNIQUE NOT NULL,
  owner_user_id         TEXT NOT NULL REFERENCES users(user_id),
  bot_id                TEXT NOT NULL DEFAULT '',
  scopes_json           TEXT NOT NULL DEFAULT '[]',
  allowed_channels_json TEXT NOT NULL DEFAULT '[]',
  created_by            TEXT NOT NULL,
  created_at            INTEGER NOT NULL,
  expires_at            INTEGER,
  last_used_at          INTEGER,
  revoked_at            INTEGER
);

CREATE INDEX IF NOT EXISTS idx_mcp_keys_owner ON mcp_api_keys(owner_user_id);
CREATE INDEX IF NOT EXISTS idx_mcp_keys_bot ON mcp_api_keys(bot_id);

CREATE TABLE IF NOT EXISTS mcp_key_room_keys (
  key_id             TEXT NOT NULL REFERENCES mcp_api_keys(key_id) ON DELETE CASCADE,
  epoch              INTEGER NOT NULL,
  encrypted_room_key TEXT NOT NULL,
  granted_by         TEXT NOT NULL,
  created_at         INTEGER NOT NULL,
  PRIMARY KEY (key_id, epoch)
);

CREATE TABLE IF NOT EXISTS audit_logs (
  audit_id      INTEGER PRIMARY KEY AUTOINCREMENT,
  created_at    INTEGER NOT NULL,
  actor_user_id TEXT NOT NULL DEFAULT '',
  actor_role    TEXT NOT NULL DEFAULT '',
  ip            TEXT NOT NULL DEFAULT '',
  action        TEXT NOT NULL,
  target        TEXT NOT NULL DEFAULT '',
  outcome       TEXT NOT NULL DEFAULT 'ok',
  detail        TEXT NOT NULL DEFAULT ''
);

CREATE INDEX IF NOT EXISTS idx_audit_logs_created ON audit_logs(created_at DESC);

CREATE TABLE IF NOT EXISTS totp_recovery_codes (
  code_id    TEXT PRIMARY KEY,
  user_id    TEXT NOT NULL REFERENCES users(user_id) ON DELETE CASCADE,
  code_hash  TEXT NOT NULL,
  created_at INTEGER NOT NULL,
  used_at    INTEGER
);

CREATE INDEX IF NOT EXISTS idx_recovery_codes_user ON totp_recovery_codes(user_id);

CREATE TABLE IF NOT EXISTS webauthn_credentials (
  cred_id     TEXT PRIMARY KEY,
  user_id     TEXT NOT NULL REFERENCES users(user_id) ON DELETE CASCADE,
  name        TEXT NOT NULL DEFAULT 'Passkey',
  pubkey_spki BLOB NOT NULL,
  alg         INTEGER NOT NULL DEFAULT -7,
  sign_count  INTEGER NOT NULL DEFAULT 0,
  created_at  INTEGER NOT NULL,
  last_used   INTEGER
);

CREATE INDEX IF NOT EXISTS idx_webauthn_user ON webauthn_credentials(user_id);

CREATE TABLE IF NOT EXISTS kanban_comments (
  comment_id     TEXT PRIMARY KEY,
  task_id        TEXT NOT NULL REFERENCES kanban_tasks(task_id) ON DELETE CASCADE,
  author_user_id TEXT NOT NULL,
  body           TEXT NOT NULL,
  created_at     INTEGER NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_kanban_comments_task ON kanban_comments(task_id, created_at);

CREATE TABLE IF NOT EXISTS poll_votes (
  message_id TEXT NOT NULL,
  option_idx INTEGER NOT NULL,
  user_id    TEXT NOT NULL,
  created_at INTEGER NOT NULL,
  PRIMARY KEY (message_id, option_idx, user_id)
);

CREATE TABLE IF NOT EXISTS server_counters (
  name       TEXT PRIMARY KEY,
  val        INTEGER NOT NULL DEFAULT 0,
  updated_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS modules (
  module_id     TEXT PRIMARY KEY,
  kind          TEXT NOT NULL,
  version       TEXT NOT NULL,
  builtin       INTEGER NOT NULL DEFAULT 0,
  enabled       INTEGER NOT NULL DEFAULT 1,
  manifest_json TEXT NOT NULL,
  settings_json TEXT NOT NULL DEFAULT '{}',
  installed_by  TEXT NOT NULL DEFAULT '',
  installed_at  INTEGER NOT NULL,
  updated_at    INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS module_kv (
  module_id  TEXT NOT NULL REFERENCES modules(module_id) ON DELETE CASCADE,
  scope      TEXT NOT NULL DEFAULT 'global',
  key        TEXT NOT NULL,
  value_json TEXT NOT NULL,
  updated_by TEXT NOT NULL DEFAULT '',
  updated_at INTEGER NOT NULL,
  PRIMARY KEY (module_id, scope, key)
);

CREATE TABLE IF NOT EXISTS module_secrets (
  module_id  TEXT NOT NULL REFERENCES modules(module_id) ON DELETE CASCADE,
  key        TEXT NOT NULL,
  value      TEXT NOT NULL,
  updated_by TEXT NOT NULL DEFAULT '',
  updated_at INTEGER NOT NULL,
  PRIMARY KEY (module_id, key)
);
`
	if _, err := s.DB.Exec(schema); err != nil {
		return err
	}
	// Idempotent migrations for existing databases. Every migration error is
	// fatal; silently ignoring a failed ALTER leaves runtime queries inconsistent.
	migrations := []struct {
		table, column, definition string
	}{
		{"messages", "channel_id", "TEXT NOT NULL DEFAULT 'general'"},
		{"messages", "pinned", "INTEGER NOT NULL DEFAULT 0"},
		{"messages", "has_file", "INTEGER NOT NULL DEFAULT 0"},
		{"messages", "is_system", "INTEGER NOT NULL DEFAULT 0"},
		{"messages", "system_type", "TEXT NOT NULL DEFAULT ''"},
		{"messages", "send_attempt_digest", "BLOB"},
		{"users", "permissions_json", "TEXT NOT NULL DEFAULT '{}'"},
		{"users", "totp_secret", "TEXT NOT NULL DEFAULT ''"},
		{"users", "totp_verified", "INTEGER NOT NULL DEFAULT 0"},
		{"users", "totp_last_step", "INTEGER NOT NULL DEFAULT 0"},
		{"users", "sync_key", "TEXT NOT NULL DEFAULT ''"},
		{"users", "status_text", "TEXT NOT NULL DEFAULT ''"},
		{"users", "status_color", "TEXT NOT NULL DEFAULT '#5865F2'"},
		{"users", "display_name", "TEXT NOT NULL DEFAULT ''"},
		{"users", "bio", "TEXT NOT NULL DEFAULT ''"},
		{"users", "avatar_color", "TEXT NOT NULL DEFAULT '#5865F2'"},
		{"users", "avatar_url", "TEXT NOT NULL DEFAULT ''"},
		{"users", "kdf_salt", "TEXT NOT NULL DEFAULT ''"},
		{"users", "bundle_version", "INTEGER NOT NULL DEFAULT 1"},
		{"users", "temp_totp_code", "TEXT NOT NULL DEFAULT ''"},
		{"users", "totp_reset_required", "INTEGER NOT NULL DEFAULT 0"},
		{"users", "presence_status", "TEXT NOT NULL DEFAULT 'online'"},
		{"users", "is_bot", "INTEGER NOT NULL DEFAULT 0"},
		{"users", "pqc_kem_pubkey", "BLOB"},
		{"channels", "allowed_users", "TEXT NOT NULL DEFAULT '[]'"},
		{"channels", "kind", "TEXT NOT NULL DEFAULT 'text'"},
		{"channels", "max_participants", "INTEGER NOT NULL DEFAULT 10"},
		{"channels", "dm_peer_key", "TEXT NOT NULL DEFAULT ''"},
		{"whiteboard_elements", "board_id", "TEXT NOT NULL DEFAULT 'default'"},
		{"kanban_tasks", "updated_by", "TEXT NOT NULL DEFAULT ''"},
		{"kanban_tasks", "due_at", "INTEGER"},
		{"kanban_tasks", "tags_json", "TEXT NOT NULL DEFAULT '[]'"},
		{"kanban_tasks", "checklist_json", "TEXT NOT NULL DEFAULT '[]'"},
		{"kanban_tasks", "attachments_json", "TEXT NOT NULL DEFAULT '[]'"},
		{"mcp_api_keys", "e2ee_pubkey", "BLOB"},
		{"bots", "has_client_e2ee_key", "INTEGER NOT NULL DEFAULT 0"},
		{"push_tokens", "installation_id", "TEXT NOT NULL DEFAULT ''"},
	}
	for _, migration := range migrations {
		if err := s.ensureColumn(migration.table, migration.column, migration.definition); err != nil {
			return fmt.Errorf("migrate %s.%s: %w", migration.table, migration.column, err)
		}
	}
	if _, err := s.DB.Exec(`CREATE INDEX IF NOT EXISTS idx_messages_has_file_seq ON messages(has_file, seq DESC)`); err != nil {
		return fmt.Errorf("create has_file index: %w", err)
	}
	now := time.Now().Unix()
	if _, err := s.DB.Exec(`INSERT OR IGNORE INTO channels (channel_id, name, kind, max_participants, created_by, created_at) VALUES ('general', 'общий', 'text', 10, 'system', ?)`, now); err != nil {
		return fmt.Errorf("ensure default channel: %w", err)
	}
	var voiceCount int
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM channels WHERE kind = 'voice'`).Scan(&voiceCount); err == nil && voiceCount == 0 {
		if _, err := s.DB.Exec(`INSERT OR IGNORE INTO channels (channel_id, name, kind, max_participants, created_by, created_at) VALUES ('voice-general', 'Гостиная', 'voice', 10, 'system', ?)`, now); err != nil {
			return fmt.Errorf("ensure default voice channel: %w", err)
		}
	}
	return nil
}

func (s *Store) ensureColumn(table, column, definition string) error {
	rows, err := s.DB.Query(`PRAGMA table_info(` + table + `)`)
	if err != nil {
		return err
	}
	found := false
	for rows.Next() {
		var cid, notNull, primaryKey int
		var name, columnType string
		var defaultValue sql.NullString
		if err := rows.Scan(&cid, &name, &columnType, &notNull, &defaultValue, &primaryKey); err != nil {
			_ = rows.Close()
			return err
		}
		if name == column {
			found = true
		}
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return err
	}
	if err := rows.Close(); err != nil {
		return err
	}
	if found {
		return nil
	}
	_, err = s.DB.Exec(`ALTER TABLE ` + table + ` ADD COLUMN ` + column + ` ` + definition)
	return err
}

func (s *Store) LegacyBundleCount() (int64, error) {
	var count int64
	err := s.DB.QueryRow(`SELECT COUNT(*) FROM users WHERE bundle_version < 2`).Scan(&count)
	return count, err
}

func (s *Store) UserCount() (int, error) {
	var n int
	err := s.DB.QueryRow(`SELECT COUNT(*) FROM users WHERE disabled = 0 AND is_bot = 0`).Scan(&n)
	return n, err
}

func (s *Store) TotalUserCount() (int, error) {
	var n int
	err := s.DB.QueryRow(`SELECT COUNT(*) FROM users WHERE is_bot = 0`).Scan(&n)
	return n, err
}

func insertUserAndDevice(tx *sql.Tx, u User, d Device, initialRoomKey *RoomKey) error {
	bundleVersion := u.BundleVersion
	if bundleVersion < 1 {
		bundleVersion = 1
	}
	_, err := tx.Exec(
		`INSERT INTO users (user_id, username, display_name, bio, avatar_color, avatar_url, role, kdf_salt, auth_pubkey, identity_pubkey, enc_key_bundle, bundle_version, sync_key, totp_secret, totp_verified, status_text, status_color, created_at, disabled, is_bot)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0, ?)`,
		u.UserID, u.Username, u.DisplayName, u.Bio, u.AvatarColor, u.AvatarURL, u.Role, u.KdfSalt, u.AuthPubkey, u.IdentityPubkey, u.EncKeyBundle, bundleVersion, u.SyncKey, u.TotpSecret, boolToInt(u.TotpVerified), u.StatusText, u.StatusColor, u.CreatedAt, boolToInt(u.IsBot),
	)
	if err != nil {
		return err
	}

	_, err = tx.Exec(
		`INSERT INTO devices (device_id, user_id, device_name, push_platform, push_token, created_at, last_seen_at, revoked)
		 VALUES (?, ?, ?, ?, ?, ?, ?, 0)`,
		d.DeviceID, d.UserID, d.DeviceName, d.PushPlatform, d.PushToken, d.CreatedAt, d.LastSeenAt,
	)
	if err != nil {
		return err
	}

	if initialRoomKey != nil {
		_, err = tx.Exec(
			`INSERT INTO room_keys (epoch, user_id, encrypted_room_key, granted_by, created_at)
			 VALUES (?, ?, ?, ?, ?)`,
			initialRoomKey.Epoch, initialRoomKey.UserID, initialRoomKey.EncryptedRoomKey, initialRoomKey.GrantedBy, initialRoomKey.CreatedAt,
		)
		if err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) CreateUserAndDevice(u User, d Device, initialRoomKey *RoomKey) error {
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := insertUserAndDevice(tx, u, d, initialRoomKey); err != nil {
		return err
	}
	return tx.Commit()
}

// CreateFirstAdminAndDevice makes first-run setup a single transaction. Two
// simultaneous setup requests cannot both create an administrator.
func (s *Store) CreateFirstAdminAndDevice(u User, d Device, initialRoomKey *RoomKey) error {
	if (u.BundleVersion == 2 && u.SyncKey != "") || (u.BundleVersion == 1 && u.SyncKey == "") || (u.BundleVersion != 1 && u.BundleVersion != 2) {
		return ErrConflict
	}
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var total int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM users`).Scan(&total); err != nil {
		return err
	}
	if total != 0 {
		return ErrAlreadyInitialized
	}
	if err := insertUserAndDevice(tx, u, d, initialRoomKey); err != nil {
		return err
	}
	return tx.Commit()
}

// RegisterUserWithInviteAndDevice consumes the invite, checks the user cap,
// and creates the account atomically. Any failure rolls the invite consumption
// back, so malformed registrations and DB errors do not burn valid invites.
func (s *Store) RegisterUserWithInviteAndDevice(codeHash, userID string, now int64, maxUsers int, u User, d Device, initialRoomKey *RoomKey) (string, error) {
	if (u.BundleVersion == 2 && u.SyncKey != "") || (u.BundleVersion == 1 && u.SyncKey == "") || (u.BundleVersion != 1 && u.BundleVersion != 2) {
		return "", ErrConflict
	}
	tx, err := s.DB.Begin()
	if err != nil {
		return "", err
	}
	defer func() { _ = tx.Rollback() }()

	var role string
	err = tx.QueryRow(
		`UPDATE invites SET used_by = ?, used_at = ?
		 WHERE code_hash = ? AND used_at IS NULL AND expires_at >= ?
		 RETURNING role`,
		userID, now, codeHash, now,
	).Scan(&role)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", err
	}

	var active int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM users WHERE disabled = 0 AND is_bot = 0`).Scan(&active); err != nil {
		return "", err
	}
	if maxUsers <= 0 || active >= maxUsers {
		return "", ErrUserLimitReached
	}

	u.Role = role
	if err := insertUserAndDevice(tx, u, d, initialRoomKey); err != nil {
		return "", err
	}
	if err := tx.Commit(); err != nil {
		return "", err
	}
	return role, nil
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func (s *Store) MarkTotpVerified(userID string) error {
	_, err := s.DB.Exec(`UPDATE users SET totp_verified = 1 WHERE user_id = ?`, userID)
	return err
}

func (s *Store) ConsumeTOTPStep(userID string, step int64) error {
	res, err := s.DB.Exec(
		`UPDATE users SET totp_last_step = ? WHERE user_id = ? AND totp_last_step < ?`,
		step, userID, step,
	)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrConflict
	}
	return nil
}

func (s *Store) UpdateUserStatus(userID, text, color string) error {
	_, err := s.DB.Exec(`UPDATE users SET status_text = ?, status_color = ? WHERE user_id = ?`, text, color, userID)
	return err
}

func (s *Store) UpdateUserProfile(userID, displayName, bio, avatarColor, avatarURL, statusText, statusColor string) error {
	_, err := s.DB.Exec(
		`UPDATE users SET display_name = ?, bio = ?, avatar_color = ?, avatar_url = ?, status_text = ?, status_color = ? WHERE user_id = ?`,
		displayName, bio, avatarColor, avatarURL, statusText, statusColor, userID,
	)
	return err
}

func (s *Store) GetUserByUsername(username string) (User, error) {
	var u User
	var disabled, verified, isBot int
	err := s.DB.QueryRow(
		`SELECT user_id, username, display_name, bio, avatar_color, avatar_url, role, kdf_salt, auth_pubkey, identity_pubkey, enc_key_bundle, bundle_version, sync_key, totp_secret, totp_verified, status_text, status_color, created_at, disabled, is_bot, permissions_json
		 FROM users WHERE username = ?`, username,
	).Scan(&u.UserID, &u.Username, &u.DisplayName, &u.Bio, &u.AvatarColor, &u.AvatarURL, &u.Role, &u.KdfSalt, &u.AuthPubkey, &u.IdentityPubkey, &u.EncKeyBundle, &u.BundleVersion, &u.SyncKey, &u.TotpSecret, &verified, &u.StatusText, &u.StatusColor, &u.CreatedAt, &disabled, &isBot, &u.PermissionsJSON)
	if errors.Is(err, sql.ErrNoRows) {
		return u, ErrNotFound
	}
	u.TotpVerified = verified != 0
	u.Disabled = disabled != 0
	u.IsBot = isBot != 0
	u.Permissions = ResolveUserPermissions(u.Role, u.PermissionsJSON)
	return u, err
}

func (s *Store) GetUserByID(userID string) (User, error) {
	return getUserByID(s.DB, userID)
}

func getUserByID(q interface {
	QueryRow(query string, args ...any) *sql.Row
}, userID string) (User, error) {
	var u User
	var disabled, verified, isBot int
	err := q.QueryRow(
		`SELECT user_id, username, display_name, bio, avatar_color, avatar_url, role, kdf_salt, auth_pubkey, identity_pubkey, enc_key_bundle, bundle_version, sync_key, totp_secret, totp_verified, status_text, status_color, created_at, disabled, is_bot, permissions_json
		 FROM users WHERE user_id = ?`, userID,
	).Scan(&u.UserID, &u.Username, &u.DisplayName, &u.Bio, &u.AvatarColor, &u.AvatarURL, &u.Role, &u.KdfSalt, &u.AuthPubkey, &u.IdentityPubkey, &u.EncKeyBundle, &u.BundleVersion, &u.SyncKey, &u.TotpSecret, &verified, &u.StatusText, &u.StatusColor, &u.CreatedAt, &disabled, &isBot, &u.PermissionsJSON)
	if errors.Is(err, sql.ErrNoRows) {
		return u, ErrNotFound
	}
	u.TotpVerified = verified != 0
	u.Disabled = disabled != 0
	u.IsBot = isBot != 0
	u.Permissions = ResolveUserPermissions(u.Role, u.PermissionsJSON)
	return u, err
}

func (s *Store) ListActiveUsers() ([]User, error) {
	return s.ListUsers(false)
}

func (s *Store) ListUsers(includeDisabled bool) ([]User, error) {
	query := `SELECT user_id, username, display_name, bio, avatar_color, avatar_url, role, kdf_salt, auth_pubkey, identity_pubkey, enc_key_bundle, bundle_version, status_text, status_color, created_at, disabled, is_bot, permissions_json
		 FROM users WHERE disabled = 0 ORDER BY created_at ASC`
	if includeDisabled {
		query = `SELECT user_id, username, display_name, bio, avatar_color, avatar_url, role, kdf_salt, auth_pubkey, identity_pubkey, enc_key_bundle, bundle_version, status_text, status_color, created_at, disabled, is_bot, permissions_json
		 FROM users ORDER BY created_at ASC`
	}
	rows, err := s.DB.Query(query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []User
	for rows.Next() {
		var u User
		var disabled, isBot int
		if err := rows.Scan(&u.UserID, &u.Username, &u.DisplayName, &u.Bio, &u.AvatarColor, &u.AvatarURL, &u.Role, &u.KdfSalt, &u.AuthPubkey, &u.IdentityPubkey, &u.EncKeyBundle, &u.BundleVersion, &u.StatusText, &u.StatusColor, &u.CreatedAt, &disabled, &isBot, &u.PermissionsJSON); err != nil {
			return nil, err
		}
		u.Disabled = disabled != 0
		u.IsBot = isBot != 0
		u.Permissions = ResolveUserPermissions(u.Role, u.PermissionsJSON)
		out = append(out, u)
	}
	return out, rows.Err()
}

func (s *Store) UpdateUserBundleVersion(userID, encKeyBundle string, bundleVersion int) error {
	var res sql.Result
	var err error
	switch bundleVersion {
	case 1:
		res, err = s.DB.Exec(`UPDATE users SET enc_key_bundle = ? WHERE user_id = ? AND bundle_version = 1`, encKeyBundle, userID)
	case 2:
		res, err = s.DB.Exec(`UPDATE users SET enc_key_bundle = ?, bundle_version = 2, sync_key = '' WHERE user_id = ?`, encKeyBundle, userID)
	default:
		return ErrConflict
	}
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) DisableUser(userID string) error {
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var role string
	var disabled, isBot int
	if err := tx.QueryRow(`SELECT role, disabled, is_bot FROM users WHERE user_id = ?`, userID).Scan(&role, &disabled, &isBot); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		return err
	}
	if role == "admin" && isBot == 0 && disabled == 0 {
		var otherAdmins int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM users WHERE role = 'admin' AND is_bot = 0 AND disabled = 0 AND user_id != ?`, userID).Scan(&otherAdmins); err != nil {
			return err
		}
		if otherAdmins == 0 {
			return ErrLastAdmin
		}
	}
	if _, err := tx.Exec(`UPDATE users SET disabled = 1 WHERE user_id = ?`, userID); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE devices SET revoked = 1 WHERE user_id = ?`, userID); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM sessions WHERE user_id = ?`, userID); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM push_tokens WHERE user_id = ?`, userID); err != nil {
		return err
	}
	now := time.Now().Unix()
	if _, err := tx.Exec(`UPDATE mcp_api_keys SET revoked_at = ? WHERE owner_user_id = ? AND revoked_at IS NULL`, now, userID); err != nil {
		return err
	}
	if isBot != 0 {
		if _, err := tx.Exec(`UPDATE bots SET enabled = 0, updated_at = ? WHERE user_id = ?`, now, userID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) UpsertDevice(d Device) error {
	res, err := s.DB.Exec(
		`INSERT INTO devices (device_id, user_id, device_name, push_platform, push_token, created_at, last_seen_at, revoked)
		 VALUES (?, ?, ?, ?, ?, ?, ?, 0)
		 ON CONFLICT(device_id) DO UPDATE SET
		   device_name = excluded.device_name,
		   last_seen_at = excluded.last_seen_at
		 WHERE devices.user_id = excluded.user_id AND devices.revoked = 0`,
		d.DeviceID, d.UserID, d.DeviceName, d.PushPlatform, d.PushToken, d.CreatedAt, d.LastSeenAt,
	)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrConflict
	}
	return nil
}

func (s *Store) GetDevice(deviceID string) (Device, error) {
	var d Device
	var revoked int
	err := s.DB.QueryRow(
		`SELECT device_id, user_id, device_name, push_platform, push_token, created_at, last_seen_at, revoked
		 FROM devices WHERE device_id = ?`, deviceID,
	).Scan(&d.DeviceID, &d.UserID, &d.DeviceName, &d.PushPlatform, &d.PushToken, &d.CreatedAt, &d.LastSeenAt, &revoked)
	if errors.Is(err, sql.ErrNoRows) {
		return d, ErrNotFound
	}
	d.Revoked = revoked != 0
	return d, err
}

func (s *Store) ListUserDevices(userID string) ([]Device, error) {
	rows, err := s.DB.Query(
		`SELECT device_id, user_id, device_name, push_platform, push_token, created_at, last_seen_at, revoked
		 FROM devices WHERE user_id = ? AND revoked = 0 ORDER BY created_at ASC`, userID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Device
	for rows.Next() {
		var d Device
		var revoked int
		if err := rows.Scan(&d.DeviceID, &d.UserID, &d.DeviceName, &d.PushPlatform, &d.PushToken, &d.CreatedAt, &d.LastSeenAt, &revoked); err != nil {
			return nil, err
		}
		d.Revoked = revoked != 0
		out = append(out, d)
	}
	return out, rows.Err()
}

func (s *Store) ListActiveUserDevices(userID string, now int64) ([]Device, error) {
	rows, err := s.DB.Query(
		`SELECT d.device_id, d.user_id, d.device_name, d.push_platform, d.push_token,
		        d.created_at, d.last_seen_at, d.revoked, COUNT(s.token_hash)
		 FROM devices d
		 JOIN sessions s ON s.device_id = d.device_id AND s.user_id = d.user_id
		 WHERE d.user_id = ? AND d.revoked = 0 AND s.expires_at >= ?
		 GROUP BY d.device_id, d.user_id, d.device_name, d.push_platform, d.push_token,
		          d.created_at, d.last_seen_at, d.revoked
		 ORDER BY d.last_seen_at DESC, d.created_at ASC`,
		userID, now,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Device
	for rows.Next() {
		var d Device
		var revoked int
		if err := rows.Scan(
			&d.DeviceID, &d.UserID, &d.DeviceName, &d.PushPlatform, &d.PushToken,
			&d.CreatedAt, &d.LastSeenAt, &revoked, &d.ActiveSessions,
		); err != nil {
			return nil, err
		}
		d.Revoked = revoked != 0
		out = append(out, d)
	}
	return out, rows.Err()
}

func (s *Store) RevokeDevice(userID, deviceID string) error {
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	res, err := tx.Exec(`UPDATE devices SET revoked = 1 WHERE device_id = ? AND user_id = ?`, deviceID, userID)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrNotFound
	}
	if _, err := tx.Exec(`DELETE FROM sessions WHERE device_id = ?`, deviceID); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM push_tokens WHERE device_id = ? AND user_id = ?`, deviceID, userID); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) CreateInvite(codeHash, createdBy, role string, expiresAt int64) error {
	_, err := s.DB.Exec(
		`INSERT INTO invites (code_hash, created_by, role, expires_at) VALUES (?, ?, ?, ?)`,
		codeHash, createdBy, role, expiresAt,
	)
	return err
}

func (s *Store) ConsumeInvite(codeHash, usedBy string, now int64) (string, error) {
	tx, err := s.DB.Begin()
	if err != nil {
		return "", err
	}
	defer func() { _ = tx.Rollback() }()

	var role string
	var expiresAt int64
	var usedAt sql.NullInt64
	err = tx.QueryRow(`SELECT role, expires_at, used_at FROM invites WHERE code_hash = ?`, codeHash).Scan(&role, &expiresAt, &usedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", err
	}
	if usedAt.Valid || expiresAt < now {
		return "", errors.New("invite expired or already used")
	}
	if _, err := tx.Exec(`UPDATE invites SET used_by = ?, used_at = ? WHERE code_hash = ?`, usedBy, now, codeHash); err != nil {
		return "", err
	}
	return role, tx.Commit()
}

// SaveRoomKeys persists sealed room-key records in append-only mode.
// Existing (epoch, user_id) entries are strictly immutable and are never overwritten
// so neither a compromised call nor a race can poison previously distributed epochs.
func (s *Store) SaveRoomKeys(keys []RoomKey) error {
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, k := range keys {
		_, err := tx.Exec(
			`INSERT INTO room_keys (epoch, user_id, encrypted_room_key, granted_by, created_at)
			 VALUES (?, ?, ?, ?, ?)
			 ON CONFLICT(epoch, user_id) DO NOTHING`,
			k.Epoch, k.UserID, k.EncryptedRoomKey, k.GrantedBy, k.CreatedAt,
		)
		if err != nil {
			return err
		}
	}
	return tx.Commit()
}

// MaxRoomKeyEpoch returns the highest epoch recorded in room_keys or mcp_key_room_keys (0 if empty).
func (s *Store) MaxRoomKeyEpoch() (int, error) {
	var maxEp int
	err := s.DB.QueryRow(
		`SELECT MAX(ep) FROM (
			SELECT COALESCE(MAX(epoch), 0) AS ep FROM room_keys
			UNION ALL
			SELECT COALESCE(MAX(epoch), 0) AS ep FROM mcp_key_room_keys
		)`,
	).Scan(&maxEp)
	return maxEp, err
}

func (s *Store) GetRoomKeysForUser(userID string) ([]RoomKey, error) {
	return getRoomKeysForUserWith(s.DB, userID)
}

func getRoomKeysForUserWith(q messageQueryExecutor, userID string) ([]RoomKey, error) {
	rows, err := q.Query(
		`SELECT epoch, user_id, encrypted_room_key, granted_by, created_at
		 FROM room_keys WHERE user_id = ? ORDER BY epoch ASC`, userID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []RoomKey
	for rows.Next() {
		var k RoomKey
		if err := rows.Scan(&k.Epoch, &k.UserID, &k.EncryptedRoomKey, &k.GrantedBy, &k.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	return out, rows.Err()
}

func (s *Store) CreateSession(tokenHash, userID, deviceID string, expiresAt int64) error {
	res, err := s.DB.Exec(
		`INSERT INTO sessions (token_hash, user_id, device_id, expires_at)
		 SELECT ?, ?, ?, ?
		 WHERE EXISTS (SELECT 1 FROM devices WHERE device_id = ? AND user_id = ? AND revoked = 0)`,
		tokenHash, userID, deviceID, expiresAt, deviceID, userID,
	)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrNotFound
	}
	return nil
}

// RevokeDeviceSessionsForSession checks the initiating credential at the
// mutation boundary. A previously admitted but revoked request cannot revoke
// a later session of the same device.
func (s *Store) RevokeDeviceSessionsForSession(tokenHash, userID, deviceID string, now int64) (map[string]struct{}, error) {
	tx, err := s.DB.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	var active int
	err = tx.QueryRow(`
		SELECT 1 FROM sessions s
		JOIN users u ON u.user_id = s.user_id
		JOIN devices d ON d.device_id = s.device_id AND d.user_id = s.user_id
		WHERE s.token_hash = ? AND s.user_id = ? AND s.device_id = ?
		  AND s.expires_at >= ? AND u.disabled = 0 AND d.revoked = 0`,
		tokenHash, userID, deviceID, now).Scan(&active)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	rows, err := tx.Query(`DELETE FROM sessions WHERE user_id = ? AND device_id = ? RETURNING token_hash`, userID, deviceID)
	if err != nil {
		return nil, err
	}
	revoked := make(map[string]struct{})
	for rows.Next() {
		var hash string
		if err := rows.Scan(&hash); err != nil {
			rows.Close()
			return nil, err
		}
		revoked[hash] = struct{}{}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return revoked, nil
}

func (s *Store) ValidateSession(tokenHash string, now int64) (string, string, error) {
	var userID, deviceID string
	var expiresAt int64
	err := s.DB.QueryRow(
		`SELECT s.user_id, s.device_id, s.expires_at
		 FROM sessions s
		 JOIN users u ON u.user_id = s.user_id
		 JOIN devices d ON d.device_id = s.device_id AND d.user_id = s.user_id
		 WHERE s.token_hash = ? AND u.disabled = 0 AND d.revoked = 0`, tokenHash,
	).Scan(&userID, &deviceID, &expiresAt)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", ErrNotFound
	}
	if err != nil {
		return "", "", err
	}
	if expiresAt < now {
		_, _ = s.DB.Exec(`DELETE FROM sessions WHERE token_hash = ?`, tokenHash)
		return "", "", ErrNotFound
	}
	return userID, deviceID, nil
}

type messageQueryExecutor interface {
	Exec(query string, args ...any) (sql.Result, error)
	Query(query string, args ...any) (*sql.Rows, error)
	QueryRow(query string, args ...any) *sql.Row
}

func decodeChannelAllowedUsers(raw string) ([]string, error) {
	var users []string
	if err := json.Unmarshal([]byte(raw), &users); err != nil || users == nil || len(users) > 256 {
		return nil, ErrInvalidChannelAccessList
	}
	seen := make(map[string]struct{}, len(users))
	for _, userID := range users {
		if userID == "" {
			return nil, ErrInvalidChannelAccessList
		}
		if _, exists := seen[userID]; exists {
			return nil, ErrInvalidChannelAccessList
		}
		seen[userID] = struct{}{}
	}
	return users, nil
}

func normalizeChannelKind(kind string) string {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "voice":
		return "voice"
	case "dm":
		return "dm"
	default:
		return "text"
	}
}

func normalizeMaxParticipants(kind string, max int) int {
	if kind == "dm" {
		return 2
	}
	if max <= 0 {
		return 10
	}
	if max > 10 {
		return 10
	}
	if kind == "voice" && max < 2 {
		return 2
	}
	return max
}

func channelAccessAllowed(queryer messageQueryExecutor, channelID, userID, role string) (bool, error) {
	var raw sql.NullString
	var kind string
	err := queryer.QueryRow(`SELECT allowed_users, COALESCE(kind, 'text') FROM channels WHERE channel_id = ?`, channelID).Scan(&raw, &kind)
	if errors.Is(err, sql.ErrNoRows) {
		return false, ErrNotFound
	}
	if err != nil {
		return false, err
	}
	if !raw.Valid {
		return false, ErrInvalidChannelAccessList
	}
	allowedUsers, err := decodeChannelAllowedUsers(raw.String)
	if err != nil {
		return false, err
	}
	// Private DMs are strictly restricted to their two participants (never visible to third-party admins).
	if kind == "dm" {
		for _, allowedUserID := range allowedUsers {
			if allowedUserID == userID {
				return true, nil
			}
		}
		return false, nil
	}
	if role == "admin" || len(allowedUsers) == 0 {
		return true, nil
	}
	for _, allowedUserID := range allowedUsers {
		if allowedUserID == userID {
			return true, nil
		}
	}
	return false, nil
}

// sessionMessageAuthority resolves the current actor role and expiry in the
// same transaction as the message ACL and mutation. No cached role can
// authorize a session-bound write.
func sessionMessageAuthority(tx *sql.Tx, hash, userID, deviceID string) (string, int64, error) {
	var role string
	var expiresAt int64
	err := tx.QueryRow(`
		SELECT u.role, s.expires_at FROM sessions s
		JOIN users u ON u.user_id = s.user_id
		JOIN devices d ON d.device_id = s.device_id AND d.user_id = s.user_id
		WHERE s.token_hash = ? AND s.user_id = ? AND s.device_id = ?
		  AND u.disabled = 0 AND d.revoked = 0`,
		hash, userID, deviceID).Scan(&role, &expiresAt)
	if errors.Is(err, sql.ErrNoRows) {
		return "", 0, ErrSessionAuthorityDenied
	}
	if err != nil {
		return "", 0, err
	}
	if expiresAt <= time.Now().Unix() {
		return "", 0, ErrSessionAuthorityDenied
	}
	return role, expiresAt, nil
}

// InsertMessageForSession requires a current persisted user session. Keep
// InsertMessageForUser for existing non-session callers (including MCP).
func (s *Store) InsertMessageForSession(m Message, sessionHash string) (int64, bool, error) {
	if sessionHash == "" {
		return 0, false, ErrSessionAuthorityDenied
	}
	return s.insertMessageForUser(m, "", sessionHash, "", "", nil)
}

func (s *Store) InsertMessageForUser(m Message, role string) (int64, bool, error) {
	return s.insertMessageForUser(m, role, "", "", "", nil)
}

// InsertMessageForMCPUserKey binds a personal MCP credential to the same
// transaction as channel access, insertion and exact retry resolution.
func (s *Store) InsertMessageForMCPUserKey(m Message, role, keyID, keyHash string) (int64, bool, error) {
	if keyID == "" || keyHash == "" {
		return 0, false, ErrMCPAuthorityDenied
	}
	return s.insertMessageForUser(m, role, "", keyID, keyHash, nil)
}

// InsertMessageForMCPBotKey validates both the initiating credential and
// the delegated bot in the message transaction.
func (s *Store) InsertMessageForMCPBotKey(m Message, authority MCPBotSendAuthority) (int64, bool, error) {
	if authority.KeyID == "" || authority.KeyHash == "" || authority.TargetBotID == "" {
		return 0, false, ErrMCPAuthorityDenied
	}
	return s.insertMessageForUser(m, "bot", "", "", "", &authority)
}

func (s *Store) insertMessageForUser(m Message, role, sessionHash, keyID, keyHash string, botAuthority *MCPBotSendAuthority) (seq int64, inserted bool, err error) {
	if m.ChannelID == "" {
		m.ChannelID = "general"
	}
	tx, err := s.DB.Begin()
	if err != nil {
		return 0, false, err
	}
	defer func() { _ = tx.Rollback() }()

	var expiresAt int64
	if sessionHash != "" {
		role, expiresAt, err = sessionMessageAuthority(tx, sessionHash, m.SenderUserID, m.SenderDeviceID)
		if err != nil {
			return 0, false, err
		}
	}
	var keyExpiry *int64
	if keyID != "" {
		keyExpiry, err = mcpUserChatAuthority(tx, m.SenderUserID, m.SenderDeviceID, m.ChannelID, role, keyID, keyHash, "chat:write")
		if err != nil {
			return 0, false, err
		}
	}
	if botAuthority != nil {
		keyExpiry, err = mcpBotChatAuthority(tx, m.SenderUserID, m.SenderDeviceID, m.ChannelID, *botAuthority, "chat:write")
		if err != nil {
			return 0, false, err
		}
	}
	allowed, err := channelAccessAllowed(tx, m.ChannelID, m.SenderUserID, role)
	if err != nil {
		return 0, false, err
	}
	if !allowed {
		return 0, false, ErrChannelAccessDenied
	}
	seq, inserted, err = insertMessageWith(tx, m)
	if err != nil {
		return 0, false, err
	}
	if sessionHash != "" && expiresAt <= time.Now().Unix() {
		return 0, false, ErrSessionAuthorityDenied
	}
	if keyExpiry != nil && *keyExpiry <= time.Now().Unix() {
		return 0, false, ErrMCPAuthorityDenied
	}
	if err := tx.Commit(); err != nil {
		// A credential-bound caller must reauthorize in a fresh transaction
		// before resolving an ambiguous commit through an exact retry.
		if sessionHash != "" || keyID != "" || botAuthority != nil {
			return 0, false, err
		}
		existingSeq, found, lookupErr := s.findExactMessageRetry(m)
		if lookupErr != nil {
			return 0, false, errors.Join(err, lookupErr)
		}
		if found {
			return existingSeq, false, nil
		}
		return 0, false, err
	}
	return seq, inserted, nil
}

// InsertSystemMessageForUser inserts an immutable system notification (e.g. call_ended)
// with an empty SenderUserID after verifying the triggering actor is a participant in the target DM channel.
func (s *Store) InsertSystemMessageForUser(actorUserID, role string, m Message) (int64, bool, error) {
	return s.insertSystemMessageForUser(actorUserID, role, "", m)
}

// InsertSystemMessageForSession checks the triggering actor, not the empty
// persisted sender of a system notification.
func (s *Store) InsertSystemMessageForSession(actorUserID, sessionHash string, m Message) (int64, bool, error) {
	if sessionHash == "" {
		return 0, false, ErrSessionAuthorityDenied
	}
	return s.insertSystemMessageForUser(actorUserID, "", sessionHash, m)
}

func (s *Store) insertSystemMessageForUser(actorUserID, role, sessionHash string, m Message) (seq int64, inserted bool, err error) {
	if m.ChannelID == "" || m.SystemType != "call_ended" {
		return 0, false, ErrConflict
	}
	tx, err := s.DB.Begin()
	if err != nil {
		return 0, false, err
	}
	defer func() { _ = tx.Rollback() }()

	var expiresAt int64
	if sessionHash != "" {
		role, expiresAt, err = sessionMessageAuthority(tx, sessionHash, actorUserID, m.SenderDeviceID)
		if err != nil {
			return 0, false, err
		}
	}
	var kind string
	if err := tx.QueryRow(`SELECT kind FROM channels WHERE channel_id = ?`, m.ChannelID).Scan(&kind); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return 0, false, ErrNotFound
		}
		return 0, false, err
	}
	if kind != "dm" {
		return 0, false, ErrChannelAccessDenied
	}
	allowed, err := channelAccessAllowed(tx, m.ChannelID, actorUserID, role)
	if err != nil {
		return 0, false, err
	}
	if !allowed {
		return 0, false, ErrChannelAccessDenied
	}
	m.SenderUserID = ""
	m.IsSystem = true
	m.HasFile = false
	m.ExpiresAt = nil
	seq, inserted, err = insertMessageWith(tx, m)
	if err != nil {
		return 0, false, err
	}
	if sessionHash != "" && expiresAt <= time.Now().Unix() {
		return 0, false, ErrSessionAuthorityDenied
	}
	if err := tx.Commit(); err != nil {
		// A session-bound caller must reauthorize in a fresh transaction
		// before resolving an ambiguous commit through an exact retry.
		if sessionHash != "" {
			return 0, false, err
		}
		existingSeq, found, lookupErr := s.findExactMessageRetry(m)
		if lookupErr != nil {
			return 0, false, errors.Join(err, lookupErr)
		}
		if found {
			return existingSeq, false, nil
		}
		return 0, false, err
	}
	return seq, inserted, nil
}

// messageAttemptDigestV1 binds the original wire attempt without retaining
// a second copy of its ciphertext. Length-framed fields are unambiguous,
// including arbitrary byte strings. Do not change this encoding in place.
func messageAttemptDigestV1(m Message) []byte {
	h := sha256.New()
	expiry := ""
	if m.ExpiresAt != nil {
		expiry = fmt.Sprint(*m.ExpiresAt)
	}
	for _, field := range []string{
		"hypercord/message-send/v1", m.MessageID, m.ChannelID,
		m.SenderUserID, m.SenderDeviceID, fmt.Sprint(m.KeyEpoch),
		m.Ciphertext, m.Nonce, expiry, fmt.Sprint(m.HasFile),
		fmt.Sprint(m.IsSystem), m.SystemType, fmt.Sprint(m.Silent),
	} {
		_, _ = fmt.Fprintf(h, "%d:%s", len(field), field)
	}
	return h.Sum(nil)
}

func insertMessageWith(queryer messageQueryExecutor, m Message) (seq int64, inserted bool, err error) {
	if m.ChannelID == "" {
		m.ChannelID = "general"
	}
	hasFileInt := 0
	if m.HasFile {
		hasFileInt = 1
	}
	isSystemInt := 0
	if m.IsSystem {
		isSystemInt = 1
	}
	res, insertErr := queryer.Exec(
		`INSERT INTO messages (message_id, channel_id, sender_user_id, sender_device_id, key_epoch, ciphertext, nonce, created_at, deleted, pinned, has_file, is_system, system_type, expires_at, send_attempt_digest)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, 0, 0, ?, ?, ?, ?, ?)`,
		m.MessageID, m.ChannelID, m.SenderUserID, m.SenderDeviceID, m.KeyEpoch, m.Ciphertext, m.Nonce, m.CreatedAt, hasFileInt, isSystemInt, m.SystemType, m.ExpiresAt, messageAttemptDigestV1(m),
	)
	if insertErr == nil {
		seq, insertErr = res.LastInsertId()
		if insertErr == nil {
			return seq, true, nil
		}
	}
	existingSeq, found, lookupErr := findExactMessageRetryWith(queryer, m)
	if lookupErr != nil {
		return 0, false, errors.Join(insertErr, lookupErr)
	}
	if found {
		return existingSeq, false, nil
	}
	return 0, false, insertErr
}

func (s *Store) findExactMessageRetry(m Message) (int64, bool, error) {
	return findExactMessageRetryWith(s.DB, m)
}

func findExactMessageRetryWith(queryer messageQueryExecutor, m Message) (int64, bool, error) {
	var (
		seq          int64
		channelID    string
		senderUserID string
		senderDevice string
		keyEpoch     int
		ciphertext   string
		nonce        string
		deleted      int
		hasFile      bool
		isSystem     bool
		systemType   string
		expiresAt    sql.NullInt64
		editedAt     sql.NullInt64
		digest       []byte
		hasDigest    bool
	)
	err := queryer.QueryRow(
		`SELECT seq, channel_id, sender_user_id, sender_device_id, key_epoch, ciphertext, nonce, deleted, has_file, is_system, system_type, expires_at, edited_at, send_attempt_digest, send_attempt_digest IS NOT NULL
		 FROM messages WHERE message_id = ?`, m.MessageID,
	).Scan(&seq, &channelID, &senderUserID, &senderDevice, &keyEpoch, &ciphertext, &nonce, &deleted, &hasFile, &isSystem, &systemType, &expiresAt, &editedAt, &digest, &hasDigest)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}

	expectedExpiry := sql.NullInt64{}
	if m.ExpiresAt != nil {
		expectedExpiry = sql.NullInt64{Int64: *m.ExpiresAt, Valid: true}
	}
	if deleted != 0 || channelID != m.ChannelID || senderUserID != m.SenderUserID ||
		senderDevice != m.SenderDeviceID || keyEpoch != m.KeyEpoch || expiresAt != expectedExpiry ||
		hasFile != m.HasFile || isSystem != m.IsSystem || systemType != m.SystemType {
		return 0, true, ErrConflict
	}
	if hasDigest {
		if !bytes.Equal(digest, messageAttemptDigestV1(m)) {
			return 0, true, ErrConflict
		}
	} else if editedAt.Valid || ciphertext != m.Ciphertext || nonce != m.Nonce {
		// Pre-migration edits destroyed the original attempt. Never infer
		// its identity from the edited representation or backfill a digest.
		return 0, true, ErrConflict
	}
	return seq, true, nil
}

func listChannelsWith(queryer messageQueryExecutor) ([]Channel, error) {
	rows, err := queryer.Query(`SELECT channel_id, name, COALESCE(kind, 'text'), COALESCE(max_participants, 10), COALESCE(dm_peer_key, ''), created_by, created_at, allowed_users FROM channels ORDER BY created_at ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Channel
	for rows.Next() {
		var c Channel
		var allowedRaw string
		if err := rows.Scan(&c.ChannelID, &c.Name, &c.Kind, &c.MaxParticipants, &c.DMPeerKey, &c.CreatedBy, &c.CreatedAt, &allowedRaw); err != nil {
			return nil, err
		}
		c.Kind = normalizeChannelKind(c.Kind)
		c.MaxParticipants = normalizeMaxParticipants(c.Kind, c.MaxParticipants)
		c.AllowedUsers, err = decodeChannelAllowedUsers(allowedRaw)
		if err != nil {
			return nil, fmt.Errorf("channel %s: %w", c.ChannelID, err)
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Store) UpdateChannel(channelID, name string, allowedUsers []string) error {
	if len(allowedUsers) > 256 {
		return ErrInvalidChannelAccessList
	}
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var exists int
	if err := tx.QueryRow(`SELECT 1 FROM channels WHERE channel_id = ?`, channelID).Scan(&exists); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		return err
	}

	seen := make(map[string]struct{}, len(allowedUsers))
	validated := make([]string, 0, len(allowedUsers))
	for _, userID := range allowedUsers {
		if userID == "" {
			return ErrInvalidChannelAccessList
		}
		if _, duplicate := seen[userID]; duplicate {
			continue
		}
		var userExists int
		if err := tx.QueryRow(`SELECT 1 FROM users WHERE user_id = ?`, userID).Scan(&userExists); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return ErrNotFound
			}
			return err
		}
		seen[userID] = struct{}{}
		validated = append(validated, userID)
	}
	if validated == nil {
		validated = []string{}
	}
	b, err := json.Marshal(validated)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE channels SET name = ?, allowed_users = ? WHERE channel_id = ?`, name, string(b), channelID); err != nil {
		return err
	}
	return tx.Commit()
}

// UpdateChannelName changes only the channel name. It deliberately does not
// read and rewrite allowed_users, avoiding a stale-read ACL overwrite on a
// name-only PATCH that races with a membership update.
func (s *Store) UpdateChannelName(channelID, name string) error {
	res, err := s.DB.Exec(`UPDATE channels SET name = ? WHERE channel_id = ?`, name, channelID)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) GetChannelAllowedUsers(channelID string) ([]string, error) {
	var raw string
	err := s.DB.QueryRow(`SELECT allowed_users FROM channels WHERE channel_id = ?`, channelID).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return decodeChannelAllowedUsers(raw)
}

// CanChannelRecipientReceive resolves the active recipient and channel ACL in
// one snapshot immediately before a queued channel event is sent. Session
// recipients also require the current device-bound session.
func (s *Store) CanChannelRecipientReceive(channelID, userID, deviceID, sessionHash string) (bool, error) {
	return s.canQueuedRecipientReceive(channelID, userID, deviceID, sessionHash, queuedChannelRecipient)
}

// CanAdminRecipientReceive requires a current active admin and, when bound,
// its current device session. It does not interpret any channel identifier.
func (s *Store) CanAdminRecipientReceive(userID, deviceID, sessionHash string) (bool, error) {
	return s.canQueuedRecipientReceive("", userID, deviceID, sessionHash, queuedAdminRecipient)
}

// CanDirectRecipientReceive requires the current active recipient and, when
// session-bound, the exact current device session. It does not grant resource
// access or call membership; those remain separate authorization decisions.
func (s *Store) CanDirectRecipientReceive(userID, deviceID, sessionHash string) (bool, error) {
	return s.canQueuedRecipientReceive("", userID, deviceID, sessionHash, queuedDirectRecipient)
}

// CanVoiceRecipientReceive checks the current voice permission, voice channel
// and ACL together with the active recipient/session in one Store snapshot.
// Live room membership is owned separately by the Hub.
func (s *Store) CanVoiceRecipientReceive(channelID, userID, deviceID, sessionHash string) (bool, error) {
	return s.canQueuedRecipientReceive(channelID, userID, deviceID, sessionHash, queuedVoiceRecipient)
}

// VoicePrincipal contains server-captured identity and session binding.
type VoicePrincipal struct {
	UserID, DeviceID, SessionHash string
}

// CanVoiceKeyReceive checks both endpoints of a queued voice key packet in
// one persisted snapshot. Live membership is checked separately by the Hub.
func (s *Store) CanVoiceKeyReceive(channelID string, recipient, source VoicePrincipal) (bool, error) {
	tx, err := s.DB.Begin()
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()
	for _, principal := range []VoicePrincipal{recipient, source} {
		allowed, err := canQueuedRecipientReceiveTx(tx, channelID, principal.UserID, principal.DeviceID, principal.SessionHash, queuedVoiceRecipient)
		if err != nil || !allowed {
			return false, err
		}
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	return true, nil
}

// FilterVoiceSnapshotChannels intersects the captured room IDs with current
// roster visibility in one Store snapshot. Visibility does not require the
// permission to join a voice call.
func (s *Store) FilterVoiceSnapshotChannels(channelIDs []string, userID, deviceID, sessionHash string) (map[string]bool, error) {
	tx, err := s.DB.Begin()
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	var role string
	var expiresAt int64
	if sessionHash != "" {
		role, expiresAt, err = sessionMessageAuthority(tx, sessionHash, userID, deviceID)
	} else {
		err = tx.QueryRow("SELECT role FROM users WHERE user_id = ? AND disabled = 0", userID).Scan(&role)
	}
	if err != nil {
		return nil, err
	}
	visible := make(map[string]bool, len(channelIDs))
	for _, channelID := range channelIDs {
		var kind string
		err := tx.QueryRow("SELECT kind FROM channels WHERE channel_id = ?", channelID).Scan(&kind)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if kind != "voice" {
			continue
		}
		allowed, err := channelAccessAllowed(tx, channelID, userID, role)
		if errors.Is(err, ErrInvalidChannelAccessList) || errors.Is(err, ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if allowed {
			visible[channelID] = true
		}
	}
	if sessionHash != "" && expiresAt <= time.Now().Unix() {
		return nil, ErrSessionAuthorityDenied
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return visible, nil
}

// CanSFURecipientReceive preserves non-DM SFU room eligibility while checking
// the current active recipient/session, voice permission and channel ACL.
func (s *Store) CanSFURecipientReceive(channelID, userID, deviceID, sessionHash string) (bool, error) {
	return s.canQueuedRecipientReceive(channelID, userID, deviceID, sessionHash, queuedSFURecipient)
}

// AuthorizeSFURoom returns admission parameters only from the same
// persisted snapshot that authorized the session, permission and ACL.
// It does not hold a database transaction across WebRTC operations.
func (s *Store) AuthorizeSFURoom(channelID, userID, deviceID, sessionHash string) (Channel, bool, error) {
	tx, err := s.DB.Begin()
	if err != nil {
		return Channel{}, false, err
	}
	defer func() { _ = tx.Rollback() }()
	return authorizeSFURoomTx(tx, channelID, userID, deviceID, sessionHash)
}

func authorizeSFURoomTx(tx *sql.Tx, channelID, userID, deviceID, sessionHash string) (Channel, bool, error) {
	allowed, err := canQueuedRecipientReceiveTx(tx, channelID, userID, deviceID, sessionHash, queuedSFURecipient)
	if err != nil || !allowed {
		return Channel{}, false, err
	}
	ch, err := getChannelWith(tx, channelID)
	if err != nil {
		return Channel{}, false, err
	}
	if err := tx.Commit(); err != nil {
		return Channel{}, false, err
	}
	return ch, true, nil
}

// WithSFURoomAuthority reserves this Store's sole database connection across
// authorization and a short in-memory registry operation. Commit the read
// transaction before invoking fn so a failed commit cannot publish a peer.
// Other operations through this Store cannot interleave; this is not a lock
// against external database writers. fn must not access the Store, perform
// network I/O or invoke external callbacks, and must complete synchronously.
func (s *Store) WithSFURoomAuthority(channelID, userID, deviceID, sessionHash string, fn func(Channel) bool) (bool, error) {
	if fn == nil || s.DB.Stats().MaxOpenConnections != 1 {
		return false, ErrSessionAuthorityDenied
	}
	ctx := context.Background()
	conn, err := s.DB.Conn(ctx)
	if err != nil {
		return false, err
	}
	defer conn.Close()
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()
	ch, allowed, err := authorizeSFURoomTx(tx, channelID, userID, deviceID, sessionHash)
	if err != nil || !allowed {
		return false, err
	}
	return fn(ch), nil
}

// SFUPrincipal contains server-captured identity and session binding.
type SFUPrincipal struct {
	UserID, DeviceID, SessionHash string
}

// CanSFUTrackMetadataReceive authorizes both the subscriber and the original
// publisher in the same persisted snapshot. No token is taken from the wire.
func (s *Store) CanSFUTrackMetadataReceive(channelID string, recipient, source SFUPrincipal) (bool, error) {
	tx, err := s.DB.Begin()
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()
	for _, principal := range []SFUPrincipal{recipient, source} {
		allowed, err := canQueuedRecipientReceiveTx(tx, channelID, principal.UserID, principal.DeviceID, principal.SessionHash, queuedSFURecipient)
		if err != nil || !allowed {
			return false, err
		}
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	return true, nil
}

type queuedRecipientAudience uint8

const (
	queuedChannelRecipient queuedRecipientAudience = iota + 1
	queuedAdminRecipient
	queuedDirectRecipient
	queuedVoiceRecipient
	queuedSFURecipient
)

func (s *Store) canQueuedRecipientReceive(channelID, userID, deviceID, sessionHash string, audience queuedRecipientAudience) (bool, error) {
	tx, err := s.DB.Begin()
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()
	allowed, err := canQueuedRecipientReceiveTx(tx, channelID, userID, deviceID, sessionHash, audience)
	if err != nil || !allowed {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	return true, nil
}

func canQueuedRecipientReceiveTx(tx *sql.Tx, channelID, userID, deviceID, sessionHash string, audience queuedRecipientAudience) (bool, error) {
	var err error
	var role string
	var expiresAt int64
	if sessionHash != "" {
		role, expiresAt, err = sessionMessageAuthority(tx, sessionHash, userID, deviceID)
	} else {
		err = tx.QueryRow("SELECT role FROM users WHERE user_id = ? AND disabled = 0", userID).Scan(&role)
	}
	if err != nil {
		return false, err
	}
	var allowed bool
	switch audience {
	case queuedChannelRecipient:
		allowed, err = channelAccessAllowed(tx, channelID, userID, role)
	case queuedAdminRecipient:
		allowed = role == "admin"
	case queuedDirectRecipient:
		allowed = true // The addressed recipient passed the identity check above.
	case queuedVoiceRecipient, queuedSFURecipient:
		var kind, permissions string
		err = tx.QueryRow("SELECT kind FROM channels WHERE channel_id = ?", channelID).Scan(&kind)
		if err != nil ||
			(audience == queuedVoiceRecipient && kind != "voice") ||
			(audience == queuedSFURecipient && normalizeChannelKind(kind) == "dm") {
			return false, err
		}
		err = tx.QueryRow("SELECT permissions_json FROM users WHERE user_id = ?", userID).Scan(&permissions)
		if err != nil || !ResolveUserPermissions(role, permissions).CanUseVoice {
			return false, err
		}
		allowed, err = channelAccessAllowed(tx, channelID, userID, role)
	}
	if err != nil || !allowed {
		return false, err
	}
	if sessionHash != "" && expiresAt <= time.Now().Unix() {
		return false, ErrSessionAuthorityDenied
	}
	return true, nil
}

func (s *Store) CanUserAccessChannel(channelID, userID, role string) (bool, error) {
	return channelAccessAllowed(s.DB, channelID, userID, role)
}

func (s *Store) ListAccessibleChannels(userID, role string) ([]Channel, error) {
	tx, err := s.DB.Begin()
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	channels, err := listAccessibleChannelsWith(tx, userID, role)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return channels, nil
}

func listAccessibleChannelsWith(queryer messageQueryExecutor, userID, role string) ([]Channel, error) {
	channels, err := listChannelsWith(queryer)
	if err != nil {
		return nil, err
	}
	out := make([]Channel, 0, len(channels))
	for _, channel := range channels {
		if channel.Kind == "dm" {
			for _, allowedUserID := range channel.AllowedUsers {
				if allowedUserID == userID {
					out = append(out, channel)
					break
				}
			}
			continue
		}
		if role == "admin" || len(channel.AllowedUsers) == 0 {
			out = append(out, channel)
			continue
		}
		for _, allowedUserID := range channel.AllowedUsers {
			if allowedUserID == userID {
				out = append(out, channel)
				break
			}
		}
	}
	return out, nil
}

func listAccessibleChannelIDsWith(queryer messageQueryExecutor, userID, role string) ([]string, error) {
	channels, err := listAccessibleChannelsWith(queryer, userID, role)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(channels))
	for _, channel := range channels {
		out = append(out, channel.ChannelID)
	}
	return out, nil
}

func (s *Store) GetMessageChannelID(messageID string) (string, error) {
	var channelID string
	err := s.DB.QueryRow(`SELECT channel_id FROM messages WHERE message_id = ?`, messageID).Scan(&channelID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return channelID, err
}

func (s *Store) GetMessageByID(messageID string) (Message, error) {
	return getMessageByIDWith(s.DB, messageID)
}

func getMessageByIDWith(queryer messageQueryExecutor, messageID string) (Message, error) {
	var m Message
	var edited, exp sql.NullInt64
	var deleted, pinned, isSystem int
	err := queryer.QueryRow(
		`SELECT seq, message_id, channel_id, sender_user_id, sender_device_id, key_epoch, ciphertext, nonce, created_at, edited_at, deleted, pinned, is_system, system_type, expires_at
		 FROM messages WHERE message_id = ?`, messageID,
	).Scan(&m.Seq, &m.MessageID, &m.ChannelID, &m.SenderUserID, &m.SenderDeviceID, &m.KeyEpoch, &m.Ciphertext, &m.Nonce, &m.CreatedAt, &edited, &deleted, &pinned, &isSystem, &m.SystemType, &exp)
	if errors.Is(err, sql.ErrNoRows) {
		return m, ErrNotFound
	}
	if err != nil {
		return m, err
	}
	if edited.Valid {
		v := edited.Int64
		m.EditedAt = &v
	}
	if exp.Valid {
		v := exp.Int64
		m.ExpiresAt = &v
	}
	m.Deleted = deleted != 0
	m.Pinned = pinned != 0
	m.IsSystem = isSystem != 0
	return m, nil
}

// GetMessageForMCPKey binds the envelope to its canonical channel and
// current read grant within one SQLite snapshot. No envelope is returned
// on denial or a transaction failure.
func (s *Store) GetMessageForMCPKey(messageID, userID, role string, authority MCPMessageAuthority, admittedChannels map[string]struct{}) (Message, error) {
	tx, err := s.DB.Begin()
	if err != nil {
		return Message{}, err
	}
	defer func() { _ = tx.Rollback() }()
	var channelID string
	err = tx.QueryRow("SELECT channel_id FROM messages WHERE message_id = ?", messageID).Scan(&channelID)
	if errors.Is(err, sql.ErrNoRows) {
		return Message{}, ErrChannelAccessDenied
	}
	if err != nil {
		return Message{}, err
	}
	// The admitted grant may narrow current authority, never widen it.
	if admittedChannels != nil {
		if _, ok := admittedChannels[channelID]; !ok {
			return Message{}, ErrChannelAccessDenied
		}
	}
	expiry, err := mcpMessageAuthorityForScope(tx, userID, role, channelID, authority, "chat:read")
	if err != nil {
		return Message{}, err
	}
	allowed, err := channelAccessAllowed(tx, channelID, userID, role)
	if errors.Is(err, ErrNotFound) || (err == nil && !allowed) {
		return Message{}, ErrChannelAccessDenied
	}
	if err != nil {
		return Message{}, err
	}
	msg, err := getMessageByIDWith(tx, messageID)
	if err != nil {
		return Message{}, err
	}
	if expiry != nil && *expiry <= time.Now().Unix() {
		return Message{}, ErrMCPAuthorityDenied
	}
	if err := tx.Commit(); err != nil {
		return Message{}, err
	}
	return msg, nil
}

// withMessageChannelAccess serializes the ACL check and a message mutation in
// one SQLite transaction. A concurrent ACL update cannot slip between the check
// and the write and commit an operation using a stale membership snapshot.
func (s *Store) withMessageChannelAccess(messageID, userID, role string, mutate func(*sql.Tx) error) error {
	return s.withMessageMutationAuthority(messageID, userID, role, "", "", nil, mutate)
}

// withMessageMutationAuthority checks a bound session before the existing ACL
// and operation-specific authorization in the same mutation transaction.
func (s *Store) withMessageMutationAuthority(messageID, userID, role, deviceID, sessionHash string, mcpAuthority *MCPMessageAuthority, mutate func(*sql.Tx) error) error {
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var expiresAt int64
	if sessionHash != "" {
		var currentRole string
		currentRole, expiresAt, err = sessionMessageAuthority(tx, sessionHash, userID, deviceID)
		if err != nil {
			return err
		}
		if currentRole != role {
			return ErrChannelAccessDenied
		}
	}
	var channelID string
	err = tx.QueryRow(`SELECT channel_id FROM messages WHERE message_id = ?`, messageID).Scan(&channelID)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	var keyExpiry *int64
	if mcpAuthority != nil {
		keyExpiry, err = mcpMessageMutationAuthority(tx, userID, role, channelID, *mcpAuthority)
		if err != nil {
			return err
		}
	}
	allowed, err := channelAccessAllowed(tx, channelID, userID, role)
	if err != nil {
		return err
	}
	if !allowed {
		return ErrChannelAccessDenied
	}
	if err := mutate(tx); err != nil {
		return err
	}
	if sessionHash != "" && expiresAt <= time.Now().Unix() {
		return ErrSessionAuthorityDenied
	}
	if keyExpiry != nil && *keyExpiry <= time.Now().Unix() {
		return ErrMCPAuthorityDenied
	}
	return tx.Commit()
}

func (s *Store) PinMessageForUser(messageID, userID, role string, pinned bool) error {
	return s.pinMessageForUser(messageID, userID, role, "", "", nil, pinned)
}

// PinMessageForSession requires a current bound session for both pin and
// unpin, in addition to the persisted channel and pin permission checks.
func (s *Store) PinMessageForSession(messageID, userID, role, deviceID, sessionHash string, pinned bool) error {
	if sessionHash == "" {
		return ErrSessionAuthorityDenied
	}
	return s.pinMessageForUser(messageID, userID, role, deviceID, sessionHash, nil, pinned)
}

// PinMessageForMCPKey binds both pin directions to the current stored
// credential and the existing persisted pin permission.
func (s *Store) PinMessageForMCPKey(messageID, userID, role string, authority MCPMessageAuthority, pinned bool) error {
	return s.pinMessageForUser(messageID, userID, role, "", "", &authority, pinned)
}

func (s *Store) pinMessageForUser(messageID, userID, role, deviceID, sessionHash string, mcpAuthority *MCPMessageAuthority, pinned bool) error {
	return s.withMessageMutationAuthority(messageID, userID, role, deviceID, sessionHash, mcpAuthority, func(tx *sql.Tx) error {
		// The channel ACL above used the caller's role snapshot. Require that
		// snapshot to still match the active principal before mutating, and
		// resolve the pin permission within this same transaction.
		var currentRole, permissionsJSON string
		var disabled int
		err := tx.QueryRow(`SELECT role, permissions_json, disabled FROM users WHERE user_id = ?`, userID).Scan(&currentRole, &permissionsJSON, &disabled)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrChannelAccessDenied
		}
		if err != nil {
			return err
		}
		if disabled != 0 || currentRole != role || !ResolveUserPermissions(currentRole, permissionsJSON).CanPinMessages {
			return ErrChannelAccessDenied
		}
		value := 0
		if pinned {
			value = 1
		}
		res, err := tx.Exec(`UPDATE messages SET pinned = ? WHERE message_id = ? AND deleted = 0 AND is_system = 0`, value, messageID)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if n == 0 {
			return ErrNotFound
		}
		return nil
	})
}

func (s *Store) EditMessageForUser(messageID, senderUserID, role, ciphertext, nonce string, editedAt int64) error {
	return s.editMessageForUser(messageID, senderUserID, role, "", "", nil, ciphertext, nonce, editedAt)
}

// EditMessageForSession preserves owner-only edits and checks the requesting
// session (which may belong to a different device of the same owner).
func (s *Store) EditMessageForSession(messageID, senderUserID, role, deviceID, sessionHash, ciphertext, nonce string, editedAt int64) error {
	if sessionHash == "" {
		return ErrSessionAuthorityDenied
	}
	return s.editMessageForUser(messageID, senderUserID, role, deviceID, sessionHash, nil, ciphertext, nonce, editedAt)
}

// EditMessageForMCPKey binds the current credential to the owner-only edit.
func (s *Store) EditMessageForMCPKey(messageID, senderUserID, role string, authority MCPMessageAuthority, ciphertext, nonce string, editedAt int64) error {
	return s.editMessageForUser(messageID, senderUserID, role, "", "", &authority, ciphertext, nonce, editedAt)
}

func (s *Store) editMessageForUser(messageID, senderUserID, role, deviceID, sessionHash string, mcpAuthority *MCPMessageAuthority, ciphertext, nonce string, editedAt int64) error {
	return s.withMessageMutationAuthority(messageID, senderUserID, role, deviceID, sessionHash, mcpAuthority, func(tx *sql.Tx) error {
		// Reject stale authority and resolve the edit grant in the same
		// transaction as the channel ACL and owner-bound mutation.
		var currentRole, permissionsJSON string
		var disabled int
		err := tx.QueryRow(`SELECT role, permissions_json, disabled FROM users WHERE user_id = ?`, senderUserID).Scan(&currentRole, &permissionsJSON, &disabled)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrChannelAccessDenied
		}
		if err != nil {
			return err
		}
		if disabled != 0 || currentRole != role || !ResolveUserPermissions(currentRole, permissionsJSON).CanEditOwnMessages {
			return ErrChannelAccessDenied
		}
		res, err := tx.Exec(
			`UPDATE messages SET ciphertext = ?, nonce = ?, edited_at = ? WHERE message_id = ? AND sender_user_id = ? AND deleted = 0 AND is_system = 0`,
			ciphertext, nonce, editedAt, messageID, senderUserID,
		)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if n == 0 {
			return ErrNotFound
		}
		return nil
	})
}

func (s *Store) DeleteMessageForUser(messageID, requesterUserID, role string) error {
	// This entry point has no caller permission snapshot. The persisted
	// permissions checked inside the transaction remain the authority.
	return s.DeleteMessageWithPerm(messageID, requesterUserID, role, true, true)
}

func (s *Store) DeleteMessageWithPerm(messageID, requesterUserID, role string, canDeleteOwn, canDeleteAny bool) error {
	return s.deleteMessageWithPerm(messageID, requesterUserID, role, "", "", nil, canDeleteOwn, canDeleteAny)
}

// DeleteMessageForSession requires a current bound session in addition to
// the existing owner/other permission snapshot and persisted channel policy.
func (s *Store) DeleteMessageForSession(messageID, requesterUserID, role, deviceID, sessionHash string, canDeleteOwn, canDeleteAny bool) error {
	if sessionHash == "" {
		return ErrSessionAuthorityDenied
	}
	return s.deleteMessageWithPerm(messageID, requesterUserID, role, deviceID, sessionHash, nil, canDeleteOwn, canDeleteAny)
}

// DeleteMessageForMCPKey requires current credential authority as well as
// the distinct persisted own-message and other-message deletion grants.
func (s *Store) DeleteMessageForMCPKey(messageID, requesterUserID, role string, authority MCPMessageAuthority) error {
	return s.DeleteMessageForMCPKeyWithPerm(messageID, requesterUserID, role, authority, true, true)
}

// DeleteMessageForMCPKeyWithPerm additionally intersects captured deletion
// permissions with the current persisted grants; it never expands a snapshot.
func (s *Store) DeleteMessageForMCPKeyWithPerm(messageID, requesterUserID, role string, authority MCPMessageAuthority, canDeleteOwn, canDeleteAny bool) error {
	return s.deleteMessageWithPerm(messageID, requesterUserID, role, "", "", &authority, canDeleteOwn, canDeleteAny)
}

func (s *Store) deleteMessageWithPerm(messageID, requesterUserID, role, deviceID, sessionHash string, mcpAuthority *MCPMessageAuthority, canDeleteOwn, canDeleteAny bool) error {
	if !canDeleteOwn && !canDeleteAny {
		return ErrChannelAccessDenied
	}
	return s.withMessageMutationAuthority(messageID, requesterUserID, role, deviceID, sessionHash, mcpAuthority, func(tx *sql.Tx) error {
		var currentRole, permissionsJSON string
		var disabled int
		err := tx.QueryRow(`SELECT role, permissions_json, disabled FROM users WHERE user_id = ?`, requesterUserID).Scan(&currentRole, &permissionsJSON, &disabled)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrChannelAccessDenied
		}
		if err != nil {
			return err
		}
		if disabled != 0 || currentRole != role {
			return ErrChannelAccessDenied
		}
		// Intersect the caller snapshot with current permissions; never
		// expand a captured grant. Own and other-message grants are distinct.
		perms := ResolveUserPermissions(currentRole, permissionsJSON)
		own := canDeleteOwn && perms.CanDeleteOwnMessages
		other := canDeleteAny && perms.CanDeleteAnyMessages
		if !own && !other {
			return ErrChannelAccessDenied
		}
		query := `UPDATE messages SET ciphertext = '', nonce = '', send_attempt_digest = NULL, deleted = 1 WHERE message_id = ? AND is_system = 0`
		args := []any{messageID}
		if !other {
			query += " AND sender_user_id = ?"
			args = append(args, requesterUserID)
		} else if !own {
			query += " AND sender_user_id <> ?"
			args = append(args, requesterUserID)
		}
		res, err := tx.Exec(query, args...)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if n == 0 {
			return ErrNotFound
		}
		return nil
	})
}

func (s *Store) ToggleReactionForUser(messageID, userID, role, emoji string) (bool, error) {
	return s.toggleReactionForUser(messageID, userID, role, "", "", nil, emoji)
}

// ToggleReactionForSession checks the actor's current session in the same
// transaction as the channel ACL and actor-scoped reaction toggle.
func (s *Store) ToggleReactionForSession(messageID, userID, role, deviceID, sessionHash, emoji string) (bool, error) {
	if sessionHash == "" {
		return false, ErrSessionAuthorityDenied
	}
	return s.toggleReactionForUser(messageID, userID, role, deviceID, sessionHash, nil, emoji)
}

// ToggleReactionForMCPKey binds the actor-scoped reaction toggle to the
// current stored credential within the message mutation transaction.
func (s *Store) ToggleReactionForMCPKey(messageID, userID, role string, authority MCPMessageAuthority, emoji string) (bool, error) {
	return s.toggleReactionForUser(messageID, userID, role, "", "", &authority, emoji)
}

func (s *Store) toggleReactionForUser(messageID, userID, role, deviceID, sessionHash string, mcpAuthority *MCPMessageAuthority, emoji string) (active bool, err error) {
	err = s.withMessageMutationAuthority(messageID, userID, role, deviceID, sessionHash, mcpAuthority, func(tx *sql.Tx) error {
		res, err := tx.Exec(`DELETE FROM reactions WHERE message_id = ? AND user_id = ? AND emoji = ?`, messageID, userID, emoji)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if n > 0 {
			active = false
			return nil
		}
		if _, err := tx.Exec(`INSERT INTO reactions (message_id, user_id, emoji) VALUES (?, ?, ?)`, messageID, userID, emoji); err != nil {
			return err
		}
		active = true
		return nil
	})
	if (sessionHash != "" || mcpAuthority != nil) && err != nil {
		return false, err
	}
	return active, err
}

func (s *Store) SetTodoCheckForUser(messageID string, itemIdx int, done bool, userID, role string) error {
	return s.setTodoCheckForUser(messageID, itemIdx, done, userID, role, "", "", nil)
}

// SetTodoCheckForSession requires a current bound session for the shared
// checklist mutation in addition to the persisted channel ACL.
func (s *Store) SetTodoCheckForSession(messageID string, itemIdx int, done bool, userID, role, deviceID, sessionHash string) error {
	if sessionHash == "" {
		return ErrSessionAuthorityDenied
	}
	return s.setTodoCheckForUser(messageID, itemIdx, done, userID, role, deviceID, sessionHash, nil)
}

// SetTodoCheckForMCPKey binds the shared checklist mutation to the
// current stored credential and channel ACL within the same transaction.
func (s *Store) SetTodoCheckForMCPKey(messageID string, itemIdx int, done bool, userID, role string, authority MCPMessageAuthority) error {
	return s.setTodoCheckForUser(messageID, itemIdx, done, userID, role, "", "", &authority)
}

func (s *Store) setTodoCheckForUser(messageID string, itemIdx int, done bool, userID, role, deviceID, sessionHash string, mcpAuthority *MCPMessageAuthority) error {
	return s.withMessageMutationAuthority(messageID, userID, role, deviceID, sessionHash, mcpAuthority, func(tx *sql.Tx) error {
		_, err := tx.Exec(
			`INSERT INTO todo_checks (message_id, item_idx, done) VALUES (?, ?, ?)
			 ON CONFLICT(message_id, item_idx) DO UPDATE SET done = excluded.done`,
			messageID, itemIdx, boolToInt(done),
		)
		return err
	})
}

func (s *Store) UpsertReceiptForUser(messageID, userID, role string, deliveredAt, readAt *int64) error {
	return s.upsertReceiptForUser(messageID, userID, role, "", "", deliveredAt, readAt)
}

func (s *Store) UpsertReceiptForSession(messageID, userID, role, deviceID, sessionHash string, deliveredAt, readAt *int64) error {
	if sessionHash == "" {
		return ErrSessionAuthorityDenied
	}
	return s.upsertReceiptForUser(messageID, userID, role, deviceID, sessionHash, deliveredAt, readAt)
}

func (s *Store) upsertReceiptForUser(messageID, userID, role, deviceID, sessionHash string, deliveredAt, readAt *int64) error {
	return s.withMessageMutationAuthority(messageID, userID, role, deviceID, sessionHash, nil, func(tx *sql.Tx) error {
		_, err := tx.Exec(
			`INSERT INTO receipts (message_id, user_id, delivered_at, read_at)
			 VALUES (?, ?, ?, ?)
			 ON CONFLICT(message_id, user_id) DO UPDATE SET
			   delivered_at = COALESCE(receipts.delivered_at, excluded.delivered_at),
			   read_at = COALESCE(excluded.read_at, receipts.read_at)`,
			messageID, userID, deliveredAt, readAt,
		)
		return err
	})
}

func (s *Store) CreateChannel(c Channel) error {
	kind := normalizeChannelKind(c.Kind)
	maxP := normalizeMaxParticipants(kind, c.MaxParticipants)
	_, err := s.DB.Exec(
		`INSERT INTO channels (channel_id, name, kind, max_participants, dm_peer_key, created_by, created_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		c.ChannelID, c.Name, kind, maxP, c.DMPeerKey, c.CreatedBy, c.CreatedAt,
	)
	return err
}

func (s *Store) DeleteChannel(channelID string) error {
	if channelID == "general" {
		return errors.New("cannot delete default channel")
	}
	res, err := s.DB.Exec(`DELETE FROM channels WHERE channel_id = ?`, channelID)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func listMessagesAfterChannelsWith(queryer messageQueryExecutor, afterSeq int64, limit int, channelIDs []string) ([]Message, error) {
	if len(channelIDs) == 0 {
		return []Message{}, nil
	}
	if len(channelIDs) > 1000 {
		return nil, fmt.Errorf("too many accessible channels")
	}
	if limit <= 0 || limit > 200 {
		limit = 100
	}
	placeholders := make([]string, len(channelIDs))
	args := make([]any, 0, len(channelIDs)+2)
	args = append(args, afterSeq)
	for i, channelID := range channelIDs {
		placeholders[i] = "?"
		args = append(args, channelID)
	}
	args = append(args, limit)
	query := `SELECT seq, message_id, channel_id, sender_user_id, sender_device_id, key_epoch, ciphertext, nonce, created_at, edited_at, deleted, pinned, is_system, system_type, expires_at
		 FROM messages WHERE seq > ? AND channel_id IN (` + strings.Join(placeholders, ",") + `) ORDER BY seq ASC LIMIT ?`
	rows, err := queryer.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Message
	for rows.Next() {
		var m Message
		var editedAt, expiresAt sql.NullInt64
		var deleted, pinned, isSystem int
		if err := rows.Scan(&m.Seq, &m.MessageID, &m.ChannelID, &m.SenderUserID, &m.SenderDeviceID, &m.KeyEpoch, &m.Ciphertext, &m.Nonce, &m.CreatedAt, &editedAt, &deleted, &pinned, &isSystem, &m.SystemType, &expiresAt); err != nil {
			return nil, err
		}
		if editedAt.Valid {
			v := editedAt.Int64
			m.EditedAt = &v
		}
		if expiresAt.Valid {
			v := expiresAt.Int64
			m.ExpiresAt = &v
		}
		m.Deleted = deleted != 0
		m.Pinned = pinned != 0
		m.IsSystem = isSystem != 0
		out = append(out, m)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := attachReactionsWith(queryer, out); err != nil {
		return nil, err
	}
	return out, nil
}

func listMessagesAfterChannelWith(queryer messageQueryExecutor, channelID string, afterSeq int64, limit int) ([]Message, bool, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := queryer.Query(
		`SELECT seq, message_id, channel_id, sender_user_id, sender_device_id, key_epoch, ciphertext, nonce, created_at, edited_at, deleted, pinned, is_system, system_type, expires_at
		 FROM messages WHERE channel_id = ? AND seq > ? AND deleted = 0 ORDER BY seq ASC LIMIT ?`,
		channelID, afterSeq, limit+1,
	)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	var out []Message
	for rows.Next() {
		var m Message
		var editedAt, expiresAt sql.NullInt64
		var deleted, pinned, isSystem int
		if err := rows.Scan(&m.Seq, &m.MessageID, &m.ChannelID, &m.SenderUserID, &m.SenderDeviceID, &m.KeyEpoch, &m.Ciphertext, &m.Nonce, &m.CreatedAt, &editedAt, &deleted, &pinned, &isSystem, &m.SystemType, &expiresAt); err != nil {
			return nil, false, err
		}
		if editedAt.Valid {
			v := editedAt.Int64
			m.EditedAt = &v
		}
		if expiresAt.Valid {
			v := expiresAt.Int64
			m.ExpiresAt = &v
		}
		m.Deleted = deleted != 0
		m.Pinned = pinned != 0
		m.IsSystem = isSystem != 0
		out = append(out, m)
	}
	if err := rows.Err(); err != nil {
		return nil, false, err
	}
	hasMore := len(out) > limit
	if hasMore {
		out = out[:limit]
	}
	if err := attachReactionsWith(queryer, out); err != nil {
		return nil, false, err
	}
	return out, hasMore, nil
}

// ListMessagesAfterForUser computes the accessible channel set and reads sync
// messages from the same SQLite snapshot, so an ACL revocation cannot race a sync.
func (s *Store) ListMessagesAfterForUser(userID, role string, afterSeq int64, limit int) ([]Message, error) {
	tx, err := s.DB.Begin()
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	channelIDs, err := listAccessibleChannelIDsWith(tx, userID, role)
	if err != nil {
		return nil, err
	}
	messages, err := listMessagesAfterChannelsWith(tx, afterSeq, limit, channelIDs)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return messages, nil
}

// ListFileMessagesForUser returns encrypted file-bearing messages across all channels/DMs
// accessible to the user (or one specific accessible channel when channelID != "").
// It combines all indexed has_file=1 rows with a bounded recent-message scan so pre-v2.2
// encrypted attachments are also discoverable client-side without storing filenames on server.
func (s *Store) ListFileMessagesForUser(userID, role, channelID string, limit int) ([]Message, error) {
	if limit <= 0 || limit > 400 {
		limit = 200
	}
	tx, err := s.DB.Begin()
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	var channelIDs []string
	if strings.TrimSpace(channelID) != "" {
		allowed, err := channelAccessAllowed(tx, channelID, userID, role)
		if err != nil {
			return nil, err
		}
		if !allowed {
			return nil, ErrChannelAccessDenied
		}
		channelIDs = []string{channelID}
	} else {
		channelIDs, err = listAccessibleChannelIDsWith(tx, userID, role)
		if err != nil {
			return nil, err
		}
	}
	if len(channelIDs) == 0 {
		return []Message{}, nil
	}
	if len(channelIDs) > 1000 {
		return nil, fmt.Errorf("too many accessible channels")
	}

	placeholders := make([]string, len(channelIDs))
	inArgs := make([]any, 0, len(channelIDs)+1)
	for i, cid := range channelIDs {
		placeholders[i] = "?"
		inArgs = append(inArgs, cid)
	}
	inClause := strings.Join(placeholders, ",")

	scanQuery := func(whereExtra string, rowLimit int) ([]Message, error) {
		args := make([]any, 0, len(inArgs)+1)
		args = append(args, inArgs...)
		args = append(args, rowLimit)
		q := `SELECT seq, message_id, channel_id, sender_user_id, sender_device_id, key_epoch, ciphertext, nonce, created_at, edited_at, deleted, pinned, has_file, expires_at
			FROM messages WHERE deleted = 0 AND channel_id IN (` + inClause + `)` + whereExtra + ` ORDER BY seq DESC LIMIT ?`
		rows, err := tx.Query(q, args...)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		var list []Message
		for rows.Next() {
			var m Message
			var editedAt, expiresAt sql.NullInt64
			var deleted, pinned, hasFile int
			if err := rows.Scan(&m.Seq, &m.MessageID, &m.ChannelID, &m.SenderUserID, &m.SenderDeviceID, &m.KeyEpoch, &m.Ciphertext, &m.Nonce, &m.CreatedAt, &editedAt, &deleted, &pinned, &hasFile, &expiresAt); err != nil {
				return nil, err
			}
			if editedAt.Valid {
				v := editedAt.Int64
				m.EditedAt = &v
			}
			if expiresAt.Valid {
				v := expiresAt.Int64
				m.ExpiresAt = &v
			}
			m.Deleted = deleted != 0
			m.Pinned = pinned != 0
			m.HasFile = hasFile != 0
			list = append(list, m)
		}
		return list, rows.Err()
	}

	flagged, err := scanQuery(` AND has_file = 1`, limit)
	if err != nil {
		return nil, err
	}
	recentFallback, err := scanQuery(` AND has_file = 0`, limit)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}

	seen := make(map[int64]bool, len(flagged)+len(recentFallback))
	out := make([]Message, 0, len(flagged)+len(recentFallback))
	for _, m := range flagged {
		if !seen[m.Seq] {
			seen[m.Seq] = true
			out = append(out, m)
		}
	}
	for _, m := range recentFallback {
		if len(out) >= limit {
			break
		}
		if !seen[m.Seq] {
			seen[m.Seq] = true
			out = append(out, m)
		}
	}
	return out, nil
}

// ListMessagesAfterChannelForUser pages forward history after checking channel
// access and reading messages from the same SQLite snapshot.
func (s *Store) ListMessagesAfterChannelForUser(channelID, userID, role string, afterSeq int64, limit int) ([]Message, bool, error) {
	tx, err := s.DB.Begin()
	if err != nil {
		return nil, false, err
	}
	defer func() { _ = tx.Rollback() }()
	allowed, err := channelAccessAllowed(tx, channelID, userID, role)
	if err != nil {
		return nil, false, err
	}
	if !allowed {
		return nil, false, ErrChannelAccessDenied
	}
	messages, hasMore, err := listMessagesAfterChannelWith(tx, channelID, afterSeq, limit)
	if err != nil {
		return nil, false, err
	}
	if err := tx.Commit(); err != nil {
		return nil, false, err
	}
	return messages, hasMore, nil
}

func listMessagesBeforeWith(queryer messageQueryExecutor, channelID string, beforeSeq int64, limit int) ([]Message, bool, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	var rows *sql.Rows
	var err error
	fetchLimit := limit + 1
	if channelID != "" && beforeSeq > 0 {
		rows, err = queryer.Query(
			`SELECT seq, message_id, channel_id, sender_user_id, sender_device_id, key_epoch, ciphertext, nonce, created_at, edited_at, deleted, pinned, is_system, system_type, expires_at
			 FROM messages WHERE channel_id = ? AND seq < ? AND deleted = 0 ORDER BY seq DESC LIMIT ?`,
			channelID, beforeSeq, fetchLimit,
		)
	} else if channelID != "" {
		rows, err = queryer.Query(
			`SELECT seq, message_id, channel_id, sender_user_id, sender_device_id, key_epoch, ciphertext, nonce, created_at, edited_at, deleted, pinned, is_system, system_type, expires_at
			 FROM messages WHERE channel_id = ? AND deleted = 0 ORDER BY seq DESC LIMIT ?`,
			channelID, fetchLimit,
		)
	} else if beforeSeq > 0 {
		rows, err = queryer.Query(
			`SELECT seq, message_id, channel_id, sender_user_id, sender_device_id, key_epoch, ciphertext, nonce, created_at, edited_at, deleted, pinned, is_system, system_type, expires_at
			 FROM messages WHERE seq < ? AND deleted = 0 ORDER BY seq DESC LIMIT ?`,
			beforeSeq, fetchLimit,
		)
	} else {
		rows, err = queryer.Query(
			`SELECT seq, message_id, channel_id, sender_user_id, sender_device_id, key_epoch, ciphertext, nonce, created_at, edited_at, deleted, pinned, is_system, system_type, expires_at
			 FROM messages WHERE deleted = 0 ORDER BY seq DESC LIMIT ?`,
			fetchLimit,
		)
	}
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	var out []Message
	for rows.Next() {
		var m Message
		var editedAt, expiresAt sql.NullInt64
		var deleted, pinned, isSystem int
		if err := rows.Scan(&m.Seq, &m.MessageID, &m.ChannelID, &m.SenderUserID, &m.SenderDeviceID, &m.KeyEpoch, &m.Ciphertext, &m.Nonce, &m.CreatedAt, &editedAt, &deleted, &pinned, &isSystem, &m.SystemType, &expiresAt); err != nil {
			return nil, false, err
		}
		if editedAt.Valid {
			v := editedAt.Int64
			m.EditedAt = &v
		}
		if expiresAt.Valid {
			v := expiresAt.Int64
			m.ExpiresAt = &v
		}
		m.Deleted = deleted != 0
		m.Pinned = pinned != 0
		m.IsSystem = isSystem != 0
		out = append(out, m)
	}
	if err := rows.Err(); err != nil {
		return nil, false, err
	}
	hasMore := false
	if len(out) > limit {
		hasMore = true
		out = out[:limit]
	}
	// Reverse to seq ASC
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	if err := attachReactionsWith(queryer, out); err != nil {
		return nil, false, err
	}
	return out, hasMore, nil
}

// ListMessagesBeforeForUser performs ACL evaluation and history retrieval in a
// single read transaction. Unauthorized and malformed ACLs fail closed.
func (s *Store) ListMessagesBeforeForUser(channelID, userID, role string, beforeSeq int64, limit int) ([]Message, bool, error) {
	tx, err := s.DB.Begin()
	if err != nil {
		return nil, false, err
	}
	defer func() { _ = tx.Rollback() }()
	allowed, err := channelAccessAllowed(tx, channelID, userID, role)
	if err != nil {
		return nil, false, err
	}
	if !allowed {
		return nil, false, ErrChannelAccessDenied
	}
	messages, hasMore, err := listMessagesBeforeWith(tx, channelID, beforeSeq, limit)
	if err != nil {
		return nil, false, err
	}
	if err := tx.Commit(); err != nil {
		return nil, false, err
	}
	return messages, hasMore, nil
}

// ListMessageHistoryForMCPKey reads the authorized page, reactions and
// channel read states from the same SQLite snapshot as credential validation.
func (s *Store) ListMessageHistoryForMCPKey(channelID, userID, role string, authority MCPMessageAuthority, seq int64, limit int, forward bool) ([]Message, bool, map[string]int64, error) {
	if channelID == "" {
		return nil, false, nil, ErrChannelAccessDenied
	}
	tx, err := s.DB.Begin()
	if err != nil {
		return nil, false, nil, err
	}
	defer func() { _ = tx.Rollback() }()
	expiry, err := mcpMessageAuthorityForScope(tx, userID, role, channelID, authority, "chat:read")
	if err != nil {
		return nil, false, nil, err
	}
	allowed, err := channelAccessAllowed(tx, channelID, userID, role)
	if err != nil {
		return nil, false, nil, err
	}
	if !allowed {
		return nil, false, nil, ErrChannelAccessDenied
	}
	var messages []Message
	var hasMore bool
	if forward {
		messages, hasMore, err = listMessagesAfterChannelWith(tx, channelID, seq, limit)
	} else {
		messages, hasMore, err = listMessagesBeforeWith(tx, channelID, seq, limit)
	}
	if err != nil {
		return nil, false, nil, err
	}
	readStates, err := listChannelReadsWith(tx, channelID)
	if err != nil {
		return nil, false, nil, err
	}
	if expiry != nil && *expiry <= time.Now().Unix() {
		return nil, false, nil, ErrMCPAuthorityDenied
	}
	if err := tx.Commit(); err != nil {
		return nil, false, nil, err
	}
	return messages, hasMore, readStates, nil
}

func (s *Store) attachReactions(msgs []Message) error {
	return attachReactionsWith(s.DB, msgs)
}

func attachReactionsWith(queryer messageQueryExecutor, msgs []Message) error {
	if len(msgs) == 0 {
		return nil
	}
	byID := make(map[string]*Message, len(msgs))
	for i := range msgs {
		byID[msgs[i].MessageID] = &msgs[i]
	}
	rows, err := queryer.Query(`SELECT message_id, user_id, emoji FROM reactions`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var mid, uid, em string
		if err := rows.Scan(&mid, &uid, &em); err != nil {
			return err
		}
		if m, ok := byID[mid]; ok {
			m.Reactions = append(m.Reactions, Reaction{UserID: uid, Emoji: em})
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	trows, err := queryer.Query(`SELECT message_id, item_idx, done FROM todo_checks`)
	if err != nil {
		return err
	}
	defer trows.Close()
	for trows.Next() {
		var mid string
		var idx, done int
		if err := trows.Scan(&mid, &idx, &done); err != nil {
			return err
		}
		if m, ok := byID[mid]; ok {
			m.TodoChecks = append(m.TodoChecks, TodoCheck{ItemIdx: idx, Done: done != 0})
		}
	}
	return trows.Err()
}

func (s *Store) MessageCount() (int, error) {
	var n int
	err := s.DB.QueryRow(`SELECT COUNT(*) FROM messages WHERE deleted = 0`).Scan(&n)
	return n, err
}

type SoundpadItem struct {
	SoundID   string `json:"sound_id"`
	Name      string `json:"name"`
	Mime      string `json:"mime"`
	Size      int64  `json:"size"`
	CreatedBy string `json:"created_by"`
	CreatedAt int64  `json:"created_at"`
}

func (s *Store) InsertSoundpad(item SoundpadItem) error {
	_, err := s.DB.Exec(
		`INSERT INTO soundpad (sound_id, name, mime, size, created_by, created_at) VALUES (?, ?, ?, ?, ?, ?)`,
		item.SoundID, item.Name, item.Mime, item.Size, item.CreatedBy, item.CreatedAt,
	)
	return err
}

func (s *Store) InsertSoundpadWithinQuota(item SoundpadItem, quota int64, maxItems int) error {
	if item.Size <= 0 || quota <= 0 || item.Size > quota || maxItems <= 0 {
		return ErrQuotaExceeded
	}
	res, err := s.DB.Exec(
		`INSERT INTO soundpad (sound_id, name, mime, size, created_by, created_at)
		 SELECT ?, ?, ?, ?, ?, ?
		 WHERE (SELECT COUNT(*) FROM soundpad WHERE created_by = ?) < ?
		   AND COALESCE((SELECT SUM(size) FROM soundpad WHERE created_by = ?), 0) <= ?`,
		item.SoundID, item.Name, item.Mime, item.Size, item.CreatedBy, item.CreatedAt,
		item.CreatedBy, maxItems, item.CreatedBy, quota-item.Size,
	)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrQuotaExceeded
	}
	return nil
}

func (s *Store) GetSoundpad(soundID string) (SoundpadItem, error) {
	var item SoundpadItem
	err := s.DB.QueryRow(
		`SELECT sound_id, name, mime, size, created_by, created_at FROM soundpad WHERE sound_id = ?`,
		soundID,
	).Scan(&item.SoundID, &item.Name, &item.Mime, &item.Size, &item.CreatedBy, &item.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return item, ErrNotFound
	}
	return item, err
}

func (s *Store) ListSoundpad() ([]SoundpadItem, error) {
	rows, err := s.DB.Query(`SELECT sound_id, name, mime, size, created_by, created_at FROM soundpad ORDER BY created_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SoundpadItem
	for rows.Next() {
		var it SoundpadItem
		if err := rows.Scan(&it.SoundID, &it.Name, &it.Mime, &it.Size, &it.CreatedBy, &it.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

func (s *Store) DeleteSoundpad(soundID string) error {
	res, err := s.DB.Exec(`DELETE FROM soundpad WHERE sound_id = ?`, soundID)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) DeleteSoundpadForUser(soundID, userID string) error {
	res, err := s.DB.Exec(`DELETE FROM soundpad WHERE sound_id = ? AND created_by = ?`, soundID, userID)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) CreateBlob(b Blob) error {
	_, err := s.DB.Exec(
		`INSERT INTO blobs (blob_id, uploader_user_id, size, status, chunk_count, created_at, expires_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?)`,
		b.BlobID, b.UploaderUserID, b.Size, b.Status, b.ChunkCount, b.CreatedAt, b.ExpiresAt,
	)
	return err
}

const (
	DefaultMaxBlobsPerUser         = 1000
	DefaultMaxActiveUploadsPerUser = 10
	DefaultMaxActiveUploadsGlobal  = 1000
)

const (
	MaxSharedMediaBytes               = int64(25 << 20)
	DefaultMaxSharedMediaItemsPerUser = 32
	DefaultSharedMediaQuotaPerUser    = int64(256 << 20)
)

// CreateBlobWithinQuota atomically reserves bytes and bounds file count and active uploads.
func (s *Store) CreateBlobWithinQuota(b Blob, quota int64) error {
	return s.CreateBlobWithinLimits(b, quota, DefaultMaxBlobsPerUser, DefaultMaxActiveUploadsPerUser, DefaultMaxActiveUploadsGlobal)
}

func (s *Store) CreateBlobWithinLimits(b Blob, quota int64, maxBlobsPerUser, maxActivePerUser, maxActiveGlobal int) error {
	if b.Size <= 0 || quota <= 0 || b.Size > quota {
		return ErrQuotaExceeded
	}
	if b.BlobID == "" || b.UploaderUserID == "" || maxBlobsPerUser <= 0 || maxActivePerUser <= 0 || maxActiveGlobal <= 0 {
		return ErrUploadLimitReached
	}
	now := time.Now().Unix()
	res, err := s.DB.Exec(
		`INSERT INTO blobs (blob_id, uploader_user_id, size, status, chunk_count, created_at, expires_at)
		 SELECT ?, ?, ?, ?, ?, ?, ?
		 WHERE COALESCE((SELECT SUM(size) FROM blobs WHERE expires_at IS NULL OR expires_at >= ?), 0)
		         + COALESCE((SELECT SUM(size_bytes) FROM shared_media WHERE expires_at >= ?), 0) <= ?
		   AND (SELECT COUNT(*) FROM blobs WHERE uploader_user_id = ? AND (expires_at IS NULL OR expires_at >= ?)) < ?
		   AND (SELECT COUNT(*) FROM blobs WHERE uploader_user_id = ? AND status IN ('uploading', 'completing') AND (expires_at IS NULL OR expires_at >= ?)) < ?
		   AND (SELECT COUNT(*) FROM blobs WHERE status IN ('uploading', 'completing') AND (expires_at IS NULL OR expires_at >= ?)) < ?`,
		b.BlobID, b.UploaderUserID, b.Size, b.Status, b.ChunkCount, b.CreatedAt, b.ExpiresAt,
		now, now, quota-b.Size,
		b.UploaderUserID, now, maxBlobsPerUser,
		b.UploaderUserID, now, maxActivePerUser,
		now, maxActiveGlobal,
	)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 1 {
		return nil
	}
	var totalForUser, activeForUser, activeGlobal int
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM blobs WHERE uploader_user_id = ? AND (expires_at IS NULL OR expires_at >= ?)`, b.UploaderUserID, now).Scan(&totalForUser); err != nil {
		return err
	}
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM blobs WHERE uploader_user_id = ? AND status IN ('uploading', 'completing') AND (expires_at IS NULL OR expires_at >= ?)`, b.UploaderUserID, now).Scan(&activeForUser); err != nil {
		return err
	}
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM blobs WHERE status IN ('uploading', 'completing') AND (expires_at IS NULL OR expires_at >= ?)`, now).Scan(&activeGlobal); err != nil {
		return err
	}
	if totalForUser >= maxBlobsPerUser || activeForUser >= maxActivePerUser || activeGlobal >= maxActiveGlobal {
		return ErrUploadLimitReached
	}
	return ErrQuotaExceeded
}

func (s *Store) GetBlob(blobID string) (Blob, error) {
	var b Blob
	var expiresAt sql.NullInt64
	err := s.DB.QueryRow(
		`SELECT blob_id, uploader_user_id, size, status, chunk_count, created_at, expires_at
		 FROM blobs WHERE blob_id = ?`, blobID,
	).Scan(&b.BlobID, &b.UploaderUserID, &b.Size, &b.Status, &b.ChunkCount, &b.CreatedAt, &expiresAt)
	if errors.Is(err, sql.ErrNoRows) {
		return b, ErrNotFound
	}
	if expiresAt.Valid {
		v := expiresAt.Int64
		b.ExpiresAt = &v
	}
	return b, err
}

func (s *Store) CompleteBlob(blobID string, size int64) error {
	_, err := s.DB.Exec(`UPDATE blobs SET status = 'complete', size = ? WHERE blob_id = ?`, size, blobID)
	return err
}

func (s *Store) ClaimBlobCompletion(blobID, userID string, size, now int64) error {
	res, err := s.DB.Exec(
		`UPDATE blobs SET status = 'completing'
		 WHERE blob_id = ? AND uploader_user_id = ? AND status = 'uploading' AND size = ?
		   AND (expires_at IS NULL OR expires_at >= ?)`,
		blobID, userID, size, now,
	)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) ReleaseBlobCompletion(blobID, userID string) error {
	_, err := s.DB.Exec(
		`UPDATE blobs SET status = 'uploading'
		 WHERE blob_id = ? AND uploader_user_id = ? AND status = 'completing'`,
		blobID, userID,
	)
	return err
}

func (s *Store) CompleteBlobForUser(blobID, userID string, size, now int64) error {
	res, err := s.DB.Exec(
		`UPDATE blobs SET status = 'complete'
		 WHERE blob_id = ? AND uploader_user_id = ? AND status = 'completing' AND size = ?
		   AND (expires_at IS NULL OR expires_at >= ?)`,
		blobID, userID, size, now,
	)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) DeleteBlob(blobID string) error {
	res, err := s.DB.Exec(`DELETE FROM blobs WHERE blob_id = ?`, blobID)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) DeleteBlobForUser(blobID, userID string) error {
	res, err := s.DB.Exec(`DELETE FROM blobs WHERE blob_id = ? AND uploader_user_id = ?`, blobID, userID)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) ListCompleteBlobsAt(now int64) ([]Blob, error) {
	return s.listCompleteBlobs(`status = 'complete' AND (expires_at IS NULL OR expires_at >= ?)`, []any{now})
}

func (s *Store) ListCompleteBlobsForUserAt(userID string, now int64) ([]Blob, error) {
	return s.listCompleteBlobs(`status = 'complete' AND uploader_user_id = ? AND (expires_at IS NULL OR expires_at >= ?)`, []any{userID, now})
}

func (s *Store) listCompleteBlobs(where string, args []any) ([]Blob, error) {
	query := `SELECT blob_id, uploader_user_id, size, status, chunk_count, created_at, expires_at FROM blobs WHERE ` + where + ` ORDER BY created_at DESC`
	rows, err := s.DB.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Blob
	for rows.Next() {
		var b Blob
		var exp sql.NullInt64
		if err := rows.Scan(&b.BlobID, &b.UploaderUserID, &b.Size, &b.Status, &b.ChunkCount, &b.CreatedAt, &exp); err != nil {
			return nil, err
		}
		if exp.Valid {
			v := exp.Int64
			b.ExpiresAt = &v
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

func (s *Store) DeleteAllBlobs() ([]string, error) {
	tx, err := s.DB.Begin()
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	rows, err := tx.Query(`SELECT blob_id FROM blobs`)
	if err != nil {
		return nil, err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			_ = rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(`DELETE FROM blobs`); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return ids, nil
}

func (s *Store) TotalBlobBytesAt(now int64) (int64, error) {
	var total sql.NullInt64
	err := s.DB.QueryRow(`SELECT COALESCE(SUM(size), 0) FROM blobs WHERE expires_at IS NULL OR expires_at >= ?`, now).Scan(&total)
	return total.Int64, err
}

func (s *Store) TotalStoredBytesAt(now int64) (int64, error) {
	var total int64
	err := s.DB.QueryRow(`
		SELECT
			COALESCE((SELECT SUM(size) FROM blobs WHERE expires_at IS NULL OR expires_at >= ?), 0) +
			COALESCE((SELECT SUM(size_bytes) FROM shared_media WHERE expires_at >= ?), 0)
	`, now, now).Scan(&total)
	return total, err
}

func (s *Store) CreateSharedMediaWithinQuota(media SharedMedia, globalQuota, perUserQuota int64, maxItemsPerUser int) error {
	if media.MediaID == "" || media.ChannelID == "" || media.UploaderUserID == "" ||
		media.Size <= 0 || media.ExpiresAt <= media.CreatedAt || maxItemsPerUser <= 0 {
		return ErrUploadLimitReached
	}
	if globalQuota <= 0 || perUserQuota <= 0 || media.Size > MaxSharedMediaBytes ||
		media.Size > globalQuota || media.Size > perUserQuota {
		return ErrQuotaExceeded
	}

	now := time.Now().Unix()
	res, err := s.DB.Exec(`
		INSERT INTO shared_media (media_id, channel_id, uploader_user_id, size_bytes, created_at, expires_at)
		SELECT ?, ?, ?, ?, ?, ?
		WHERE (SELECT COUNT(*) FROM shared_media WHERE uploader_user_id = ? AND expires_at >= ?) < ?
		  AND COALESCE((SELECT SUM(size_bytes) FROM shared_media WHERE uploader_user_id = ? AND expires_at >= ?), 0) <= ?
		  AND COALESCE((SELECT SUM(size) FROM blobs WHERE expires_at IS NULL OR expires_at >= ?), 0)
		      + COALESCE((SELECT SUM(size_bytes) FROM shared_media WHERE expires_at >= ?), 0) <= ?
	`,
		media.MediaID, media.ChannelID, media.UploaderUserID, media.Size, media.CreatedAt, media.ExpiresAt,
		media.UploaderUserID, now, maxItemsPerUser,
		media.UploaderUserID, now, perUserQuota-media.Size,
		now, now, globalQuota-media.Size,
	)
	if err != nil {
		return err
	}
	inserted, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if inserted == 1 {
		return nil
	}

	var count int
	if err := s.DB.QueryRow(
		`SELECT COUNT(*) FROM shared_media WHERE uploader_user_id = ? AND expires_at >= ?`,
		media.UploaderUserID, now,
	).Scan(&count); err != nil {
		return err
	}
	if count >= maxItemsPerUser {
		return ErrUploadLimitReached
	}
	return ErrQuotaExceeded
}

func (s *Store) GetSharedMedia(mediaID string) (SharedMedia, error) {
	var media SharedMedia
	err := s.DB.QueryRow(`
		SELECT media_id, channel_id, uploader_user_id, size_bytes, created_at, expires_at
		FROM shared_media WHERE media_id = ?
	`, mediaID).Scan(
		&media.MediaID, &media.ChannelID, &media.UploaderUserID,
		&media.Size, &media.CreatedAt, &media.ExpiresAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return media, ErrNotFound
	}
	return media, err
}

func (s *Store) ListExpiredSharedMedia(now int64) ([]string, error) {
	rows, err := s.DB.Query("SELECT media_id FROM shared_media WHERE expires_at < ?", now)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var expired []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		expired = append(expired, id)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return expired, nil
}

func (s *Store) DeleteExpiredSharedMedia(ids []string, now int64) error {
	if len(ids) == 0 {
		return nil
	}
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	stmt, err := tx.Prepare("DELETE FROM shared_media WHERE media_id = ? AND expires_at < ?")
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, id := range ids {
		if _, err := stmt.Exec(id, now); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// RecoverInterruptedBlobCompletions is called once before the HTTP server starts.
// A process crash can leave an upload in "completing" after its chunks were
// written but before the DB commit; no in-flight completion exists at startup.
func (s *Store) RecoverInterruptedBlobCompletions() (int64, error) {
	res, err := s.DB.Exec(`UPDATE blobs SET status = 'uploading' WHERE status = 'completing'`)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func (s *Store) CleanupExpired(now int64) ([]string, error) {
	tx, err := s.DB.Begin()
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.Exec(`DELETE FROM messages WHERE expires_at IS NOT NULL AND expires_at < ?`, now); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(`DELETE FROM sessions WHERE expires_at < ?`, now); err != nil {
		return nil, err
	}

	rows, err := tx.Query(`SELECT blob_id FROM blobs WHERE expires_at IS NOT NULL AND expires_at < ?`, now)
	if err != nil {
		return nil, err
	}
	var expired []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			_ = rows.Close()
			return nil, err
		}
		expired = append(expired, id)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(`DELETE FROM blobs WHERE expires_at IS NOT NULL AND expires_at < ?`, now); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return expired, nil
}

type PushToken struct {
	DeviceID string
	UserID   string
	FCMToken string
	Platform string
}

func (s *Store) UpsertPushToken(deviceID, userID, fcmToken, platform string) error {
	return s.UpsertPushTokenWithInstallation(deviceID, userID, fcmToken, platform, "")
}

func (s *Store) UpsertPushTokenWithInstallation(deviceID, userID, fcmToken, platform, installationID string) error {
	if platform == "" {
		platform = "android"
	}
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if installationID != "" {
		// Remove stale push registrations for the SAME user's Firebase installation ID on re-login/re-install.
		// Scoped strictly to user_id so another user cannot hijack/evict a victim's push token.
		if _, err := tx.Exec(
			`DELETE FROM push_tokens WHERE user_id = ? AND installation_id = ? AND device_id != ?`,
			userID, installationID, deviceID,
		); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(
		`INSERT INTO push_tokens (device_id, user_id, fcm_token, platform, installation_id, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?)
		 ON CONFLICT(device_id) DO UPDATE SET
		   user_id = excluded.user_id,
		   fcm_token = excluded.fcm_token,
		   platform = excluded.platform,
		   installation_id = excluded.installation_id,
		   updated_at = excluded.updated_at`,
		deviceID, userID, fcmToken, platform, installationID, time.Now().Unix(),
	); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) DeletePushToken(deviceID string) error {
	_, err := s.DB.Exec(`DELETE FROM push_tokens WHERE device_id = ?`, deviceID)
	return err
}

func (s *Store) ListPushTokens() ([]PushToken, error) {
	rows, err := s.DB.Query(`
		SELECT p.device_id, p.user_id, p.fcm_token, p.platform
		FROM push_tokens p
		JOIN devices d ON d.device_id = p.device_id AND d.user_id = p.user_id
		JOIN users u ON u.user_id = p.user_id
		WHERE d.revoked = 0 AND u.disabled = 0`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []PushToken
	for rows.Next() {
		var pt PushToken
		if err := rows.Scan(&pt.DeviceID, &pt.UserID, &pt.FCMToken, &pt.Platform); err == nil {
			out = append(out, pt)
		}
	}
	return out, nil
}

func (s *Store) SetTempTotpCode(userID, code string) error {
	_, err := s.DB.Exec(`UPDATE users SET temp_totp_code = ?, totp_reset_required = 1 WHERE user_id = ?`, code, userID)
	return err
}

func (s *Store) ConsumeTempTotpCode(userID, code string) bool {
	var stored string
	var req int
	err := s.DB.QueryRow(`SELECT COALESCE(temp_totp_code, ''), COALESCE(totp_reset_required, 0) FROM users WHERE user_id = ?`, userID).Scan(&stored, &req)
	if err != nil || req == 0 || stored == "" || stored != code {
		return false
	}
	_, _ = s.DB.Exec(`UPDATE users SET temp_totp_code = '' WHERE user_id = ?`, userID)
	return true
}

func (s *Store) GetUserTotpResetRequired(userID string) bool {
	var req int
	_ = s.DB.QueryRow(`SELECT COALESCE(totp_reset_required, 0) FROM users WHERE user_id = ?`, userID).Scan(&req)
	return req != 0
}

func (s *Store) UpdateUserTotpSecret(userID, secret string) error {
	_, err := s.DB.Exec(`UPDATE users SET totp_secret = ?, totp_verified = 1, totp_reset_required = 0, temp_totp_code = '' WHERE user_id = ?`, secret, userID)
	return err
}

func (s *Store) SetUserPresenceStatus(userID, status string) error {
	if status != "online" && status != "idle" && status != "dnd" {
		status = "online"
	}
	_, err := s.DB.Exec(`UPDATE users SET presence_status = ? WHERE user_id = ?`, status, userID)
	return err
}

func (s *Store) GetUserPresenceStatus(userID string) string {
	var st string
	if err := s.DB.QueryRow(`SELECT COALESCE(presence_status, 'online') FROM users WHERE user_id = ?`, userID).Scan(&st); err != nil || st == "" {
		return "online"
	}
	return st
}

// UpsertChannelReadForUser validates the current non-session actor and
// channel ACL and returns the committed, monotonic cursor.
func (s *Store) UpsertChannelReadForUser(channelID, userID, role string, upToSeq int64) (int64, error) {
	return s.upsertChannelRead(channelID, userID, role, "", "", nil, upToSeq)
}

func (s *Store) UpsertChannelReadForSession(channelID, userID, role, deviceID, sessionHash string, upToSeq int64) (int64, error) {
	if sessionHash == "" {
		return 0, ErrSessionAuthorityDenied
	}
	return s.upsertChannelRead(channelID, userID, role, deviceID, sessionHash, nil, upToSeq)
}

// UpsertChannelReadForMCPKey binds the actor's cursor to the current
// stored credential within the existing channel cursor transaction.
func (s *Store) UpsertChannelReadForMCPKey(channelID, userID, role string, authority MCPMessageAuthority, upToSeq int64) (int64, error) {
	return s.upsertChannelRead(channelID, userID, role, "", "", &authority, upToSeq)
}

func (s *Store) upsertChannelRead(channelID, userID, role, deviceID, sessionHash string, mcpAuthority *MCPMessageAuthority, upToSeq int64) (int64, error) {
	if channelID == "" || userID == "" || upToSeq <= 0 {
		return 0, ErrChannelAccessDenied
	}
	tx, err := s.DB.Begin()
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	var currentRole string
	var expiresAt int64
	var keyExpiry *int64
	if mcpAuthority != nil {
		keyExpiry, err = mcpMessageMutationAuthority(tx, userID, role, channelID, *mcpAuthority)
		currentRole = role // The credential authority check verifies the persisted role.
	} else if sessionHash != "" {
		currentRole, expiresAt, err = sessionMessageAuthority(tx, sessionHash, userID, deviceID)
	} else {
		err = tx.QueryRow(`SELECT role FROM users WHERE user_id = ? AND disabled = 0`, userID).Scan(&currentRole)
		if errors.Is(err, sql.ErrNoRows) {
			return 0, ErrChannelAccessDenied
		}
	}
	if err != nil {
		return 0, err
	}
	if currentRole != role {
		return 0, ErrChannelAccessDenied
	}
	allowed, err := channelAccessAllowed(tx, channelID, userID, currentRole)
	if err != nil {
		return 0, err
	}
	if !allowed {
		return 0, ErrChannelAccessDenied
	}
	// Sequences are global, but a channel cursor can only advance through
	// that channel's retained history. Preserve an already committed cursor
	// when expiration has removed its message; a stale request cannot
	// advance it beyond the current channel maximum.
	var channelMax, previousSeq int64
	err = tx.QueryRow(`
		SELECT COALESCE((SELECT MAX(seq) FROM messages WHERE channel_id = ?), 0),
		       COALESCE((SELECT up_to_seq FROM channel_reads WHERE channel_id = ? AND user_id = ?), 0)`,
		channelID, channelID, userID).Scan(&channelMax, &previousSeq)
	if err != nil {
		return 0, err
	}
	if upToSeq > channelMax && upToSeq > previousSeq {
		return 0, ErrReadCursorOutOfRange
	}
	var committedSeq int64
	err = tx.QueryRow(
		`INSERT INTO channel_reads (channel_id, user_id, up_to_seq, updated_at)
		 VALUES (?, ?, ?, ?)
		 ON CONFLICT(channel_id, user_id) DO UPDATE SET
		   up_to_seq = CASE WHEN excluded.up_to_seq > channel_reads.up_to_seq THEN excluded.up_to_seq ELSE channel_reads.up_to_seq END,
		   updated_at = excluded.updated_at
		 RETURNING up_to_seq`,
		channelID, userID, upToSeq, time.Now().Unix(),
	).Scan(&committedSeq)
	if err != nil {
		return 0, err
	}
	if sessionHash != "" && expiresAt <= time.Now().Unix() {
		return 0, ErrSessionAuthorityDenied
	}
	if keyExpiry != nil && *keyExpiry <= time.Now().Unix() {
		return 0, ErrMCPAuthorityDenied
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return committedSeq, nil
}

func (s *Store) ListChannelReads(channelID string) (map[string]int64, error) {
	return listChannelReadsWith(s.DB, channelID)
}

func listChannelReadsWith(queryer messageQueryExecutor, channelID string) (map[string]int64, error) {
	rows, err := queryer.Query(`SELECT user_id, up_to_seq FROM channel_reads WHERE channel_id = ?`, channelID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]int64)
	for rows.Next() {
		var uid string
		var seq int64
		if err := rows.Scan(&uid, &seq); err != nil {
			return nil, err
		}
		out[uid] = seq
	}
	return out, rows.Err()
}

func (s *Store) DeletePushTokenByFCM(fcmToken string) error {
	if fcmToken == "" {
		return nil
	}
	_, err := s.DB.Exec(`DELETE FROM push_tokens WHERE fcm_token = ?`, fcmToken)
	return err
}

type WhiteboardElement struct {
	ID        string `json:"id"`
	BoardID   string `json:"board_id"`
	Kind      string `json:"kind"`
	DataJSON  string `json:"data_json"`
	UpdatedBy string `json:"updated_by"`
	UpdatedAt int64  `json:"updated_at"`
}

func (s *Store) ListWhiteboardBoards() ([]string, error) {
	rows, err := s.DB.Query(`SELECT DISTINCT board_id FROM whiteboard_elements ORDER BY board_id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	seen := map[string]bool{"default": true}
	out := []string{"default"}
	for rows.Next() {
		var b string
		if err := rows.Scan(&b); err == nil && b != "" && !seen[b] {
			seen[b] = true
			out = append(out, b)
		}
	}
	return out, rows.Err()
}

func (s *Store) ListWhiteboardElements(boardID string) ([]WhiteboardElement, error) {
	if boardID == "" {
		boardID = "default"
	}
	rows, err := s.DB.Query(`SELECT id, board_id, kind, data_json, updated_by, updated_at FROM whiteboard_elements WHERE board_id = ? ORDER BY updated_at ASC`, boardID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]WhiteboardElement, 0)
	for rows.Next() {
		var el WhiteboardElement
		if err := rows.Scan(&el.ID, &el.BoardID, &el.Kind, &el.DataJSON, &el.UpdatedBy, &el.UpdatedAt); err == nil {
			out = append(out, el)
		}
	}
	return out, rows.Err()
}

func (s *Store) UpsertWhiteboardElement(el WhiteboardElement) error {
	if el.BoardID == "" {
		el.BoardID = "default"
	}
	_, err := s.DB.Exec(
		`INSERT INTO whiteboard_elements (id, board_id, kind, data_json, updated_by, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?)
		 ON CONFLICT(id) DO UPDATE SET board_id = excluded.board_id, kind = excluded.kind, data_json = excluded.data_json, updated_by = excluded.updated_by, updated_at = excluded.updated_at`,
		el.ID, el.BoardID, el.Kind, el.DataJSON, el.UpdatedBy, el.UpdatedAt,
	)
	return err
}

func (s *Store) DeleteWhiteboardElement(id string) error {
	_, err := s.DB.Exec(`DELETE FROM whiteboard_elements WHERE id = ?`, id)
	return err
}

func (s *Store) ClearWhiteboard(boardID string) error {
	if boardID == "" {
		boardID = "default"
	}
	_, err := s.DB.Exec(`DELETE FROM whiteboard_elements WHERE board_id = ?`, boardID)
	return err
}

type KanbanTask struct {
	TaskID      string `json:"task_id"`
	Title       string `json:"title"`
	Description string `json:"description"`
	ColumnID    string `json:"column_id"`
	Priority    string `json:"priority"`
	AssigneeID  string `json:"assignee_id"`
	Position    int    `json:"position"`
	CreatedBy   string `json:"created_by"`
	UpdatedBy   string `json:"updated_by,omitempty"`
	CreatedAt   int64  `json:"created_at"`
	UpdatedAt   int64  `json:"updated_at"`
}

func (s *Store) ListKanbanTasks() ([]KanbanTask, error) {
	rows, err := s.DB.Query(`SELECT task_id, title, description, column_id, priority, assignee_id, position, created_by, updated_by, created_at, updated_at FROM kanban_tasks ORDER BY position ASC, created_at ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]KanbanTask, 0)
	for rows.Next() {
		var t KanbanTask
		if err := rows.Scan(&t.TaskID, &t.Title, &t.Description, &t.ColumnID, &t.Priority, &t.AssigneeID, &t.Position, &t.CreatedBy, &t.UpdatedBy, &t.CreatedAt, &t.UpdatedAt); err == nil {
			out = append(out, t)
		}
	}
	return out, rows.Err()
}

func (s *Store) CreateKanbanTask(t KanbanTask) error {
	updatedBy := t.UpdatedBy
	if updatedBy == "" {
		updatedBy = t.CreatedBy
	}
	_, err := s.DB.Exec(
		`INSERT INTO kanban_tasks (task_id, title, description, column_id, priority, assignee_id, position, created_by, updated_by, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		t.TaskID, t.Title, t.Description, t.ColumnID, t.Priority, t.AssigneeID, t.Position, t.CreatedBy, updatedBy, t.CreatedAt, t.UpdatedAt,
	)
	return err
}

func (s *Store) GetKanbanTask(id string) (KanbanTask, error) {
	var t KanbanTask
	err := s.DB.QueryRow(
		`SELECT task_id, title, description, column_id, priority, assignee_id, position, created_by, updated_by, created_at, updated_at FROM kanban_tasks WHERE task_id = ?`,
		id,
	).Scan(&t.TaskID, &t.Title, &t.Description, &t.ColumnID, &t.Priority, &t.AssigneeID, &t.Position, &t.CreatedBy, &t.UpdatedBy, &t.CreatedAt, &t.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return t, ErrNotFound
	}
	return t, err
}

func (s *Store) UpdateKanbanTask(t KanbanTask) error {
	res, err := s.DB.Exec(
		`UPDATE kanban_tasks SET title = ?, description = ?, column_id = ?, priority = ?, assignee_id = ?, position = ?, updated_by = ?, updated_at = ? WHERE task_id = ?`,
		t.Title, t.Description, t.ColumnID, t.Priority, t.AssigneeID, t.Position, t.UpdatedBy, t.UpdatedAt, t.TaskID,
	)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) DeleteKanbanTask(id string) error {
	res, err := s.DB.Exec(`DELETE FROM kanban_tasks WHERE task_id = ?`, id)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}
