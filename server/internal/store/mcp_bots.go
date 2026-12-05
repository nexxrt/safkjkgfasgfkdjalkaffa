package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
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
	return tx.Commit()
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
	if _, err := tx.Exec(
		`INSERT INTO channels (channel_id, name, created_by, created_at, allowed_users) VALUES (?, ?, ?, ?, ?)`,
		c.ChannelID, c.Name, c.CreatedBy, c.CreatedAt, string(b),
	); err != nil {
		return err
	}
	return tx.Commit()
}

// GetChannel returns channel metadata by channel_id.
func (s *Store) GetChannel(channelID string) (Channel, error) {
	var c Channel
	var rawAllowed string
	err := s.DB.QueryRow(
		`SELECT channel_id, name, created_by, created_at, allowed_users FROM channels WHERE channel_id = ?`,
		channelID,
	).Scan(&c.ChannelID, &c.Name, &c.CreatedBy, &c.CreatedAt, &rawAllowed)
	if errors.Is(err, sql.ErrNoRows) {
		return c, ErrNotFound
	}
	if err != nil {
		return c, err
	}
	c.AllowedUsers, err = decodeChannelAllowedUsers(rawAllowed)
	return c, err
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
	_, err = tx.Exec(
		`INSERT INTO mcp_api_keys (key_id, name, key_prefix, key_hash, owner_user_id, bot_id, scopes_json, allowed_channels_json, created_by, created_at, expires_at, last_used_at, revoked_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		k.KeyID, k.Name, k.KeyPrefix, k.KeyHash, k.OwnerUserID, k.BotID, scopesJSON, chansJSON, k.CreatedBy, k.CreatedAt, k.ExpiresAt, k.LastUsedAt, k.RevokedAt,
	)
	return err
}

func (s *Store) CreateMCPAPIKey(k MCPAPIKey) error {
	return insertMCPAPIKeyWith(s.DB, k)
}

func scanMCPAPIKey(row interface{ Scan(...any) error }) (MCPAPIKey, error) {
	var k MCPAPIKey
	var scopesJSON, chansJSON string
	var exp, lastUsed, revoked sql.NullInt64
	if err := row.Scan(
		&k.KeyID, &k.Name, &k.KeyPrefix, &k.KeyHash, &k.OwnerUserID, &k.BotID,
		&scopesJSON, &chansJSON, &k.CreatedBy, &k.CreatedAt, &exp, &lastUsed, &revoked,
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
		`SELECT key_id, name, key_prefix, key_hash, owner_user_id, bot_id, scopes_json, allowed_channels_json, created_by, created_at, expires_at, last_used_at, revoked_at
		 FROM mcp_api_keys WHERE key_hash = ?`, hash,
	))
	if errors.Is(err, sql.ErrNoRows) {
		return k, ErrNotFound
	}
	return k, err
}

func (s *Store) GetMCPAPIKeyByID(keyID string) (MCPAPIKey, error) {
	k, err := scanMCPAPIKey(s.DB.QueryRow(
		`SELECT key_id, name, key_prefix, key_hash, owner_user_id, bot_id, scopes_json, allowed_channels_json, created_by, created_at, expires_at, last_used_at, revoked_at
		 FROM mcp_api_keys WHERE key_id = ?`, keyID,
	))
	if errors.Is(err, sql.ErrNoRows) {
		return k, ErrNotFound
	}
	return k, err
}

func (s *Store) ListMCPAPIKeys(ownerUserID string, includeAll bool) ([]MCPAPIKey, error) {
	var rows *sql.Rows
	var err error
	if includeAll {
		rows, err = s.DB.Query(
			`SELECT key_id, name, key_prefix, key_hash, owner_user_id, bot_id, scopes_json, allowed_channels_json, created_by, created_at, expires_at, last_used_at, revoked_at
			 FROM mcp_api_keys ORDER BY created_at DESC`,
		)
	} else {
		rows, err = s.DB.Query(
			`SELECT key_id, name, key_prefix, key_hash, owner_user_id, bot_id, scopes_json, allowed_channels_json, created_by, created_at, expires_at, last_used_at, revoked_at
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

func (s *Store) RevokeMCPAPIKey(keyID string, now int64) error {
	res, err := s.DB.Exec(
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
	return nil
}

func (s *Store) TouchMCPAPIKey(keyID string, now int64) error {
	_, err := s.DB.Exec(`UPDATE mcp_api_keys SET last_used_at = ? WHERE key_id = ?`, now, keyID)
	return err
}

// Bot represents a platform chatbot backed by a dedicated bot user and scoped API keys.
type Bot struct {
	BotID           string   `json:"bot_id"`
	UserID          string   `json:"user_id"`
	OwnerUserID     string   `json:"owner_user_id"`
	Username        string   `json:"username"`
	DisplayName     string   `json:"display_name"`
	Description     string   `json:"description"`
	AvatarColor     string   `json:"avatar_color"`
	IdentityPubkey  []byte   `json:"-"`
	Enabled         bool     `json:"enabled"`
	AllowedChannels []string `json:"allowed_channels"`
	Scopes          []string `json:"scopes"`
	CreatedAt       int64    `json:"created_at"`
	UpdatedAt       int64    `json:"updated_at"`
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
		`INSERT INTO bots (bot_id, user_id, owner_user_id, description, enabled, allowed_channels_json, scopes_json, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		b.BotID, b.UserID, b.OwnerUserID, b.Description, boolToInt(b.Enabled), chansJSON, scopesJSON, b.CreatedAt, b.UpdatedAt,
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
	var enabled int
	var chansJSON, scopesJSON string
	if err := row.Scan(
		&b.BotID, &b.UserID, &b.OwnerUserID, &b.Username, &b.DisplayName,
		&b.Description, &b.AvatarColor, &b.IdentityPubkey, &enabled,
		&chansJSON, &scopesJSON, &b.CreatedAt, &b.UpdatedAt,
	); err != nil {
		return b, err
	}
	b.Enabled = enabled != 0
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
		`SELECT b.bot_id, b.user_id, b.owner_user_id, u.username, u.display_name, b.description, u.avatar_color, u.identity_pubkey, b.enabled, b.allowed_channels_json, b.scopes_json, b.created_at, b.updated_at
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
		`SELECT b.bot_id, b.user_id, b.owner_user_id, u.username, u.display_name, b.description, u.avatar_color, u.identity_pubkey, b.enabled, b.allowed_channels_json, b.scopes_json, b.created_at, b.updated_at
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
		cur.IdentityPubkey = *patch.IdentityPubkey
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
		`UPDATE bots SET description = ?, enabled = ?, allowed_channels_json = ?, scopes_json = ?, updated_at = ? WHERE bot_id = ?`,
		cur.Description, boolToInt(cur.Enabled), chansJSON, scopesJSON, cur.UpdatedAt, botID,
	); err != nil {
		return Bot{}, err
	}
	if _, err := tx.Exec(
		`UPDATE users SET display_name = ?, bio = ?, avatar_color = ?, identity_pubkey = ?, disabled = ? WHERE user_id = ?`,
		cur.DisplayName, cur.Description, cur.AvatarColor, cur.IdentityPubkey, boolToInt(!cur.Enabled), cur.UserID,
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
