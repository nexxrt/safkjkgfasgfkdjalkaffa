package store

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"time"

	"hypercord/server/internal/modules"
)

func (s *Store) ListModules() ([]modules.PersistedModule, error) {
	rows, err := s.DB.Query(
		`SELECT module_id, kind, version, builtin, enabled, manifest_json, settings_json, installed_by, installed_at, updated_at
		 FROM modules ORDER BY builtin DESC, module_id ASC`,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]modules.PersistedModule, 0)
	for rows.Next() {
		var m modules.PersistedModule
		var builtinInt, enabledInt int
		if err := rows.Scan(
			&m.ModuleID, &m.Kind, &m.Version, &builtinInt, &enabledInt,
			&m.ManifestJSON, &m.SettingsJSON, &m.InstalledBy, &m.InstalledAt, &m.UpdatedAt,
		); err != nil {
			return nil, err
		}
		m.Builtin = builtinInt != 0
		m.Enabled = enabledInt != 0
		out = append(out, m)
	}
	return out, rows.Err()
}

func (s *Store) GetModule(moduleID string) (modules.PersistedModule, error) {
	var m modules.PersistedModule
	var builtinInt, enabledInt int
	err := s.DB.QueryRow(
		`SELECT module_id, kind, version, builtin, enabled, manifest_json, settings_json, installed_by, installed_at, updated_at
		 FROM modules WHERE module_id = ?`, moduleID,
	).Scan(
		&m.ModuleID, &m.Kind, &m.Version, &builtinInt, &enabledInt,
		&m.ManifestJSON, &m.SettingsJSON, &m.InstalledBy, &m.InstalledAt, &m.UpdatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return m, modules.ErrModuleNotFound
	}
	if err != nil {
		return m, err
	}
	m.Builtin = builtinInt != 0
	m.Enabled = enabledInt != 0
	return m, nil
}

func (s *Store) UpsertModule(rec modules.PersistedModule) error {
	builtinInt := 0
	if rec.Builtin {
		builtinInt = 1
	}
	enabledInt := 0
	if rec.Enabled {
		enabledInt = 1
	}
	if rec.SettingsJSON == "" {
		rec.SettingsJSON = "{}"
	}
	_, err := s.DB.Exec(
		`INSERT INTO modules (module_id, kind, version, builtin, enabled, manifest_json, settings_json, installed_by, installed_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT(module_id) DO UPDATE SET
		   kind = excluded.kind,
		   version = excluded.version,
		   builtin = excluded.builtin,
		   enabled = excluded.enabled,
		   manifest_json = excluded.manifest_json,
		   settings_json = excluded.settings_json,
		   updated_at = excluded.updated_at`,
		rec.ModuleID, rec.Kind, rec.Version, builtinInt, enabledInt,
		rec.ManifestJSON, rec.SettingsJSON, rec.InstalledBy, rec.InstalledAt, rec.UpdatedAt,
	)
	return err
}

func (s *Store) DeleteModule(moduleID string) error {
	res, err := s.DB.Exec(`DELETE FROM modules WHERE module_id = ? AND builtin = 0`, moduleID)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return modules.ErrModuleNotFound
	}
	return nil
}

func (s *Store) GetModuleKV(moduleID, scope, key string) (modules.KVEntry, error) {
	var e modules.KVEntry
	var raw string
	err := s.DB.QueryRow(
		`SELECT module_id, scope, key, value_json, updated_by, updated_at
		 FROM module_kv WHERE module_id = ? AND scope = ? AND key = ?`,
		moduleID, scope, key,
	).Scan(&e.ModuleID, &e.Scope, &e.Key, &raw, &e.UpdatedBy, &e.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return e, ErrNotFound
	}
	if err != nil {
		return e, err
	}
	e.Value = json.RawMessage(raw)
	return e, nil
}

func (s *Store) ListModuleKV(moduleID, scope string) ([]modules.KVEntry, error) {
	rows, err := s.DB.Query(
		`SELECT module_id, scope, key, value_json, updated_by, updated_at
		 FROM module_kv WHERE module_id = ? AND scope = ? ORDER BY key ASC`,
		moduleID, scope,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]modules.KVEntry, 0)
	for rows.Next() {
		var e modules.KVEntry
		var raw string
		if err := rows.Scan(&e.ModuleID, &e.Scope, &e.Key, &raw, &e.UpdatedBy, &e.UpdatedAt); err != nil {
			return nil, err
		}
		e.Value = json.RawMessage(raw)
		out = append(out, e)
	}
	return out, rows.Err()
}

func (s *Store) CountModuleKV(moduleID string) (int, error) {
	var n int
	err := s.DB.QueryRow(`SELECT COUNT(*) FROM module_kv WHERE module_id = ?`, moduleID).Scan(&n)
	return n, err
}

func (s *Store) SetModuleKV(entry modules.KVEntry) error {
	_, err := s.DB.Exec(
		`INSERT INTO module_kv (module_id, scope, key, value_json, updated_by, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?)
		 ON CONFLICT(module_id, scope, key) DO UPDATE SET
		   value_json = excluded.value_json,
		   updated_by = excluded.updated_by,
		   updated_at = excluded.updated_at`,
		entry.ModuleID, entry.Scope, entry.Key, string(entry.Value), entry.UpdatedBy, entry.UpdatedAt,
	)
	return err
}

// SetModuleKVWithQuota enforces both per-module key count and aggregate byte budget atomically
// inside a single SQLite transaction, accounting for existing-key byte delta on update.
func (s *Store) SetModuleKVWithQuota(entry modules.KVEntry, maxKeys int, maxTotalBytes int64) error {
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var existingBytes int64
	exists := true
	err = tx.QueryRow(
		`SELECT COALESCE(LENGTH(CAST(value_json AS BLOB)), 0)
		 FROM module_kv WHERE module_id = ? AND scope = ? AND key = ?`,
		entry.ModuleID, entry.Scope, entry.Key,
	).Scan(&existingBytes)
	if errors.Is(err, sql.ErrNoRows) {
		exists = false
		existingBytes = 0
	} else if err != nil {
		return err
	}

	var keyCount int
	var totalBytes int64
	if err := tx.QueryRow(
		`SELECT COUNT(*), COALESCE(SUM(LENGTH(CAST(value_json AS BLOB))), 0)
		 FROM module_kv WHERE module_id = ?`,
		entry.ModuleID,
	).Scan(&keyCount, &totalBytes); err != nil {
		return err
	}

	newBytes := int64(len(entry.Value))
	if !exists && maxKeys > 0 && keyCount >= maxKeys {
		return modules.ErrKVQuotaExceeded
	}
	projectedBytes := totalBytes - existingBytes + newBytes
	if maxTotalBytes > 0 && projectedBytes > maxTotalBytes {
		return modules.ErrKVQuotaExceeded
	}

	if _, err := tx.Exec(
		`INSERT INTO module_kv (module_id, scope, key, value_json, updated_by, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?)
		 ON CONFLICT(module_id, scope, key) DO UPDATE SET
		   value_json = excluded.value_json,
		   updated_by = excluded.updated_by,
		   updated_at = excluded.updated_at`,
		entry.ModuleID, entry.Scope, entry.Key, string(entry.Value), entry.UpdatedBy, entry.UpdatedAt,
	); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) DeleteModuleKV(moduleID, scope, key string) error {
	_, err := s.DB.Exec(`DELETE FROM module_kv WHERE module_id = ? AND scope = ? AND key = ?`, moduleID, scope, key)
	return err
}

func (s *Store) SetModuleSecret(moduleID, key, value, updatedBy string, updatedAt int64) error {
	_, err := s.DB.Exec(
		`INSERT INTO module_secrets (module_id, key, value, updated_by, updated_at)
		 VALUES (?, ?, ?, ?, ?)
		 ON CONFLICT(module_id, key) DO UPDATE SET
		   value = excluded.value,
		   updated_by = excluded.updated_by,
		   updated_at = excluded.updated_at`,
		moduleID, key, value, updatedBy, updatedAt,
	)
	return err
}

func (s *Store) DeleteModuleSecret(moduleID, key string) error {
	_, err := s.DB.Exec(`DELETE FROM module_secrets WHERE module_id = ? AND key = ?`, moduleID, key)
	return err
}

func (s *Store) ListModuleSecretKeys(moduleID string) ([]string, error) {
	rows, err := s.DB.Query(`SELECT key FROM module_secrets WHERE module_id = ? ORDER BY key ASC`, moduleID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]string, 0)
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	return out, rows.Err()
}

func (s *Store) GetModuleSecrets(moduleID string) (map[string]string, error) {
	rows, err := s.DB.Query(`SELECT key, value FROM module_secrets WHERE module_id = ? ORDER BY key ASC`, moduleID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]string)
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return nil, err
		}
		out[k] = v
	}
	return out, rows.Err()
}

// HasServerFlag checks whether a durable server-level one-time flag exists in server_counters.
func (s *Store) HasServerFlag(name string) (bool, error) {
	var v int64
	err := s.DB.QueryRow(`SELECT val FROM server_counters WHERE name = ?`, name).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return v > 0, nil
}

// SetServerFlag durably records a one-time server flag in server_counters.
func (s *Store) SetServerFlag(name string) error {
	_, err := s.DB.Exec(
		`INSERT INTO server_counters (name, val, updated_at) VALUES (?, 1, ?)
		 ON CONFLICT(name) DO UPDATE SET val = 1, updated_at = excluded.updated_at`,
		name, time.Now().Unix(),
	)
	return err
}

// GetOrCreateDMChannel returns the canonical private 1-on-1 DM channel between two active users.
func (s *Store) GetOrCreateDMChannel(userA, userB string) (Channel, error) {
	userA = strings.TrimSpace(userA)
	userB = strings.TrimSpace(userB)
	if userA == "" || userB == "" || userA == userB {
		return Channel{}, ErrInvalidChannelAccessList
	}
	pair := []string{userA, userB}
	sort.Strings(pair)
	dmKey := pair[0] + ":" + pair[1]

	tx, err := s.DB.Begin()
	if err != nil {
		return Channel{}, err
	}
	defer func() { _ = tx.Rollback() }()

	// Verify both users exist and are active.
	for _, uid := range pair {
		var disabled int
		if err := tx.QueryRow(`SELECT disabled FROM users WHERE user_id = ?`, uid).Scan(&disabled); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return Channel{}, ErrNotFound
			}
			return Channel{}, err
		}
		if disabled != 0 {
			return Channel{}, ErrNotFound
		}
	}

	var ch Channel
	var rawAllowed string
	err = tx.QueryRow(
		`SELECT channel_id, name, kind, max_participants, dm_peer_key, created_by, created_at, allowed_users
		 FROM channels WHERE kind = 'dm' AND dm_peer_key = ?`, dmKey,
	).Scan(&ch.ChannelID, &ch.Name, &ch.Kind, &ch.MaxParticipants, &ch.DMPeerKey, &ch.CreatedBy, &ch.CreatedAt, &rawAllowed)
	if err == nil {
		ch.AllowedUsers, err = decodeChannelAllowedUsers(rawAllowed)
		if err != nil {
			return Channel{}, err
		}
		if err := tx.Commit(); err != nil {
			return Channel{}, err
		}
		return ch, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return Channel{}, err
	}

	allowedJSON, err := json.Marshal(pair)
	if err != nil {
		return Channel{}, err
	}
	now := time.Now().Unix()
	sum := sha256.Sum256([]byte(dmKey))
	id := "dm-" + hex.EncodeToString(sum[:8])
	ch = Channel{
		ChannelID:       id,
		Name:            "dm",
		Kind:            "dm",
		MaxParticipants: 2,
		DMPeerKey:       dmKey,
		CreatedBy:       userA,
		CreatedAt:       now,
		AllowedUsers:    pair,
	}
	if _, err := tx.Exec(
		`INSERT INTO channels (channel_id, name, kind, max_participants, dm_peer_key, created_by, created_at, allowed_users)
		 VALUES (?, ?, 'dm', 2, ?, ?, ?, ?)`,
		ch.ChannelID, ch.Name, ch.DMPeerKey, ch.CreatedBy, ch.CreatedAt, string(allowedJSON),
	); err != nil {
		return Channel{}, err
	}
	if err := tx.Commit(); err != nil {
		return Channel{}, err
	}
	return ch, nil
}
