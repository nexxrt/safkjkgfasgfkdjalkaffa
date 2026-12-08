package store

import (
	"database/sql"
	"errors"
	"time"
)

// AuditLogEntry records security-relevant auth, admin, and key-rotation events (never plaintext/secrets).
type AuditLogEntry struct {
	AuditID     int64  `json:"audit_id"`
	CreatedAt   int64  `json:"created_at"`
	ActorUserID string `json:"actor_user_id"`
	ActorRole   string `json:"actor_role"`
	IP          string `json:"ip"`
	Action      string `json:"action"`
	Target      string `json:"target"`
	Outcome     string `json:"outcome"`
	Detail      string `json:"detail"`
}

func (s *Store) RecordAuditLog(entry AuditLogEntry) error {
	if entry.CreatedAt <= 0 {
		entry.CreatedAt = time.Now().Unix()
	}
	if entry.Outcome == "" {
		entry.Outcome = "ok"
	}
	_, err := s.DB.Exec(
		`INSERT INTO audit_logs (created_at, actor_user_id, actor_role, ip, action, target, outcome, detail)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		entry.CreatedAt, entry.ActorUserID, entry.ActorRole, entry.IP, entry.Action, entry.Target, entry.Outcome, entry.Detail,
	)
	return err
}

func (s *Store) ListAuditLogs(limit int) ([]AuditLogEntry, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	rows, err := s.DB.Query(
		`SELECT audit_id, created_at, actor_user_id, actor_role, ip, action, target, outcome, detail
		 FROM audit_logs ORDER BY audit_id DESC LIMIT ?`, limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]AuditLogEntry, 0, limit)
	for rows.Next() {
		var e AuditLogEntry
		if err := rows.Scan(&e.AuditID, &e.CreatedAt, &e.ActorUserID, &e.ActorRole, &e.IP, &e.Action, &e.Target, &e.Outcome, &e.Detail); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// ReplaceTOTPRecoveryCodes replaces all recovery code hashes for a user atomically.
func (s *Store) ReplaceTOTPRecoveryCodes(userID string, codeIDs, codeHashes []string, now int64) error {
	if len(codeIDs) != len(codeHashes) || len(codeIDs) == 0 {
		return ErrConflict
	}
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.Exec(`DELETE FROM totp_recovery_codes WHERE user_id = ?`, userID); err != nil {
		return err
	}
	for i := range codeIDs {
		if _, err := tx.Exec(
			`INSERT INTO totp_recovery_codes (code_id, user_id, code_hash, created_at) VALUES (?, ?, ?, ?)`,
			codeIDs[i], userID, codeHashes[i], now,
		); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ConsumeTOTPRecoveryCode atomically marks one matching unused recovery code hash as used.
func (s *Store) ConsumeTOTPRecoveryCode(userID, codeHash string, now int64) (bool, error) {
	res, err := s.DB.Exec(
		`UPDATE totp_recovery_codes SET used_at = ? WHERE user_id = ? AND code_hash = ? AND used_at IS NULL`,
		now, userID, codeHash,
	)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

// CountTOTPRecoveryCodes returns (remaining, total) recovery codes for a user.
func (s *Store) CountTOTPRecoveryCodes(userID string) (remaining, total int, err error) {
	err = s.DB.QueryRow(
		`SELECT COALESCE(SUM(CASE WHEN used_at IS NULL THEN 1 ELSE 0 END), 0), COUNT(*)
		 FROM totp_recovery_codes WHERE user_id = ?`, userID,
	).Scan(&remaining, &total)
	return remaining, total, err
}

// WebAuthnCredential stores a registered FIDO2/Passkey public key credential for a user.
type WebAuthnCredential struct {
	CredID     string `json:"cred_id"`
	UserID     string `json:"user_id"`
	Name       string `json:"name"`
	PubKeySPKI []byte `json:"-"`
	Alg        int    `json:"alg"`
	SignCount  uint32 `json:"sign_count"`
	CreatedAt  int64  `json:"created_at"`
	LastUsed   *int64 `json:"last_used,omitempty"`
}

func (s *Store) CreateWebAuthnCredential(c WebAuthnCredential) error {
	_, err := s.DB.Exec(
		`INSERT INTO webauthn_credentials (cred_id, user_id, name, pubkey_spki, alg, sign_count, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?)`,
		c.CredID, c.UserID, c.Name, c.PubKeySPKI, c.Alg, c.SignCount, c.CreatedAt,
	)
	return err
}

func (s *Store) ListWebAuthnCredentials(userID string) ([]WebAuthnCredential, error) {
	rows, err := s.DB.Query(
		`SELECT cred_id, user_id, name, pubkey_spki, alg, sign_count, created_at, last_used
		 FROM webauthn_credentials WHERE user_id = ? ORDER BY created_at DESC`, userID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]WebAuthnCredential, 0)
	for rows.Next() {
		var c WebAuthnCredential
		var lastUsed sql.NullInt64
		if err := rows.Scan(&c.CredID, &c.UserID, &c.Name, &c.PubKeySPKI, &c.Alg, &c.SignCount, &c.CreatedAt, &lastUsed); err != nil {
			return nil, err
		}
		if lastUsed.Valid {
			v := lastUsed.Int64
			c.LastUsed = &v
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Store) GetWebAuthnCredentialByID(credID string) (WebAuthnCredential, error) {
	var c WebAuthnCredential
	var lastUsed sql.NullInt64
	err := s.DB.QueryRow(
		`SELECT cred_id, user_id, name, pubkey_spki, alg, sign_count, created_at, last_used
		 FROM webauthn_credentials WHERE cred_id = ?`, credID,
	).Scan(&c.CredID, &c.UserID, &c.Name, &c.PubKeySPKI, &c.Alg, &c.SignCount, &c.CreatedAt, &lastUsed)
	if errors.Is(err, sql.ErrNoRows) {
		return c, ErrNotFound
	}
	if err != nil {
		return c, err
	}
	if lastUsed.Valid {
		v := lastUsed.Int64
		c.LastUsed = &v
	}
	return c, nil
}

func (s *Store) PruneAuditLogs(maxAgeDays int, maxRows int) error {
	if maxAgeDays > 0 {
		cutoff := time.Now().Add(-time.Duration(maxAgeDays) * 24 * time.Hour).Unix()
		if _, err := s.DB.Exec(`DELETE FROM audit_logs WHERE created_at < ?`, cutoff); err != nil {
			return err
		}
	}
	if maxRows > 0 {
		if _, err := s.DB.Exec(
			`DELETE FROM audit_logs WHERE audit_id NOT IN (SELECT audit_id FROM audit_logs ORDER BY audit_id DESC LIMIT ?)`,
			maxRows,
		); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) UpdateWebAuthnSignCount(credID string, signCount uint32, now int64) error {
	res, err := s.DB.Exec(
		`UPDATE webauthn_credentials
		 SET sign_count = ?, last_used = ?
		 WHERE cred_id = ? AND ((sign_count = 0 AND ? = 0) OR ? > sign_count)`,
		signCount, now, credID, signCount, signCount,
	)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrConflict
	}
	return nil
}

func (s *Store) DeleteWebAuthnCredential(userID, credID string) error {
	res, err := s.DB.Exec(`DELETE FROM webauthn_credentials WHERE cred_id = ? AND user_id = ?`, credID, userID)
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

// SetUserPQCKEMPubkey stores a user's FIPS 203 ML-KEM-1024 encapsulation public key (1568 bytes).
func (s *Store) SetUserPQCKEMPubkey(userID string, pub []byte) error {
	_, err := s.DB.Exec(`UPDATE users SET pqc_kem_pubkey = ? WHERE user_id = ?`, pub, userID)
	return err
}

// GetUserPQCKEMPubkey returns the stored ML-KEM-1024 public key for a user, if any.
func (s *Store) GetUserPQCKEMPubkey(userID string) ([]byte, error) {
	var pub []byte
	err := s.DB.QueryRow(`SELECT pqc_kem_pubkey FROM users WHERE user_id = ?`, userID).Scan(&pub)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return pub, err
}

// UpdateCounterMax stores max(existing, candidate) atomically for persistent monotonic server counters.
func (s *Store) UpdateCounterMax(name string, candidate int64) (int64, error) {
	now := time.Now().Unix()
	if _, err := s.DB.Exec(
		`INSERT INTO server_counters (name, val, updated_at) VALUES (?, ?, ?)
		 ON CONFLICT(name) DO UPDATE SET val = MAX(server_counters.val, excluded.val), updated_at = excluded.updated_at`,
		name, candidate, now,
	); err != nil {
		return candidate, err
	}
	var current int64
	if err := s.DB.QueryRow(`SELECT val FROM server_counters WHERE name = ?`, name).Scan(&current); err != nil {
		return candidate, err
	}
	return current, nil
}

// AccumulateLogCounter atomically updates a cumulative counter across log rotations.
// If currentFileCount >= lastSeenFileCount, it adds (current - lastSeen);
// if currentFileCount < lastSeenFileCount (log rotated), it adds currentFileCount.
func (s *Store) AccumulateLogCounter(totalKey, lastKey string, currentFileCount int64) (int64, error) {
	if currentFileCount < 0 {
		currentFileCount = 0
	}
	now := time.Now().Unix()
	tx, err := s.DB.Begin()
	if err != nil {
		return currentFileCount, err
	}
	defer func() { _ = tx.Rollback() }()

	var prevTotal, prevFile int64
	errTotal := tx.QueryRow(`SELECT val FROM server_counters WHERE name = ?`, totalKey).Scan(&prevTotal)
	if errTotal != nil && !errors.Is(errTotal, sql.ErrNoRows) {
		return currentFileCount, errTotal
	}
	errLast := tx.QueryRow(`SELECT val FROM server_counters WHERE name = ?`, lastKey).Scan(&prevFile)
	if errLast != nil && !errors.Is(errLast, sql.ErrNoRows) {
		return currentFileCount, errLast
	}

	var nextTotal int64
	if errors.Is(errTotal, sql.ErrNoRows) {
		nextTotal = currentFileCount
	} else if currentFileCount >= prevFile {
		nextTotal = prevTotal + (currentFileCount - prevFile)
	} else {
		// Log rotated or truncated: count every new event observed in the rotated file.
		nextTotal = prevTotal + currentFileCount
	}
	if nextTotal < currentFileCount {
		nextTotal = currentFileCount
	}

	if _, err := tx.Exec(
		`INSERT INTO server_counters (name, val, updated_at) VALUES (?, ?, ?)
		 ON CONFLICT(name) DO UPDATE SET val = excluded.val, updated_at = excluded.updated_at`,
		totalKey, nextTotal, now,
	); err != nil {
		return nextTotal, err
	}
	if _, err := tx.Exec(
		`INSERT INTO server_counters (name, val, updated_at) VALUES (?, ?, ?)
		 ON CONFLICT(name) DO UPDATE SET val = excluded.val, updated_at = excluded.updated_at`,
		lastKey, currentFileCount, now,
	); err != nil {
		return nextTotal, err
	}
	if err := tx.Commit(); err != nil {
		return nextTotal, err
	}
	return nextTotal, nil
}
