package api

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"hypercord/server/internal/auth"
	"hypercord/server/internal/e2ee"
	"hypercord/server/internal/store"
)

const (
	recoveryCodeAlphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	recoveryCodeCount    = 8
)

func (s *Server) auditLog(r *http.Request, actorUserID, actorRole, action, target, outcome, detail string) {
	if s.store == nil {
		return
	}
	ip := ""
	if r != nil {
		ip = auth.ClientIP(r)
	}
	_ = s.store.RecordAuditLog(store.AuditLogEntry{
		CreatedAt:   time.Now().Unix(),
		ActorUserID: actorUserID,
		ActorRole:   actorRole,
		IP:          ip,
		Action:      action,
		Target:      target,
		Outcome:     outcome,
		Detail:      detail,
	})
}

func normalizeRecoveryCode(raw string) string {
	clean := strings.ToUpper(strings.TrimSpace(raw))
	clean = strings.ReplaceAll(clean, "-", "")
	clean = strings.ReplaceAll(clean, " ", "")
	return clean
}

func generateRecoveryCode() (string, error) {
	buf := make([]byte, 10)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	chars := make([]byte, 10)
	for i, b := range buf {
		chars[i] = recoveryCodeAlphabet[int(b)%len(recoveryCodeAlphabet)]
	}
	return string(chars[:5]) + "-" + string(chars[5:]), nil
}

func (s *Server) handleGetTOTPRecoveryCodesStatus(w http.ResponseWriter, r *http.Request) {
	userID, _ := r.Context().Value(ctxUserID).(string)
	remaining, total, err := s.store.CountTOTPRecoveryCodes(userID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "db error")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"remaining": remaining,
		"total":     total,
	})
}

func (s *Server) handleGenerateTOTPRecoveryCodes(w http.ResponseWriter, r *http.Request) {
	userID, _ := r.Context().Value(ctxUserID).(string)
	role, _ := r.Context().Value(ctxRole).(string)
	u, err := s.store.GetUserByID(userID)
	if err != nil || u.Disabled || u.IsBot {
		writeErr(w, http.StatusForbidden, "recovery codes unavailable for this account")
		return
	}
	if !u.TotpVerified {
		writeErr(w, http.StatusBadRequest, "verify TOTP authenticator before generating recovery codes")
		return
	}

	codes := make([]string, 0, recoveryCodeCount)
	ids := make([]string, 0, recoveryCodeCount)
	hashes := make([]string, 0, recoveryCodeCount)
	for i := 0; i < recoveryCodeCount; i++ {
		c, err := generateRecoveryCode()
		if err != nil {
			writeErr(w, http.StatusInternalServerError, "code generation failed")
			return
		}
		codes = append(codes, c)
		ids = append(ids, uuid.NewString())
		hashes = append(hashes, auth.HashString(normalizeRecoveryCode(c)))
	}
	if err := s.store.ReplaceTOTPRecoveryCodes(userID, ids, hashes, time.Now().Unix()); err != nil {
		writeErr(w, http.StatusInternalServerError, "db error")
		return
	}
	s.auditLog(r, userID, role, "totp.recovery_codes_generated", userID, "ok", fmt.Sprintf("count=%d", len(codes)))
	writeJSON(w, http.StatusCreated, map[string]any{
		"codes":     codes,
		"remaining": len(codes),
		"total":     len(codes),
	})
}

func (s *Server) handleListAuditLogs(w http.ResponseWriter, r *http.Request) {
	role, _ := r.Context().Value(ctxRole).(string)
	if role != "admin" {
		writeErr(w, http.StatusForbidden, "admin only")
		return
	}
	limit := 100
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 && n <= 500 {
			limit = n
		}
	}
	entries, err := s.store.ListAuditLogs(limit)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "db error")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"entries": entries})
}

func (s *Server) handlePrometheusMetrics(w http.ResponseWriter, r *http.Request) {
	role, _ := r.Context().Value(ctxRole).(string)
	if role != "admin" {
		writeErr(w, http.StatusForbidden, "admin only")
		return
	}
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	msgCount, err := s.store.MessageCount()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "db error")
		return
	}
	usedBytes, err := s.store.TotalStoredBytesAt(time.Now().Unix())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "db error")
		return
	}
	botCount, err := s.store.BotCount()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "db error")
		return
	}
	wsClients := len(s.hub.OnlineDeviceIDs())
	sshStats := s.getSSHFailureMetrics()
	fipsFlag := 0
	if e2ee.FIPS140Enabled() {
		fipsFlag = 1
	}

	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	fmt.Fprintf(w, "# HELP hypercord_uptime_seconds Server uptime in seconds\n# TYPE hypercord_uptime_seconds gauge\nhypercord_uptime_seconds %d\n", int64(time.Since(serverStartedAt).Seconds()))
	fmt.Fprintf(w, "# HELP hypercord_ws_clients Active WebSocket device connections\n# TYPE hypercord_ws_clients gauge\nhypercord_ws_clients %d\n", wsClients)
	fmt.Fprintf(w, "# HELP hypercord_messages_stored Stored encrypted messages\n# TYPE hypercord_messages_stored gauge\nhypercord_messages_stored %d\n", msgCount)
	fmt.Fprintf(w, "# HELP hypercord_goroutines Active Go goroutines\n# TYPE hypercord_goroutines gauge\nhypercord_goroutines %d\n", runtime.NumGoroutine())
	fmt.Fprintf(w, "# HELP hypercord_alloc_bytes Go heap allocated bytes\n# TYPE hypercord_alloc_bytes gauge\nhypercord_alloc_bytes %d\n", ms.Alloc)
	fmt.Fprintf(w, "# HELP hypercord_storage_used_bytes Encrypted blob storage used bytes\n# TYPE hypercord_storage_used_bytes gauge\nhypercord_storage_used_bytes %d\n", usedBytes)
	fmt.Fprintf(w, "# HELP hypercord_bots_registered Registered chatbots\n# TYPE hypercord_bots_registered gauge\nhypercord_bots_registered %d\n", botCount)
	fmt.Fprintf(w, "# HELP hypercord_ssh_failed_since_boot Failed SSH authentication attempts since server boot\n# TYPE hypercord_ssh_failed_since_boot gauge\nhypercord_ssh_failed_since_boot %d\n", sshStats.SinceBoot)
	fmt.Fprintf(w, "# HELP hypercord_ssh_failed_total Total failed SSH authentication attempts\n# TYPE hypercord_ssh_failed_total counter\nhypercord_ssh_failed_total %d\n", sshStats.Total)
	fmt.Fprintf(w, "# HELP hypercord_fips140_enabled Whether Go FIPS 140-3 crypto mode is active\n# TYPE hypercord_fips140_enabled gauge\nhypercord_fips140_enabled %d\n", fipsFlag)
}

func (s *Server) handleSetMyPQCKey(w http.ResponseWriter, r *http.Request) {
	userID, _ := r.Context().Value(ctxUserID).(string)
	role, _ := r.Context().Value(ctxRole).(string)
	var req struct {
		PQCKEMPubkey string `json:"pqc_kem_pubkey"`
	}
	if err := decodeJSONBody(w, r, &req, 16*1024); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	pub, err := decodeB64(strings.TrimSpace(req.PQCKEMPubkey))
	if err != nil || len(pub) != 1568 || e2ee.ValidateMLKEM1024PublicKey(pub) != nil {
		writeErr(w, http.StatusBadRequest, "pqc_kem_pubkey must be a valid 1568-byte FIPS 203 ML-KEM-1024 encapsulation key")
		return
	}
	if err := s.store.SetUserPQCKEMPubkey(userID, pub); err != nil {
		writeErr(w, http.StatusInternalServerError, "db error")
		return
	}
	s.auditLog(r, userID, role, "e2ee.pqc_key_registered", userID, "ok", "alg=ML-KEM-1024")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "alg": "ML-KEM-1024", "bytes": len(pub)})
}

func requestOriginAndRPID(r *http.Request) (origin, rpID string) {
	origin = strings.TrimRight(strings.TrimSpace(r.Header.Get("Origin")), "/")
	if origin != "" {
		if u, err := url.Parse(origin); err == nil && u.Hostname() != "" {
			return origin, strings.ToLower(u.Hostname())
		}
	}
	scheme := "http"
	if r.TLS != nil || strings.EqualFold(strings.TrimSpace(strings.Split(r.Header.Get("X-Forwarded-Proto"), ",")[0]), "https") {
		scheme = "https"
	}
	host := strings.TrimSpace(r.Host)
	origin = scheme + "://" + host
	if u, err := url.Parse(origin); err == nil && u.Hostname() != "" {
		return origin, strings.ToLower(u.Hostname())
	}
	return origin, strings.ToLower(host)
}

func (s *Server) handlePasskeyRegisterBegin(w http.ResponseWriter, r *http.Request) {
	userID, _ := r.Context().Value(ctxUserID).(string)
	u, err := s.store.GetUserByID(userID)
	if err != nil || u.Disabled || u.IsBot {
		writeErr(w, http.StatusForbidden, "passkeys unavailable for this account")
		return
	}
	origin, rpID := requestOriginAndRPID(r)
	ch, err := s.auth.NewWebAuthnChallenge(userID, "register", origin, rpID)
	if err != nil {
		writeErr(w, http.StatusServiceUnavailable, "challenge capacity reached")
		return
	}
	existing, _ := s.store.ListWebAuthnCredentials(userID)
	excludeIDs := make([]string, 0, len(existing))
	for _, c := range existing {
		excludeIDs = append(excludeIDs, c.CredID)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"challenge":           ch.Challenge,
		"rp":                  map[string]string{"id": rpID, "name": "HyperCord"},
		"user":                map[string]string{"id": base64.RawURLEncoding.EncodeToString([]byte(u.UserID)), "name": u.Username, "displayName": u.DisplayName},
		"pubKeyCredParams":    []map[string]any{{"type": "public-key", "alg": -7}, {"type": "public-key", "alg": -8}},
		"exclude_credentials": excludeIDs,
		"timeout":             120000,
	})
}

func (s *Server) handlePasskeyRegisterFinish(w http.ResponseWriter, r *http.Request) {
	userID, _ := r.Context().Value(ctxUserID).(string)
	role, _ := r.Context().Value(ctxRole).(string)
	var req struct {
		Challenge         string `json:"challenge"`
		CredID            string `json:"cred_id"`
		Name              string `json:"name"`
		PubKeySPKIB64     string `json:"pubkey_spki"`
		Alg               int    `json:"alg"`
		ClientDataJSON    string `json:"client_data_json"`
		AuthenticatorData string `json:"authenticator_data"`
	}
	if err := decodeJSONBody(w, r, &req, 64*1024); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	ch, err := s.auth.ConsumeWebAuthnChallenge(strings.TrimSpace(req.Challenge), "register")
	if err != nil || ch.UserID != userID {
		writeErr(w, http.StatusBadRequest, "invalid or expired passkey challenge")
		return
	}
	clientDataBytes, err := decodeB64(req.ClientDataJSON)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid client_data_json")
		return
	}
	if err := auth.VerifyWebAuthnClientData(clientDataBytes, "webauthn.create", ch.Challenge, ch.Origin); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if strings.TrimSpace(req.AuthenticatorData) != "" {
		authDataBytes, decErr := decodeB64(strings.TrimSpace(req.AuthenticatorData))
		if decErr != nil {
			writeErr(w, http.StatusBadRequest, "invalid authenticator_data")
			return
		}
		if err := auth.VerifyWebAuthnRegistrationAuthData(authDataBytes, ch.RPID); err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	credID := strings.TrimSpace(req.CredID)
	if credID == "" || len(credID) > 256 {
		writeErr(w, http.StatusBadRequest, "invalid cred_id")
		return
	}
	alg := req.Alg
	if alg == 0 {
		alg = -7
	}
	pubSPKI, err := decodeB64(strings.TrimSpace(req.PubKeySPKIB64))
	if err != nil || len(pubSPKI) < 32 || len(pubSPKI) > 512 || auth.ValidateWebAuthnPublicKey(pubSPKI, alg) != nil {
		writeErr(w, http.StatusBadRequest, "invalid pubkey_spki for algorithm")
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = "Passkey"
	}
	if len([]rune(name)) > 64 {
		name = string([]rune(name)[:64])
	}
	cred := store.WebAuthnCredential{
		CredID:     credID,
		UserID:     userID,
		Name:       name,
		PubKeySPKI: pubSPKI,
		Alg:        alg,
		SignCount:  0,
		CreatedAt:  time.Now().Unix(),
	}
	if err := s.store.CreateWebAuthnCredential(cred); err != nil {
		writeErr(w, http.StatusConflict, "passkey already registered")
		return
	}
	s.auditLog(r, userID, role, "passkey.registered", credID, "ok", fmt.Sprintf("alg=%d", alg))
	writeJSON(w, http.StatusCreated, map[string]any{"credential": cred})
}

func (s *Server) handleListPasskeys(w http.ResponseWriter, r *http.Request) {
	userID, _ := r.Context().Value(ctxUserID).(string)
	creds, err := s.store.ListWebAuthnCredentials(userID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "db error")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"credentials": creds})
}

func (s *Server) handleDeletePasskey(w http.ResponseWriter, r *http.Request) {
	userID, _ := r.Context().Value(ctxUserID).(string)
	role, _ := r.Context().Value(ctxRole).(string)
	credID := strings.TrimSpace(r.PathValue("id"))
	if credID == "" {
		writeErr(w, http.StatusBadRequest, "missing credential id")
		return
	}
	if err := s.store.DeleteWebAuthnCredential(userID, credID); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, http.StatusNotFound, "passkey not found")
			return
		}
		writeErr(w, http.StatusInternalServerError, "db error")
		return
	}
	s.auditLog(r, userID, role, "passkey.deleted", credID, "ok", "")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handlePasskeyLoginBegin(w http.ResponseWriter, r *http.Request) {
	ip := auth.ClientIP(r)
	if !s.auth.CheckRateLimit(ip) {
		writeAuthFailureRateLimit(w)
		return
	}
	var req struct {
		Username string `json:"username"`
	}
	if err := decodeJSONBody(w, r, &req, 16*1024); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	username := strings.TrimSpace(req.Username)
	if !s.allowAuthAttempt(w, ip, username) {
		return
	}
	u, err := s.store.GetUserByUsername(username)
	if err != nil || u.Disabled || u.IsBot {
		s.auth.RecordFailure(ip, username)
		writeErr(w, http.StatusUnauthorized, "invalid credentials")
		return
	}
	creds, err := s.store.ListWebAuthnCredentials(u.UserID)
	if err != nil || len(creds) == 0 {
		// Avoid username/passkey enumeration oracle: same status & message as unknown user.
		s.auth.RecordFailure(ip, u.Username)
		writeErr(w, http.StatusUnauthorized, "invalid credentials")
		return
	}
	origin, rpID := requestOriginAndRPID(r)
	ch, err := s.auth.NewWebAuthnChallenge(u.UserID, "login", origin, rpID)
	if err != nil {
		writeErr(w, http.StatusServiceUnavailable, "challenge capacity reached")
		return
	}
	allowIDs := make([]string, 0, len(creds))
	for _, c := range creds {
		allowIDs = append(allowIDs, c.CredID)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"challenge":         ch.Challenge,
		"rp_id":             rpID,
		"allow_credentials": allowIDs,
		"timeout":           120000,
	})
}

func (s *Server) handlePasskeyLoginFinish(w http.ResponseWriter, r *http.Request) {
	ip := auth.ClientIP(r)
	if !s.auth.CheckRateLimit(ip) {
		writeAuthFailureRateLimit(w)
		return
	}
	var req struct {
		Challenge         string `json:"challenge"`
		CredID            string `json:"cred_id"`
		AuthenticatorData string `json:"authenticator_data"`
		ClientDataJSON    string `json:"client_data_json"`
		Signature         string `json:"signature"`
		DeviceID          string `json:"device_id"`
		DeviceName        string `json:"device_name"`
	}
	if err := decodeJSONBody(w, r, &req, 64*1024); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	ch, err := s.auth.ConsumeWebAuthnChallenge(strings.TrimSpace(req.Challenge), "login")
	if err != nil {
		s.auth.RecordFailure(ip, "")
		writeErr(w, http.StatusUnauthorized, "invalid or expired passkey challenge")
		return
	}
	u, err := s.store.GetUserByID(ch.UserID)
	if err != nil || u.Disabled || u.IsBot {
		s.auth.RecordFailure(ip, "")
		writeErr(w, http.StatusUnauthorized, "account unavailable")
		return
	}
	if !s.allowAuthAttempt(w, ip, u.Username) {
		return
	}
	cred, err := s.store.GetWebAuthnCredentialByID(strings.TrimSpace(req.CredID))
	if err != nil || cred.UserID != ch.UserID {
		s.auth.RecordFailure(ip, u.Username)
		writeErr(w, http.StatusUnauthorized, "unknown passkey")
		return
	}
	authData, err := decodeB64(req.AuthenticatorData)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid authenticator_data")
		return
	}
	clientData, err := decodeB64(req.ClientDataJSON)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid client_data_json")
		return
	}
	sig, err := decodeB64(req.Signature)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid signature")
		return
	}
	if err := auth.VerifyWebAuthnClientData(clientData, "webauthn.get", ch.Challenge, ch.Origin); err != nil {
		s.auth.RecordFailure(ip, u.Username)
		writeErr(w, http.StatusUnauthorized, err.Error())
		return
	}
	newSignCount, err := auth.VerifyWebAuthnAssertion(cred.PubKeySPKI, cred.Alg, authData, clientData, sig, ch.RPID, cred.SignCount)
	if err != nil {
		s.auth.RecordFailure(ip, u.Username)
		s.auditLog(r, u.UserID, u.Role, "passkey.login", cred.CredID, "failed", err.Error())
		writeErr(w, http.StatusUnauthorized, "passkey verification failed")
		return
	}
	now := time.Now().Unix()
	if err := s.store.UpdateWebAuthnSignCount(cred.CredID, newSignCount, now); err != nil {
		s.auth.RecordFailure(ip, u.Username)
		s.auditLog(r, u.UserID, u.Role, "passkey.login", cred.CredID, "failed", "sign_count_conflict")
		writeErr(w, http.StatusUnauthorized, "passkey verification failed")
		return
	}
	s.auth.ClearAccountFailures(u.Username)

	devID := strings.TrimSpace(req.DeviceID)
	if devID == "" {
		devID = uuid.NewString()
	} else if len(devID) > 64 {
		writeErr(w, http.StatusBadRequest, "invalid device_id")
		return
	}
	devName := strings.TrimSpace(req.DeviceName)
	if devName == "" {
		devName = "Passkey Browser"
	} else if len([]rune(devName)) > 64 {
		devName = string([]rune(devName)[:64])
	}
	if err := s.store.UpsertDevice(store.Device{
		DeviceID:     devID,
		UserID:       u.UserID,
		DeviceName:   devName,
		PushPlatform: "none",
		CreatedAt:    now,
		LastSeenAt:   now,
	}); err != nil {
		writeErr(w, http.StatusForbidden, "device is not available for this account")
		return
	}
	rawTok, hashTok, err := auth.NewToken()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "token error")
		return
	}
	exp := time.Now().Add(auth.SessionTTL).Unix()
	if err := s.store.CreateSession(hashTok, u.UserID, devID, exp); err != nil {
		writeErr(w, http.StatusInternalServerError, "session error")
		return
	}
	s.auditLog(r, u.UserID, u.Role, "passkey.login", cred.CredID, "ok", "device="+devID)
	response := map[string]any{
		"user_id":        u.UserID,
		"username":       u.Username,
		"role":           u.Role,
		"device_id":      devID,
		"session_token":  rawTok,
		"expires_at":     exp,
		"enc_key_bundle": u.EncKeyBundle,
		"kdf_salt":       u.KdfSalt,
		"bundle_version": u.BundleVersion,
	}
	if u.BundleVersion < 2 {
		response["sync_key"] = u.SyncKey
	}
	writeJSON(w, http.StatusOK, response)
}
