package store

import (
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"
)

// CreateUserByAdmin creates a Zero-Knowledge v2 user account and its initial device
// atomically under the human user cap.
func (s *Store) CreateUserByAdmin(maxUsers int, u User, d Device, initialRoomKey *RoomKey) error {
	if u.BundleVersion != 2 || u.SyncKey != "" {
		return ErrConflict
	}
	if u.Role != "admin" && u.Role != "member" {
		return ErrConflict
	}
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var active int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM users WHERE disabled = 0 AND is_bot = 0`).Scan(&active); err != nil {
		return err
	}
	if maxUsers <= 0 || active >= maxUsers {
		return ErrUserLimitReached
	}
	if err := insertUserAndDevice(tx, u, d, initialRoomKey); err != nil {
		return err
	}
	return tx.Commit()
}

// EnableUser re-enables a previously disabled human user account.
func (s *Store) EnableUser(userID string) error {
	res, err := s.DB.Exec(`UPDATE users SET disabled = 0 WHERE user_id = ? AND is_bot = 0`, userID)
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

// UpdateUserRole updates a human user's role while preventing demotion of the last active admin.
func (s *Store) UpdateUserRole(userID, role string) error {
	if role != "admin" && role != "member" {
		return ErrConflict
	}
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := updateUserRoleTx(tx, userID, role); err != nil {
		return err
	}
	return tx.Commit()
}

func updateUserRoleTx(tx *sql.Tx, userID, role string) error {
	var curRole string
	var disabled, isBot int
	if err := tx.QueryRow(`SELECT role, disabled, is_bot FROM users WHERE user_id = ?`, userID).Scan(&curRole, &disabled, &isBot); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		return err
	}
	if isBot != 0 {
		return ErrConflict
	}
	if curRole == "admin" && role != "admin" && disabled == 0 {
		var otherAdmins int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM users WHERE role = 'admin' AND is_bot = 0 AND disabled = 0 AND user_id != ?`, userID).Scan(&otherAdmins); err != nil {
			return err
		}
		if otherAdmins == 0 {
			return ErrLastAdmin
		}
	}
	if _, err := tx.Exec(`UPDATE users SET role = ? WHERE user_id = ?`, role, userID); err != nil {
		return err
	}
	return nil
}

// ValidateActiveAssignee returns true if assigneeID is empty or references an active user.
func (s *Store) ValidateActiveAssignee(assigneeID string) (bool, error) {
	if assigneeID == "" {
		return true, nil
	}
	var exists int
	err := s.DB.QueryRow(`SELECT 1 FROM users WHERE user_id = ? AND disabled = 0`, assigneeID).Scan(&exists)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

// CreateChannelWithACL creates a channel and validates allowed_users atomically.
func (s *Store) CreateChannelWithACL(c Channel) error {
	if len(c.AllowedUsers) > 256 {
		return ErrInvalidChannelAccessList
	}
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	seen := make(map[string]struct{}, len(c.AllowedUsers))
	validated := make([]string, 0, len(c.AllowedUsers))
	for _, userID := range c.AllowedUsers {
		if userID == "" {
			return ErrInvalidChannelAccessList
		}
		if _, dup := seen[userID]; dup {
			continue
		}
		var exists int
		if err := tx.QueryRow(`SELECT 1 FROM users WHERE user_id = ?`, userID).Scan(&exists); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return ErrNotFound
			}
			return err
		}
		seen[userID] = struct{}{}
		validated = append(validated, userID)
	}
	b, err := json.Marshal(validated)
	if err != nil {
		return err
	}
	kind := normalizeChannelKind(c.Kind)
	maxP := normalizeMaxParticipants(kind, c.MaxParticipants)
	if _, err := tx.Exec(
		`INSERT INTO channels (channel_id, name, kind, max_participants, dm_peer_key, created_by, created_at, allowed_users) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		c.ChannelID, c.Name, kind, maxP, c.DMPeerKey, c.CreatedBy, c.CreatedAt, string(b),
	); err != nil {
		return err
	}
	return tx.Commit()
}

// GetChannel returns channel metadata by channel_id.
func (s *Store) GetChannel(channelID string) (Channel, error) {
	return getChannelWith(s.DB, channelID)
}

func getChannelWith(queryer messageQueryExecutor, channelID string) (Channel, error) {
	var c Channel
	var rawAllowed string
	err := queryer.QueryRow(
		`SELECT channel_id, name, COALESCE(kind, 'text'), COALESCE(max_participants, 10), COALESCE(dm_peer_key, ''), created_by, created_at, allowed_users FROM channels WHERE channel_id = ?`,
		channelID,
	).Scan(&c.ChannelID, &c.Name, &c.Kind, &c.MaxParticipants, &c.DMPeerKey, &c.CreatedBy, &c.CreatedAt, &rawAllowed)
	if errors.Is(err, sql.ErrNoRows) {
		return c, ErrNotFound
	}
	if err != nil {
		return c, err
	}
	c.Kind = normalizeChannelKind(c.Kind)
	c.MaxParticipants = normalizeMaxParticipants(c.Kind, c.MaxParticipants)
	c.AllowedUsers, err = decodeChannelAllowedUsers(rawAllowed)
	return c, err
}

// GetChannelByNameOrID resolves a channel by exact channel_id first, then by case-insensitive name (ignoring optional leading '#').
func (s *Store) GetChannelByNameOrID(ref string) (Channel, error) {
	trimmed := strings.TrimSpace(ref)
	if trimmed == "" {
		return s.GetChannel("general")
	}
	if ch, err := s.GetChannel(trimmed); err == nil {
		return ch, nil
	}
	cleanName := strings.TrimSpace(strings.TrimPrefix(trimmed, "#"))
	if cleanName == "" {
		return Channel{}, ErrNotFound
	}
	if ch, err := s.GetChannel(cleanName); err == nil {
		return ch, nil
	}
	rows, err := s.DB.Query(`SELECT channel_id, name, COALESCE(kind, 'text'), COALESCE(max_participants, 10), COALESCE(dm_peer_key, ''), created_by, created_at, allowed_users FROM channels`)
	if err != nil {
		return Channel{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var c Channel
		var rawAllowed string
		if err := rows.Scan(&c.ChannelID, &c.Name, &c.Kind, &c.MaxParticipants, &c.DMPeerKey, &c.CreatedBy, &c.CreatedAt, &rawAllowed); err != nil {
			return Channel{}, err
		}
		if strings.EqualFold(strings.TrimSpace(c.Name), cleanName) {
			c.Kind = normalizeChannelKind(c.Kind)
			c.MaxParticipants = normalizeMaxParticipants(c.Kind, c.MaxParticipants)
			c.AllowedUsers, err = decodeChannelAllowedUsers(rawAllowed)
			return c, err
		}
	}
	if err := rows.Err(); err != nil {
		return Channel{}, err
	}
	return Channel{}, ErrNotFound
}

// GetUserByUsernameOrID resolves a user by exact user_id first, then by case-insensitive username (ignoring optional leading '@').
func (s *Store) GetUserByUsernameOrID(ref string) (User, error) {
	trimmed := strings.TrimSpace(ref)
	if trimmed == "" {
		return User{}, ErrNotFound
	}
	if u, err := s.GetUserByID(trimmed); err == nil {
		return u, nil
	}
	clean := strings.TrimSpace(strings.TrimPrefix(trimmed, "@"))
	if clean == "" {
		return User{}, ErrNotFound
	}
	if u, err := s.GetUserByUsername(clean); err == nil {
		return u, nil
	}
	users, err := s.ListActiveUsers()
	if err != nil {
		return User{}, err
	}
	for _, u := range users {
		if strings.EqualFold(u.Username, clean) || strings.EqualFold(u.DisplayName, clean) {
			return u, nil
		}
	}
	return User{}, ErrNotFound
}

// MCPAPIKey represents a scoped key for authenticating MCP calls without exposing key_hash in JSON.
type MCPAPIKey struct {
	KeyID           string   `json:"key_id"`
	Name            string   `json:"name"`
	KeyPrefix       string   `json:"key_prefix"`
	KeyHash         string   `json:"-"`
	OwnerUserID     string   `json:"owner_user_id"`
	BotID           string   `json:"bot_id,omitempty"`
	Scopes          []string `json:"scopes"`
	AllowedChannels []string `json:"allowed_channels"`
	E2EEPubkey      []byte   `json:"-"`
	E2EEPubkeyB64   string   `json:"e2ee_pubkey,omitempty"`
	CreatedBy       string   `json:"created_by"`
	CreatedAt       int64    `json:"created_at"`
	ExpiresAt       *int64   `json:"expires_at,omitempty"`
	LastUsedAt      *int64   `json:"last_used_at,omitempty"`
	RevokedAt       *int64   `json:"revoked_at,omitempty"`
}

func encodeStringSliceJSON(items []string) (string, error) {
	if items == nil {
		items = []string{}
	}
	b, err := json.Marshal(items)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func decodeStringSliceJSON(raw string) ([]string, error) {
	if strings.TrimSpace(raw) == "" {
		return []string{}, nil
	}
	var out []string
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return nil, err
	}
	if out == nil {
		out = []string{}
	}
	return out, nil
}

func insertMCPAPIKeyWith(tx messageQueryExecutor, k MCPAPIKey) error {
	scopesJSON, err := encodeStringSliceJSON(k.Scopes)
	if err != nil {
		return err
	}
	chansJSON, err := encodeStringSliceJSON(k.AllowedChannels)
	if err != nil {
		return err
	}
	var e2eePub any
	if len(k.E2EEPubkey) > 0 {
		e2eePub = k.E2EEPubkey
	}
	_, err = tx.Exec(
		`INSERT INTO mcp_api_keys (key_id, name, key_prefix, key_hash, owner_user_id, bot_id, scopes_json, allowed_channels_json, e2ee_pubkey, created_by, created_at, expires_at, last_used_at, revoked_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		k.KeyID, k.Name, k.KeyPrefix, k.KeyHash, k.OwnerUserID, k.BotID, scopesJSON, chansJSON, e2eePub, k.CreatedBy, k.CreatedAt, k.ExpiresAt, k.LastUsedAt, k.RevokedAt,
	)
	return err
}

func (s *Store) CreateMCPAPIKey(k MCPAPIKey) error {
	return insertMCPAPIKeyWith(s.DB, k)
}

func scanMCPAPIKey(row interface{ Scan(...any) error }) (MCPAPIKey, error) {
	var k MCPAPIKey
	var scopesJSON, chansJSON string
	var e2eePub []byte
	var exp, lastUsed, revoked sql.NullInt64
	if err := row.Scan(
		&k.KeyID, &k.Name, &k.KeyPrefix, &k.KeyHash, &k.OwnerUserID, &k.BotID,
		&scopesJSON, &chansJSON, &e2eePub, &k.CreatedBy, &k.CreatedAt, &exp, &lastUsed, &revoked,
	); err != nil {
		return k, err
	}
	var err error
	k.Scopes, err = decodeStringSliceJSON(scopesJSON)
	if err != nil {
		return k, err
	}
	k.AllowedChannels, err = decodeStringSliceJSON(chansJSON)
	if err != nil {
		return k, err
	}
	if len(e2eePub) > 0 {
		k.E2EEPubkey = e2eePub
		k.E2EEPubkeyB64 = base64.RawURLEncoding.EncodeToString(e2eePub)
	}
	if exp.Valid {
		v := exp.Int64
		k.ExpiresAt = &v
	}
	if lastUsed.Valid {
		v := lastUsed.Int64
		k.LastUsedAt = &v
	}
	if revoked.Valid {
		v := revoked.Int64
		k.RevokedAt = &v
	}
	return k, nil
}

func (s *Store) GetMCPAPIKeyByHash(hash string) (MCPAPIKey, error) {
	k, err := scanMCPAPIKey(s.DB.QueryRow(
		`SELECT key_id, name, key_prefix, key_hash, owner_user_id, bot_id, scopes_json, allowed_channels_json, e2ee_pubkey, created_by, created_at, expires_at, last_used_at, revoked_at
		 FROM mcp_api_keys WHERE key_hash = ?`, hash,
	))
	if errors.Is(err, sql.ErrNoRows) {
		return k, ErrNotFound
	}
	return k, err
}

func (s *Store) GetMCPAPIKeyByID(keyID string) (MCPAPIKey, error) {
	k, err := scanMCPAPIKey(s.DB.QueryRow(
		`SELECT key_id, name, key_prefix, key_hash, owner_user_id, bot_id, scopes_json, allowed_channels_json, e2ee_pubkey, created_by, created_at, expires_at, last_used_at, revoked_at
		 FROM mcp_api_keys WHERE key_id = ?`, keyID,
	))
	if errors.Is(err, sql.ErrNoRows) {
		return k, ErrNotFound
	}
	return k, err
}

// MCPWebSocketGrants returns current credential and bot grants from one
// SQLite snapshot, bound to the identity and credential used at issuance.
// The caller must intersect these with the issued grants.
func (s *Store) MCPWebSocketGrants(keyID, keyHash, botID, userID, deviceID, role string) (MCPAPIKey, *Bot, error) {
	if keyID == "" || keyHash == "" {
		return MCPAPIKey{}, nil, ErrMCPAuthorityDenied
	}
	tx, err := s.DB.Begin()
	if err != nil {
		return MCPAPIKey{}, nil, err
	}
	defer func() { _ = tx.Rollback() }()
	k, err := scanMCPAPIKey(tx.QueryRow(
		`SELECT key_id, name, key_prefix, key_hash, owner_user_id, bot_id, scopes_json, allowed_channels_json, e2ee_pubkey, created_by, created_at, expires_at, last_used_at, revoked_at
		 FROM mcp_api_keys WHERE key_id = ? AND key_hash = ?`, keyID, keyHash))
	if errors.Is(err, sql.ErrNoRows) {
		return MCPAPIKey{}, nil, ErrMCPAuthorityDenied
	}
	if err != nil {
		return MCPAPIKey{}, nil, err
	}
	if k.OwnerUserID != userID || k.BotID != botID || k.RevokedAt != nil || (k.ExpiresAt != nil && *k.ExpiresAt <= time.Now().Unix()) {
		return MCPAPIKey{}, nil, ErrMCPAuthorityDenied
	}
	var currentRole string
	var isBot int
	err = tx.QueryRow(`SELECT role, is_bot FROM users WHERE user_id = ? AND disabled = 0`, userID).Scan(&currentRole, &isBot)
	if errors.Is(err, sql.ErrNoRows) {
		return MCPAPIKey{}, nil, ErrMCPAuthorityDenied
	}
	if err != nil {
		return MCPAPIKey{}, nil, err
	}
	if currentRole != role {
		return MCPAPIKey{}, nil, ErrMCPAuthorityDenied
	}
	var bot *Bot
	if botID == "" {
		if deviceID != "mcp-"+keyID {
			return MCPAPIKey{}, nil, ErrMCPAuthorityDenied
		}
	} else {
		b, err := getBotWith(tx, botID)
		if errors.Is(err, ErrNotFound) {
			return MCPAPIKey{}, nil, ErrMCPAuthorityDenied
		}
		if err != nil {
			return MCPAPIKey{}, nil, err
		}
		if !b.Enabled || b.UserID != userID || role != "bot" || isBot == 0 || deviceID != "bot-"+botID {
			return MCPAPIKey{}, nil, ErrMCPAuthorityDenied
		}
		var active int
		err = tx.QueryRow(`SELECT 1 FROM devices WHERE device_id = ? AND user_id = ? AND revoked = 0`, deviceID, userID).Scan(&active)
		if errors.Is(err, sql.ErrNoRows) {
			return MCPAPIKey{}, nil, ErrMCPAuthorityDenied
		}
		if err != nil {
			return MCPAPIKey{}, nil, err
		}
		bot = &b
	}
	if k.ExpiresAt != nil && *k.ExpiresAt <= time.Now().Unix() {
		return MCPAPIKey{}, nil, ErrMCPAuthorityDenied
	}
	if err := tx.Commit(); err != nil {
		return MCPAPIKey{}, nil, err
	}
	return k, bot, nil
}

func (s *Store) ListMCPAPIKeys(ownerUserID string, includeAll bool) ([]MCPAPIKey, error) {
	var rows *sql.Rows
	var err error
	if includeAll {
		rows, err = s.DB.Query(
			`SELECT key_id, name, key_prefix, key_hash, owner_user_id, bot_id, scopes_json, allowed_channels_json, e2ee_pubkey, created_by, created_at, expires_at, last_used_at, revoked_at
			 FROM mcp_api_keys ORDER BY created_at DESC`,
		)
	} else {
		rows, err = s.DB.Query(
			`SELECT key_id, name, key_prefix, key_hash, owner_user_id, bot_id, scopes_json, allowed_channels_json, e2ee_pubkey, created_by, created_at, expires_at, last_used_at, revoked_at
			 FROM mcp_api_keys WHERE owner_user_id = ? ORDER BY created_at DESC`, ownerUserID,
		)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]MCPAPIKey, 0)
	for rows.Next() {
		k, err := scanMCPAPIKey(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	return out, rows.Err()
}

// ListActiveE2EEMCPKeys returns active non-revoked, non-expired MCP keys that have a 32-byte E2EE pubkey.
func (s *Store) ListActiveE2EEMCPKeys(now int64) ([]MCPAPIKey, error) {
	rows, err := s.DB.Query(
		`SELECT key_id, name, key_prefix, key_hash, owner_user_id, bot_id, scopes_json, allowed_channels_json, e2ee_pubkey, created_by, created_at, expires_at, last_used_at, revoked_at
		 FROM mcp_api_keys
		 WHERE revoked_at IS NULL
		   AND (expires_at IS NULL OR expires_at > ?)
		   AND e2ee_pubkey IS NOT NULL
		   AND length(e2ee_pubkey) = 32
		 ORDER BY created_at DESC`, now,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]MCPAPIKey, 0)
	for rows.Next() {
		k, err := scanMCPAPIKey(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	return out, rows.Err()
}

func (s *Store) SaveMCPKeyRoomKeys(keyID string, keys []RoomKey) error {
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var revoked sql.NullInt64
	var e2eePub []byte
	if err := tx.QueryRow(`SELECT revoked_at, e2ee_pubkey FROM mcp_api_keys WHERE key_id = ?`, keyID).Scan(&revoked, &e2eePub); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		return err
	}
	if revoked.Valid {
		return ErrConflict
	}
	if len(e2eePub) != 32 {
		return ErrConflict
	}
	for _, rk := range keys {
		if _, err := tx.Exec(
			`INSERT INTO mcp_key_room_keys (key_id, epoch, encrypted_room_key, granted_by, created_at)
			 VALUES (?, ?, ?, ?, ?)
			 ON CONFLICT(key_id, epoch) DO NOTHING`,
			keyID, rk.Epoch, rk.EncryptedRoomKey, rk.GrantedBy, rk.CreatedAt,
		); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) GetMCPKeyRoomKeys(keyID string) ([]RoomKey, error) {
	return getMCPKeyRoomKeysWith(s.DB, keyID)
}

func getMCPKeyRoomKeysWith(q messageQueryExecutor, keyID string) ([]RoomKey, error) {
	rows, err := q.Query(
		`SELECT epoch, encrypted_room_key, granted_by, created_at
		 FROM mcp_key_room_keys WHERE key_id = ? ORDER BY epoch ASC`, keyID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]RoomKey, 0)
	for rows.Next() {
		var rk RoomKey
		if err := rows.Scan(&rk.Epoch, &rk.EncryptedRoomKey, &rk.GrantedBy, &rk.CreatedAt); err != nil {
			return nil, err
		}
		rk.UserID = keyID
		out = append(out, rk)
	}
	return out, rows.Err()
}

// LoadMCPRoomKeys checks current credential and recipient authority in the
// same snapshot as the sealed grants. Legacy room epochs are instance-wide,
// not channel-indexed; this method does not establish per-channel crypto isolation.
// Identity inspection is allowed without chat:read, but receives no key metadata.
func (s *Store) LoadMCPRoomKeys(userID, role string, a MCPMessageAuthority, admittedRead, requireRead bool) ([]RoomKey, string, bool, error) {
	if a.KeyID == "" || a.KeyHash == "" {
		return nil, "none", false, ErrMCPAuthorityDenied
	}
	tx, err := s.DB.Begin()
	if err != nil {
		return nil, "none", false, err
	}
	defer func() { _ = tx.Rollback() }()
	k, err := scanMCPAPIKey(tx.QueryRow(
		`SELECT key_id, name, key_prefix, key_hash, owner_user_id, bot_id, scopes_json, allowed_channels_json, e2ee_pubkey, created_by, created_at, expires_at, last_used_at, revoked_at
		 FROM mcp_api_keys WHERE key_id = ? AND key_hash = ?`, a.KeyID, a.KeyHash))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, "none", false, ErrMCPAuthorityDenied
	}
	if err != nil {
		return nil, "none", false, err
	}
	if k.OwnerUserID != userID || k.BotID != a.BotID || k.RevokedAt != nil || (k.ExpiresAt != nil && *k.ExpiresAt <= time.Now().Unix()) {
		return nil, "none", false, ErrMCPAuthorityDenied
	}
	var currentRole string
	var isBot int
	var identityPubkey []byte
	err = tx.QueryRow(`SELECT role, is_bot, identity_pubkey FROM users WHERE user_id = ? AND disabled = 0`, userID).Scan(&currentRole, &isBot, &identityPubkey)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, "none", false, ErrMCPAuthorityDenied
	}
	if err != nil {
		return nil, "none", false, err
	}
	if currentRole != role {
		return nil, "none", false, ErrMCPAuthorityDenied
	}
	canRead := admittedRead && slices.Contains(k.Scopes, "chat:read")
	var bot Bot
	if a.BotID != "" {
		bot, err = getBotWith(tx, a.BotID)
		if errors.Is(err, ErrNotFound) {
			return nil, "none", false, ErrMCPAuthorityDenied
		}
		if err != nil {
			return nil, "none", false, err
		}
		if !bot.Enabled || bot.UserID != userID || role != "bot" || isBot == 0 {
			return nil, "none", false, ErrMCPAuthorityDenied
		}
		var active int
		err = tx.QueryRow(`SELECT 1 FROM devices WHERE device_id = ? AND user_id = ? AND revoked = 0`, "bot-"+a.BotID, userID).Scan(&active)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, "none", false, ErrMCPAuthorityDenied
		}
		if err != nil {
			return nil, "none", false, err
		}
		canRead = canRead && slices.Contains(bot.Scopes, "chat:read")
	}
	if requireRead && !canRead {
		return nil, "none", false, ErrMCPAuthorityDenied
	}
	var keys []RoomKey
	keyScope, provisioned := "none", false
	if canRead {
		switch {
		case a.BotID != "":
			if bot.HasClientE2EEKey && len(bot.IdentityPubkey) == 32 {
				keys, err = getRoomKeysForUserWith(tx, userID)
				if len(keys) > 0 {
					keyScope, provisioned = "user", true
				}
			}
		case len(k.E2EEPubkey) == 32:
			// A dedicated key never falls back to the owner's envelopes.
			keys, err = getMCPKeyRoomKeysWith(tx, k.KeyID)
			keyScope, provisioned = "mcp_key", true
		case len(k.E2EEPubkey) == 0 && isBot == 0 && len(identityPubkey) == 32:
			keys, err = getRoomKeysForUserWith(tx, userID)
			if len(keys) > 0 {
				keyScope = "user"
			}
		case len(k.E2EEPubkey) != 0:
			return nil, "none", false, ErrMCPAuthorityDenied
		}
		if err != nil {
			return nil, "none", false, err
		}
	}
	if k.ExpiresAt != nil && *k.ExpiresAt <= time.Now().Unix() {
		return nil, "none", false, ErrMCPAuthorityDenied
	}
	if err := tx.Commit(); err != nil {
		return nil, "none", false, err
	}
	return keys, keyScope, provisioned, nil
}

func (s *Store) RevokeMCPAPIKey(keyID string, now int64) error {
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	res, err := tx.Exec(
		`UPDATE mcp_api_keys SET revoked_at = COALESCE(revoked_at, ?) WHERE key_id = ?`,
		now, keyID,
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
	if _, err := tx.Exec(`DELETE FROM mcp_key_room_keys WHERE key_id = ?`, keyID); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) TouchMCPAPIKey(keyID string, now int64) error {
	_, err := s.DB.Exec(`UPDATE mcp_api_keys SET last_used_at = ? WHERE key_id = ?`, now, keyID)
	return err
}

// Bot represents a platform chatbot backed by a dedicated bot user and scoped API keys.
type Bot struct {
	BotID            string   `json:"bot_id"`
	UserID           string   `json:"user_id"`
	OwnerUserID      string   `json:"owner_user_id"`
	Username         string   `json:"username"`
	DisplayName      string   `json:"display_name"`
	Description      string   `json:"description"`
	AvatarColor      string   `json:"avatar_color"`
	IdentityPubkey   []byte   `json:"-"`
	HasClientE2EEKey bool     `json:"has_client_e2ee_key"`
	Enabled          bool     `json:"enabled"`
	AllowedChannels  []string `json:"allowed_channels"`
	Scopes           []string `json:"scopes"`
	CreatedAt        int64    `json:"created_at"`
	UpdatedAt        int64    `json:"updated_at"`
}

// BotPatch holds optional updates for UpdateBot.
type BotPatch struct {
	DisplayName     *string
	Description     *string
	AvatarColor     *string
	Enabled         *bool
	AllowedChannels *[]string
	Scopes          *[]string
	IdentityPubkey  *[]byte
}

func validateChannelsExistTx(tx *sql.Tx, channelIDs []string) ([]string, error) {
	if len(channelIDs) > 256 {
		return nil, ErrInvalidChannelAccessList
	}
	seen := make(map[string]struct{}, len(channelIDs))
	out := make([]string, 0, len(channelIDs))
	for _, chID := range channelIDs {
		chID = strings.TrimSpace(chID)
		if chID == "" {
			return nil, ErrInvalidChannelAccessList
		}
		if _, dup := seen[chID]; dup {
			continue
		}
		var exists int
		if err := tx.QueryRow(`SELECT 1 FROM channels WHERE channel_id = ?`, chID).Scan(&exists); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return nil, ErrNotFound
			}
			return nil, err
		}
		seen[chID] = struct{}{}
		out = append(out, chID)
	}
	return out, nil
}

// BotCount returns the number of registered chatbots.
func (s *Store) BotCount() (int, error) {
	var n int
	err := s.DB.QueryRow(`SELECT COUNT(*) FROM bots`).Scan(&n)
	return n, err
}

// CreateBotAtomic creates the bot's user account, virtual device, bot metadata, and initial API key atomically.
func (s *Store) CreateBotAtomic(maxBots int, u User, d Device, b Bot, initialKey MCPAPIKey) error {
	if !u.IsBot || u.Role != "bot" {
		return ErrConflict
	}
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var count int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM bots`).Scan(&count); err != nil {
		return err
	}
	if maxBots <= 0 || count >= maxBots {
		return ErrBotLimitReached
	}
	validatedChannels, err := validateChannelsExistTx(tx, b.AllowedChannels)
	if err != nil {
		return err
	}
	b.AllowedChannels = validatedChannels

	if err := insertUserAndDevice(tx, u, d, nil); err != nil {
		return err
	}
	chansJSON, err := encodeStringSliceJSON(b.AllowedChannels)
	if err != nil {
		return err
	}
	scopesJSON, err := encodeStringSliceJSON(b.Scopes)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(
		`INSERT INTO bots (bot_id, user_id, owner_user_id, description, enabled, has_client_e2ee_key, allowed_channels_json, scopes_json, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		b.BotID, b.UserID, b.OwnerUserID, b.Description, boolToInt(b.Enabled), boolToInt(b.HasClientE2EEKey), chansJSON, scopesJSON, b.CreatedAt, b.UpdatedAt,
	); err != nil {
		return err
	}
	if err := insertMCPAPIKeyWith(tx, initialKey); err != nil {
		return err
	}
	return tx.Commit()
}

func scanBot(row interface{ Scan(...any) error }) (Bot, error) {
	var b Bot
	var enabled, hasClientKey int
	var chansJSON, scopesJSON string
	if err := row.Scan(
		&b.BotID, &b.UserID, &b.OwnerUserID, &b.Username, &b.DisplayName,
		&b.Description, &b.AvatarColor, &b.IdentityPubkey, &enabled, &hasClientKey,
		&chansJSON, &scopesJSON, &b.CreatedAt, &b.UpdatedAt,
	); err != nil {
		return b, err
	}
	b.Enabled = enabled != 0
	b.HasClientE2EEKey = hasClientKey != 0
	var err error
	b.AllowedChannels, err = decodeStringSliceJSON(chansJSON)
	if err != nil {
		return b, err
	}
	b.Scopes, err = decodeStringSliceJSON(scopesJSON)
	if err != nil {
		return b, err
	}
	return b, nil
}

func getBotWith(q messageQueryExecutor, botID string) (Bot, error) {
	b, err := scanBot(q.QueryRow(
		`SELECT b.bot_id, b.user_id, b.owner_user_id, u.username, u.display_name, b.description, u.avatar_color, u.identity_pubkey, b.enabled, b.has_client_e2ee_key, b.allowed_channels_json, b.scopes_json, b.created_at, b.updated_at
		 FROM bots b
		 JOIN users u ON u.user_id = b.user_id
		 WHERE b.bot_id = ?`, botID,
	))
	if errors.Is(err, sql.ErrNoRows) {
		return b, ErrNotFound
	}
	return b, err
}

func (s *Store) GetBot(botID string) (Bot, error) {
	return getBotWith(s.DB, botID)
}

func (s *Store) ListBots() ([]Bot, error) {
	rows, err := s.DB.Query(
		`SELECT b.bot_id, b.user_id, b.owner_user_id, u.username, u.display_name, b.description, u.avatar_color, u.identity_pubkey, b.enabled, b.has_client_e2ee_key, b.allowed_channels_json, b.scopes_json, b.created_at, b.updated_at
		 FROM bots b
		 JOIN users u ON u.user_id = b.user_id
		 ORDER BY b.created_at ASC`,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]Bot, 0)
	for rows.Next() {
		b, err := scanBot(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

func (s *Store) UpdateBot(botID string, patch BotPatch, now int64) (Bot, error) {
	tx, err := s.DB.Begin()
	if err != nil {
		return Bot{}, err
	}
	defer func() { _ = tx.Rollback() }()

	cur, err := getBotWith(tx, botID)
	if err != nil {
		return Bot{}, err
	}
	if patch.DisplayName != nil {
		cur.DisplayName = *patch.DisplayName
	}
	if patch.Description != nil {
		cur.Description = *patch.Description
	}
	if patch.AvatarColor != nil {
		cur.AvatarColor = *patch.AvatarColor
	}
	if patch.Enabled != nil {
		cur.Enabled = *patch.Enabled
	}
	if patch.AllowedChannels != nil {
		validated, err := validateChannelsExistTx(tx, *patch.AllowedChannels)
		if err != nil {
			return Bot{}, err
		}
		cur.AllowedChannels = validated
	}
	if patch.Scopes != nil {
		cur.Scopes = *patch.Scopes
	}
	if patch.IdentityPubkey != nil {
		if string(cur.IdentityPubkey) != string(*patch.IdentityPubkey) {
			if _, err := tx.Exec(`DELETE FROM room_keys WHERE user_id = ?`, cur.UserID); err != nil {
				return Bot{}, err
			}
		}
		cur.IdentityPubkey = *patch.IdentityPubkey
		cur.HasClientE2EEKey = len(cur.IdentityPubkey) == 32
	}
	cur.UpdatedAt = now

	chansJSON, err := encodeStringSliceJSON(cur.AllowedChannels)
	if err != nil {
		return Bot{}, err
	}
	scopesJSON, err := encodeStringSliceJSON(cur.Scopes)
	if err != nil {
		return Bot{}, err
	}
	if _, err := tx.Exec(
		`UPDATE bots SET description = ?, enabled = ?, has_client_e2ee_key = ?, allowed_channels_json = ?, scopes_json = ?, updated_at = ? WHERE bot_id = ?`,
		cur.Description, boolToInt(cur.Enabled), boolToInt(cur.HasClientE2EEKey), chansJSON, scopesJSON, cur.UpdatedAt, botID,
	); err != nil {
		return Bot{}, err
	}
	idPub := cur.IdentityPubkey
	if idPub == nil {
		idPub = []byte{}
	}
	if _, err := tx.Exec(
		`UPDATE users SET display_name = ?, bio = ?, avatar_color = ?, identity_pubkey = ?, disabled = ? WHERE user_id = ?`,
		cur.DisplayName, cur.Description, cur.AvatarColor, idPub, boolToInt(!cur.Enabled), cur.UserID,
	); err != nil {
		return Bot{}, err
	}
	if err := tx.Commit(); err != nil {
		return Bot{}, err
	}
	return cur, nil
}

// RotateBotAPIKey revokes all active MCP keys for the bot and issues a fresh key atomically.
func (s *Store) RotateBotAPIKey(botID string, newKey MCPAPIKey, now int64) error {
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var botUserID string
	if err := tx.QueryRow(`SELECT user_id FROM bots WHERE bot_id = ?`, botID).Scan(&botUserID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		return err
	}
	newKey.BotID = botID
	newKey.OwnerUserID = botUserID
	if _, err := tx.Exec(`UPDATE mcp_api_keys SET revoked_at = ? WHERE bot_id = ? AND revoked_at IS NULL`, now, botID); err != nil {
		return err
	}
	if err := insertMCPAPIKeyWith(tx, newKey); err != nil {
		return err
	}
	return tx.Commit()
}

// DeleteBot removes the bot registration, revokes all of its API keys, and disables its backing bot user/device.
func (s *Store) DeleteBot(botID string, now int64) (string, error) {
	tx, err := s.DB.Begin()
	if err != nil {
		return "", err
	}
	defer func() { _ = tx.Rollback() }()

	var botUserID string
	if err := tx.QueryRow(`SELECT user_id FROM bots WHERE bot_id = ?`, botID).Scan(&botUserID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", ErrNotFound
		}
		return "", err
	}
	if _, err := tx.Exec(`UPDATE mcp_api_keys SET revoked_at = COALESCE(revoked_at, ?) WHERE bot_id = ?`, now, botID); err != nil {
		return "", err
	}
	if _, err := tx.Exec(`DELETE FROM bots WHERE bot_id = ?`, botID); err != nil {
		return "", err
	}
	if _, err := tx.Exec(`UPDATE users SET disabled = 1 WHERE user_id = ?`, botUserID); err != nil {
		return "", err
	}
	if _, err := tx.Exec(`UPDATE devices SET revoked = 1 WHERE user_id = ?`, botUserID); err != nil {
		return "", err
	}
	if _, err := tx.Exec(`DELETE FROM sessions WHERE user_id = ?`, botUserID); err != nil {
		return "", err
	}
	if _, err := tx.Exec(`DELETE FROM push_tokens WHERE user_id = ?`, botUserID); err != nil {
		return "", err
	}
	if err := tx.Commit(); err != nil {
		return "", err
	}
	return botUserID, nil
}

// mcpUserChatAuthority validates a personal key, its owner, scope, channel
// restriction and selected device under the caller's message transaction.
func mcpUserChatAuthority(tx *sql.Tx, userID, deviceID, channelID, role, keyID, keyHash, requiredScope string) (*int64, error) {
	k, err := scanMCPAPIKey(tx.QueryRow(
		`SELECT key_id, name, key_prefix, key_hash, owner_user_id, bot_id, scopes_json, allowed_channels_json, e2ee_pubkey, created_by, created_at, expires_at, last_used_at, revoked_at
		 FROM mcp_api_keys WHERE key_id = ? AND key_hash = ?`, keyID, keyHash))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrMCPAuthorityDenied
	}
	if err != nil {
		return nil, err
	}
	if k.OwnerUserID != userID || k.BotID != "" || k.RevokedAt != nil || (k.ExpiresAt != nil && *k.ExpiresAt <= time.Now().Unix()) {
		return nil, ErrMCPAuthorityDenied
	}
	var currentRole string
	err = tx.QueryRow(`SELECT role FROM users WHERE user_id = ? AND disabled = 0`, userID).Scan(&currentRole)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrMCPAuthorityDenied
	}
	if err != nil {
		return nil, err
	}
	if currentRole != role {
		return nil, ErrMCPAuthorityDenied
	}
	if !mcpChatGrantAllows(k.Scopes, k.AllowedChannels, channelID, requiredScope) {
		return nil, ErrMCPAuthorityDenied
	}
	if deviceID != "mcp-"+keyID {
		if role == "bot" {
			return nil, ErrMCPAuthorityDenied
		}
		var active int
		err := tx.QueryRow(`SELECT 1 FROM devices WHERE device_id = ? AND user_id = ? AND revoked = 0`, deviceID, userID).Scan(&active)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrMCPAuthorityDenied
		}
		if err != nil {
			return nil, err
		}
	}
	return k.ExpiresAt, nil
}

// MCPBotSendAuthority carries the admitted initiator separately from the bot
// whose identity is recorded on the message. It is not a wire DTO.
type MCPBotSendAuthority struct {
	KeyID, KeyHash                                 string
	InitiatorUserID, InitiatorRole, InitiatorBotID string
	TargetBotID                                    string
}

func mcpBotChatAuthority(tx *sql.Tx, userID, deviceID, channelID string, a MCPBotSendAuthority, requiredScope string) (*int64, error) {
	k, err := scanMCPAPIKey(tx.QueryRow(
		`SELECT key_id, name, key_prefix, key_hash, owner_user_id, bot_id, scopes_json, allowed_channels_json, e2ee_pubkey, created_by, created_at, expires_at, last_used_at, revoked_at
		 FROM mcp_api_keys WHERE key_id = ? AND key_hash = ?`, a.KeyID, a.KeyHash))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrMCPAuthorityDenied
	}
	if err != nil {
		return nil, err
	}
	if k.OwnerUserID != a.InitiatorUserID || k.BotID != a.InitiatorBotID ||
		k.RevokedAt != nil || (k.ExpiresAt != nil && *k.ExpiresAt <= time.Now().Unix()) {
		return nil, ErrMCPAuthorityDenied
	}
	var role string
	err = tx.QueryRow(`SELECT role FROM users WHERE user_id = ? AND disabled = 0`, a.InitiatorUserID).Scan(&role)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrMCPAuthorityDenied
	}
	if err != nil {
		return nil, err
	}
	if role != a.InitiatorRole ||
		!mcpChatGrantAllows(k.Scopes, k.AllowedChannels, channelID, requiredScope) {
		return nil, ErrMCPAuthorityDenied
	}
	if k.BotID != "" {
		if k.BotID != a.TargetBotID || role != "bot" || k.OwnerUserID != userID {
			return nil, ErrMCPAuthorityDenied
		}
	} else if role != "admin" {
		return nil, ErrMCPAuthorityDenied
	}
	bot, err := getBotWith(tx, a.TargetBotID)
	if errors.Is(err, ErrNotFound) {
		return nil, ErrMCPAuthorityDenied
	}
	if err != nil {
		return nil, err
	}
	if !bot.Enabled || bot.UserID != userID ||
		deviceID != "bot-"+bot.BotID ||
		!mcpChatGrantAllows(bot.Scopes, bot.AllowedChannels, channelID, requiredScope) {
		return nil, ErrMCPAuthorityDenied
	}
	var active int
	err = tx.QueryRow(`SELECT 1 FROM users u JOIN devices d ON d.user_id = u.user_id
		WHERE u.user_id = ? AND u.role = 'bot' AND u.is_bot = 1 AND u.disabled = 0
		AND d.device_id = ? AND d.revoked = 0`, userID, deviceID).Scan(&active)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrMCPAuthorityDenied
	}
	if err != nil {
		return nil, err
	}
	return k.ExpiresAt, nil
}

// An empty scope set grants no operation. An empty channel list retains the
// existing unrestricted-channel convention, subject to the resource ACL.
func mcpChatGrantAllows(scopes, channels []string, channelID, requiredScope string) bool {
	hasScope := false
	for _, scope := range scopes {
		if scope == requiredScope {
			hasScope = true
			break
		}
	}
	if !hasScope {
		return false
	}
	if len(channels) == 0 {
		return true
	}
	for _, channel := range channels {
		if strings.TrimSpace(channel) == channelID {
			return true
		}
	}
	return false
}

// MCPMessageAuthority identifies a stored key admitted for a non-delegated
// message operation. Its actor identity comes from the authenticated caller.
type MCPMessageAuthority struct {
	KeyID, KeyHash, BotID string
}

func mcpMessageMutationAuthority(tx *sql.Tx, userID, role, channelID string, a MCPMessageAuthority) (*int64, error) {
	return mcpMessageAuthorityForScope(tx, userID, role, channelID, a, "chat:write")
}

func mcpMessageAuthorityForScope(tx *sql.Tx, userID, role, channelID string, a MCPMessageAuthority, requiredScope string) (*int64, error) {
	if a.KeyID == "" || a.KeyHash == "" {
		return nil, ErrMCPAuthorityDenied
	}
	if a.BotID == "" {
		return mcpUserChatAuthority(tx, userID, "mcp-"+a.KeyID, channelID, role, a.KeyID, a.KeyHash, requiredScope)
	}
	return mcpBotChatAuthority(tx, userID, "bot-"+a.BotID, channelID, MCPBotSendAuthority{
		KeyID: a.KeyID, KeyHash: a.KeyHash,
		InitiatorUserID: userID, InitiatorRole: role,
		InitiatorBotID: a.BotID, TargetBotID: a.BotID,
	}, requiredScope)
}
