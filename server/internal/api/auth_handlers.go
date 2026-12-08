package api

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	"hypercord/server/internal/auth"
	"hypercord/server/internal/store"
	"hypercord/server/internal/totp"
)

func verifyAndConsumeTOTP(st *store.Store, userID, secret, code string, now time.Time) bool {
	currentStep := now.Unix() / 30
	matchedStep := int64(-1)
	for step := currentStep - 1; step <= currentStep+1; step++ {
		expected, err := totp.CodeAt(secret, time.Unix(step*30, 0))
		if err == nil && auth.ConstantTimeEqual(expected, code) && step > matchedStep {
			matchedStep = step
		}
	}
	if matchedStep < 0 {
		return false
	}
	return st.ConsumeTOTPStep(userID, matchedStep) == nil
}

type registerReq struct {
	SetupToken       string `json:"setup_token"`
	InviteCode       string `json:"invite_code"`
	Username         string `json:"username"`
	DeviceID         string `json:"device_id"`
	DeviceName       string `json:"device_name"`
	KdfSalt          string `json:"kdf_salt"`
	AuthPubkey       string `json:"auth_pubkey"`
	IdentityPubkey   string `json:"identity_pubkey"`
	EncKeyBundle     string `json:"enc_key_bundle"`
	BundleVersion    int    `json:"bundle_version"`
	SyncKey          string `json:"sync_key"`
	EncryptedRoomKey string `json:"encrypted_room_key"`
	CaptchaGrant     string `json:"captcha_grant"`
}

func (s *Server) handleSetup(w http.ResponseWriter, r *http.Request) {
	ip := auth.ClientIP(r)
	if !s.auth.CheckRateLimit(ip) {
		writeAuthFailureRateLimit(w)
		return
	}
	var req registerReq
	if err := decodeJSONBody(w, r, &req, 1<<20); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	if !s.allowAuthAttempt(w, ip, "setup") || !s.requireCaptcha(w, r, ip, req.Username, req.DeviceID, "setup", req.CaptchaGrant) {
		return
	}
	if s.cfg.SetupToken == "" || !auth.ConstantTimeEqual(req.SetupToken, s.cfg.SetupToken) {
		s.auth.RecordFailure(ip, req.Username)
		writeErr(w, http.StatusForbidden, "invalid setup token")
		return
	}

	u, d, rk, totpSecret, err := s.prepareNewUser(uuid.NewString(), req, "admin", true)
	if err != nil {
		if errors.Is(err, errInvalidRegistrationFields) {
			s.auth.RecordFailure(ip, req.Username)
			writeErr(w, http.StatusBadRequest, "invalid registration fields")
		} else {
			s.log.Error("prepare initial admin failed", "err", err)
			writeErr(w, http.StatusInternalServerError, "registration preparation failed")
		}
		return
	}
	if err := s.store.CreateFirstAdminAndDevice(u, d, rk); err != nil {
		if errors.Is(err, store.ErrAlreadyInitialized) {
			writeErr(w, http.StatusConflict, "server already initialized")
		} else {
			s.log.Warn("create initial admin failed", "err", err)
			writeErr(w, http.StatusConflict, "server already initialized or registration conflict")
		}
		return
	}
	s.auth.ClearAccountFailures(req.Username)
	writeCreatedUser(w, u, d, totpSecret)
}

func (s *Server) handleRegister(w http.ResponseWriter, r *http.Request) {
	ip := auth.ClientIP(r)
	if !s.auth.CheckRateLimit(ip) {
		writeAuthFailureRateLimit(w)
		return
	}
	var req registerReq
	if err := decodeJSONBody(w, r, &req, 1<<20); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	if !s.allowAuthAttempt(w, ip, "register") || !s.requireCaptcha(w, r, ip, req.Username, req.DeviceID, "register", req.CaptchaGrant) {
		return
	}
	code := strings.ToUpper(strings.TrimSpace(req.InviteCode))
	if code == "" {
		s.auth.RecordFailure(ip, req.Username)
		writeErr(w, http.StatusBadRequest, "invite_code required")
		return
	}

	newUserID := uuid.NewString()
	u, d, rk, totpSecret, err := s.prepareNewUser(newUserID, req, "", false)
	if err != nil {
		if errors.Is(err, errInvalidRegistrationFields) {
			s.auth.RecordFailure(ip, req.Username)
			writeErr(w, http.StatusBadRequest, "invalid registration fields")
		} else {
			s.log.Error("prepare registration failed", "err", err)
			writeErr(w, http.StatusInternalServerError, "registration preparation failed")
		}
		return
	}

	role, err := s.store.RegisterUserWithInviteAndDevice(auth.HashString(code), newUserID, time.Now().Unix(), s.cfg.MaxUsers, u, d, rk)
	if err != nil {
		switch {
		case errors.Is(err, store.ErrNotFound):
			s.auth.RecordFailure(ip, req.Username)
			writeErr(w, http.StatusForbidden, "invalid or expired invite")
		case errors.Is(err, store.ErrUserLimitReached):
			writeErr(w, http.StatusForbidden, "user limit reached")
		default:
			s.log.Warn("register user transaction failed", "username", u.Username, "err", err)
			writeErr(w, http.StatusConflict, "username already exists or registration conflict")
		}
		return
	}
	u.Role = role
	s.auth.ClearAccountFailures(u.Username)
	writeCreatedUser(w, u, d, totpSecret)
}

var errInvalidRegistrationFields = errors.New("invalid registration fields")

func (s *Server) prepareNewUser(userID string, req registerReq, role string, withInitialRoomKey bool) (store.User, store.Device, *store.RoomKey, string, error) {
	req.Username = strings.TrimSpace(req.Username)
	if len(req.Username) < 2 || len(req.Username) > 32 || req.EncKeyBundle == "" {
		return store.User{}, store.Device{}, nil, "", errInvalidRegistrationFields
	}
	bundleVersion := req.BundleVersion
	if bundleVersion == 0 {
		bundleVersion = 1
	}
	if bundleVersion == 2 {
		if req.SyncKey != "" {
			return store.User{}, store.Device{}, nil, "", errInvalidRegistrationFields
		}
		salt, err := decodeB64(req.KdfSalt)
		if err != nil || len(salt) != 16 {
			return store.User{}, store.Device{}, nil, "", errInvalidRegistrationFields
		}
	} else if bundleVersion == 1 {
		if req.SyncKey == "" {
			return store.User{}, store.Device{}, nil, "", errInvalidRegistrationFields
		}
	} else {
		return store.User{}, store.Device{}, nil, "", errInvalidRegistrationFields
	}
	authPub, err := decodeB64(req.AuthPubkey)
	if err != nil || len(authPub) != 32 {
		return store.User{}, store.Device{}, nil, "", errInvalidRegistrationFields
	}
	idPub, err := decodeB64(req.IdentityPubkey)
	if err != nil || len(idPub) != 32 {
		return store.User{}, store.Device{}, nil, "", errInvalidRegistrationFields
	}
	if req.DeviceID == "" {
		req.DeviceID = uuid.NewString()
	} else if _, err := s.store.GetDevice(req.DeviceID); err == nil {
		// Avoid device_id collision when multiple users test from the same PC.
		req.DeviceID = uuid.NewString()
	} else if !errors.Is(err, store.ErrNotFound) {
		return store.User{}, store.Device{}, nil, "", err
	}
	if req.DeviceName == "" {
		req.DeviceName = "Windows PC"
	}

	totpSecret, err := totp.GenerateSecret()
	if err != nil {
		return store.User{}, store.Device{}, nil, "", err
	}
	now := time.Now().Unix()
	u := store.User{
		UserID:         userID,
		Username:       req.Username,
		Role:           role,
		KdfSalt:        req.KdfSalt,
		AuthPubkey:     authPub,
		IdentityPubkey: idPub,
		EncKeyBundle:   req.EncKeyBundle,
		BundleVersion:  bundleVersion,
		SyncKey:        req.SyncKey,
		TotpSecret:     totpSecret,
		TotpVerified:   false,
		StatusColor:    "#5865F2",
		CreatedAt:      now,
	}
	d := store.Device{
		DeviceID:     req.DeviceID,
		UserID:       userID,
		DeviceName:   req.DeviceName,
		PushPlatform: "none",
		CreatedAt:    now,
		LastSeenAt:   now,
	}
	var rk *store.RoomKey
	if withInitialRoomKey && req.EncryptedRoomKey != "" {
		rk = &store.RoomKey{
			Epoch:            1,
			UserID:           userID,
			EncryptedRoomKey: req.EncryptedRoomKey,
			GrantedBy:        userID,
			CreatedAt:        now,
		}
	}
	return u, d, rk, totpSecret, nil
}

func writeCreatedUser(w http.ResponseWriter, u store.User, d store.Device, totpSecret string) {
	writeJSON(w, http.StatusCreated, map[string]any{
		"user_id":        u.UserID,
		"username":       u.Username,
		"role":           u.Role,
		"device_id":      d.DeviceID,
		"bundle_version": u.BundleVersion,
		"totp_secret":    totpSecret,
		"otpauth_uri":    totp.OtpauthURI("HyperCord", u.Username, totpSecret),
	})
}

func (s *Server) handleVerifyTotp(w http.ResponseWriter, r *http.Request) {
	ip := auth.ClientIP(r)
	if !s.auth.CheckRateLimit(ip) {
		writeAuthFailureRateLimit(w)
		return
	}
	var req struct {
		Username     string `json:"username"`
		DeviceID     string `json:"device_id"`
		DeviceName   string `json:"device_name"`
		Code         string `json:"code"`
		CaptchaGrant string `json:"captcha_grant"`
	}
	if err := decodeJSONBody(w, r, &req, 64*1024); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	if !s.allowAuthAttempt(w, ip, "verify_totp") || !s.requireCaptcha(w, r, ip, req.Username, req.DeviceID, "verify_totp", req.CaptchaGrant) {
		return
	}
	u, err := s.store.GetUserByUsername(strings.TrimSpace(req.Username))
	if err != nil || u.Disabled || u.IsBot {
		s.auth.RecordFailure(ip, req.Username)
		writeErr(w, http.StatusUnauthorized, "user not found")
		return
	}
	if req.DeviceID == "" {
		req.DeviceID = uuid.NewString()
	}
	if req.DeviceName == "" {
		req.DeviceName = "Web Browser"
	}
	if device, deviceErr := s.store.GetDevice(req.DeviceID); deviceErr == nil {
		if device.UserID != u.UserID || device.Revoked {
			writeErr(w, http.StatusForbidden, "device is not available for this account")
			return
		}
	} else if !errors.Is(deviceErr, store.ErrNotFound) {
		writeErr(w, http.StatusInternalServerError, "device lookup failed")
		return
	}
	usedTemp := false
	usedRecovery := false
	if !verifyAndConsumeTOTP(s.store, u.UserID, u.TotpSecret, req.Code, time.Now()) {
		usedTemp = s.store.ConsumeTempTotpCode(u.UserID, strings.TrimSpace(req.Code))
		if !usedTemp {
			if ok, recErr := s.store.ConsumeTOTPRecoveryCode(u.UserID, auth.HashString(normalizeRecoveryCode(req.Code)), time.Now().Unix()); recErr == nil && ok {
				usedRecovery = true
				s.auditLog(r, u.UserID, u.Role, "auth.totp_recovery_used", u.UserID, "ok", "device="+req.DeviceID)
			}
		}
		if !usedTemp && !usedRecovery {
			s.auth.RecordFailure(ip, req.Username)
			s.auditLog(r, u.UserID, u.Role, "auth.login_totp", u.Username, "failed", "invalid_code")
			writeErr(w, http.StatusUnauthorized, "invalid or already used totp code")
			return
		}
	}
	if !usedRecovery {
		s.auditLog(r, u.UserID, u.Role, "auth.login_totp", u.Username, "ok", "device="+req.DeviceID)
	}
	wasVerified := u.TotpVerified
	if !wasVerified && !usedRecovery {
		if err := s.store.MarkTotpVerified(u.UserID); err != nil {
			writeErr(w, http.StatusInternalServerError, "db error")
			return
		}
	}
	now := time.Now().Unix()
	if err := s.store.UpsertDevice(store.Device{
		DeviceID:     req.DeviceID,
		UserID:       u.UserID,
		DeviceName:   req.DeviceName,
		PushPlatform: "none",
		CreatedAt:    now,
		LastSeenAt:   now,
	}); err != nil {
		if errors.Is(err, store.ErrConflict) {
			writeErr(w, http.StatusForbidden, "device is not available for this account")
		} else {
			writeErr(w, http.StatusInternalServerError, "device upsert failed")
		}
		return
	}

	rawTok, tokHash, err := auth.NewToken()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "token error")
		return
	}
	exp := time.Now().Add(auth.SessionTTL).Unix()
	if err := s.store.CreateSession(tokHash, u.UserID, req.DeviceID, exp); err != nil {
		writeErr(w, http.StatusInternalServerError, "session error")
		return
	}

	s.auth.ClearAccountFailures(u.Username)
	if !wasVerified && u.Role != "admin" {
		// Only admins distribute sealed room keys; do not trigger key-grant events on non-admin clients.
		s.hub.BroadcastAdminEvent("room.member_joined", map[string]any{
			"user_id":         u.UserID,
			"username":        u.Username,
			"identity_pubkey": base64.RawURLEncoding.EncodeToString(u.IdentityPubkey),
		}, "")
		s.hub.BroadcastEvent("room.members_changed", map[string]any{
			"user_id":  u.UserID,
			"username": u.Username,
		}, "")
	}

	response := map[string]any{
		"user_id":             u.UserID,
		"username":            u.Username,
		"role":                u.Role,
		"device_id":           req.DeviceID,
		"session_token":       rawTok,
		"expires_at":          exp,
		"enc_key_bundle":      u.EncKeyBundle,
		"kdf_salt":            u.KdfSalt,
		"bundle_version":      u.BundleVersion,
		"totp_reset_required": usedTemp || s.store.GetUserTotpResetRequired(u.UserID),
	}
	if u.BundleVersion < 2 {
		response["sync_key"] = u.SyncKey
	}
	writeJSON(w, http.StatusOK, response)
}

func (s *Server) handleLoginTotp(w http.ResponseWriter, r *http.Request) {
	ip := auth.ClientIP(r)
	if !s.auth.CheckRateLimit(ip) {
		writeAuthFailureRateLimit(w)
		return
	}
	var req struct {
		Username     string `json:"username"`
		DeviceID     string `json:"device_id"`
		DeviceName   string `json:"device_name"`
		Code         string `json:"code"`
		CaptchaGrant string `json:"captcha_grant"`
	}
	if err := decodeJSONBody(w, r, &req, 64*1024); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	if !s.allowAuthAttempt(w, ip, "login") || !s.requireCaptcha(w, r, ip, req.Username, req.DeviceID, "login", req.CaptchaGrant) {
		return
	}
	u, err := s.store.GetUserByUsername(strings.TrimSpace(req.Username))
	if err != nil || u.Disabled || u.IsBot || !u.TotpVerified {
		s.auth.RecordFailure(ip, req.Username)
		writeErr(w, http.StatusUnauthorized, "invalid credentials or totp not verified")
		return
	}
	if req.DeviceID == "" {
		req.DeviceID = uuid.NewString()
	}
	if req.DeviceName == "" {
		req.DeviceName = "Web Browser"
	}
	if dev, devErr := s.store.GetDevice(req.DeviceID); devErr == nil {
		if dev.UserID != u.UserID || dev.Revoked {
			writeErr(w, http.StatusForbidden, "device is not available for this account")
			return
		}
	} else if !errors.Is(devErr, store.ErrNotFound) {
		writeErr(w, http.StatusInternalServerError, "device lookup failed")
		return
	}
	usedTemp := false
	usedRecovery := false
	if !verifyAndConsumeTOTP(s.store, u.UserID, u.TotpSecret, req.Code, time.Now()) {
		usedTemp = s.store.ConsumeTempTotpCode(u.UserID, strings.TrimSpace(req.Code))
		if !usedTemp {
			if ok, recErr := s.store.ConsumeTOTPRecoveryCode(u.UserID, auth.HashString(normalizeRecoveryCode(req.Code)), time.Now().Unix()); recErr == nil && ok {
				usedRecovery = true
				s.auditLog(r, u.UserID, u.Role, "auth.totp_recovery_used", u.UserID, "ok", "device="+req.DeviceID)
			}
		}
		if !usedTemp && !usedRecovery {
			s.auth.RecordFailure(ip, req.Username)
			s.auditLog(r, u.UserID, u.Role, "auth.login_totp", u.Username, "failed", "invalid_code")
			writeErr(w, http.StatusUnauthorized, "invalid or already used totp code")
			return
		}
	}
	if !usedRecovery {
		s.auditLog(r, u.UserID, u.Role, "auth.login_totp", u.Username, "ok", "device="+req.DeviceID)
	}
	now := time.Now().Unix()
	if err := s.store.UpsertDevice(store.Device{
		DeviceID:     req.DeviceID,
		UserID:       u.UserID,
		DeviceName:   req.DeviceName,
		PushPlatform: "none",
		CreatedAt:    now,
		LastSeenAt:   now,
	}); err != nil {
		if errors.Is(err, store.ErrConflict) {
			writeErr(w, http.StatusForbidden, "device is not available for this account")
		} else {
			writeErr(w, http.StatusInternalServerError, "device upsert failed")
		}
		return
	}

	rawTok, tokHash, err := auth.NewToken()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "token error")
		return
	}
	exp := time.Now().Add(auth.SessionTTL).Unix()
	if err := s.store.CreateSession(tokHash, u.UserID, req.DeviceID, exp); err != nil {
		writeErr(w, http.StatusInternalServerError, "session error")
		return
	}

	s.auth.ClearAccountFailures(u.Username)
	response := map[string]any{
		"user_id":             u.UserID,
		"username":            u.Username,
		"role":                u.Role,
		"device_id":           req.DeviceID,
		"session_token":       rawTok,
		"expires_at":          exp,
		"enc_key_bundle":      u.EncKeyBundle,
		"kdf_salt":            u.KdfSalt,
		"bundle_version":      u.BundleVersion,
		"totp_reset_required": usedTemp || s.store.GetUserTotpResetRequired(u.UserID),
	}
	if u.BundleVersion < 2 {
		response["sync_key"] = u.SyncKey
	}
	writeJSON(w, http.StatusOK, response)
}

func (s *Server) handlePrelogin(w http.ResponseWriter, r *http.Request) {
	ip := auth.ClientIP(r)
	if !s.auth.CheckRateLimit(ip) {
		writeAuthFailureRateLimit(w)
		return
	}
	username := strings.TrimSpace(r.URL.Query().Get("username"))
	if !s.allowAuthAttempt(w, ip, "prelogin") {
		return
	}
	u, err := s.store.GetUserByUsername(username)
	if err != nil || u.Disabled || u.IsBot {
		s.auth.RecordFailure(ip, username)
		writeErr(w, http.StatusNotFound, "user not found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"user_id":        u.UserID,
		"kdf_salt":       u.KdfSalt,
		"enc_key_bundle": u.EncKeyBundle,
		"bundle_version": u.BundleVersion,
	})
}

func (s *Server) revokeLogoutTickets(userID, deviceID string, revoked map[string]struct{}) {
	s.auth.RevokeWebSocketTicketsForSessions(userID, deviceID, revoked)
}

func (s *Server) applyLogoutEffects(userID, deviceID string, revoked map[string]struct{}) {
	s.revokeLogoutTickets(userID, deviceID, revoked)
	s.hub.DisconnectRevokedSessions(userID, deviceID, revoked)
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	userID, _ := r.Context().Value(ctxUserID).(string)
	deviceID, _ := r.Context().Value(ctxDeviceID).(string)
	if userID == "" || deviceID == "" {
		writeErr(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	authorization := r.Header.Get("Authorization")
	if !strings.HasPrefix(authorization, "Bearer ") {
		writeErr(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	token := strings.TrimSpace(strings.TrimPrefix(authorization, "Bearer "))
	if token == "" {
		writeErr(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	revoked, err := s.store.RevokeDeviceSessionsForSession(auth.HashString(token), userID, deviceID, time.Now().Unix())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "session revocation failed")
		return
	}
	if len(revoked) == 0 {
		writeErr(w, http.StatusUnauthorized, "session already revoked")
		return
	}
	s.applyLogoutEffects(userID, deviceID, revoked)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleChallenge(w http.ResponseWriter, r *http.Request) {
	ip := auth.ClientIP(r)
	if !s.auth.CheckRateLimit(ip) {
		writeAuthFailureRateLimit(w)
		return
	}
	if !s.allowAuthAttempt(w, ip, "login_challenge") {
		return
	}
	if !s.auth.AllowChallenge(ip) {
		writeAuthFailureRateLimit(w)
		return
	}
	var req struct {
		Username string `json:"username"`
		DeviceID string `json:"device_id"`
	}
	if err := decodeJSONBody(w, r, &req, 64*1024); err != nil || req.Username == "" || req.DeviceID == "" {
		if err != nil {
			writeJSONDecodeError(w, err)
		} else {
			writeErr(w, http.StatusBadRequest, "username and device_id required")
		}
		return
	}
	ch, err := s.auth.NewChallenge(strings.TrimSpace(req.Username), req.DeviceID)
	if errors.Is(err, auth.ErrChallengeCapacity) {
		writeErr(w, http.StatusTooManyRequests, "too many outstanding challenges")
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "challenge error")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"challenge":  ch.Nonce,
		"expires_at": ch.ExpiresAt.Unix(),
	})
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	ip := auth.ClientIP(r)
	if !s.auth.CheckRateLimit(ip) {
		writeAuthFailureRateLimit(w)
		return
	}
	var req struct {
		Username     string `json:"username"`
		DeviceID     string `json:"device_id"`
		DeviceName   string `json:"device_name"`
		Challenge    string `json:"challenge"`
		Timestamp    int64  `json:"timestamp"`
		Signature    string `json:"signature"`
		CaptchaGrant string `json:"captcha_grant"`
	}
	if err := decodeJSONBody(w, r, &req, 64*1024); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	if !s.allowAuthAttempt(w, ip, "login") || !s.requireCaptcha(w, r, ip, req.Username, req.DeviceID, "login", req.CaptchaGrant) {
		return
	}
	ch, err := s.auth.ConsumeChallenge(req.Challenge)
	if err != nil || ch.Username != strings.TrimSpace(req.Username) || ch.DeviceID != req.DeviceID {
		s.auth.RecordFailure(ip, req.Username)
		writeErr(w, http.StatusUnauthorized, "invalid challenge")
		return
	}
	if abs64(time.Now().Unix()-req.Timestamp) > 60 {
		s.auth.RecordFailure(ip, req.Username)
		writeErr(w, http.StatusUnauthorized, "timestamp skew")
		return
	}
	u, err := s.store.GetUserByUsername(ch.Username)
	if err != nil || u.Disabled || u.IsBot {
		s.auth.RecordFailure(ip, req.Username)
		writeErr(w, http.StatusUnauthorized, "invalid credentials")
		return
	}
	msg := fmt.Sprintf("%s|%s|%d", req.Challenge, req.DeviceID, req.Timestamp)
	if !auth.VerifyEd25519(u.AuthPubkey, []byte(msg), req.Signature) {
		s.auth.RecordFailure(ip, req.Username)
		writeErr(w, http.StatusUnauthorized, "invalid signature")
		return
	}

	if req.DeviceName == "" {
		req.DeviceName = "Device"
	}
	now := time.Now().Unix()
	dev, devErr := s.store.GetDevice(req.DeviceID)
	if errors.Is(devErr, store.ErrNotFound) {
		s.auth.RecordFailure(ip, req.Username)
		writeErr(w, http.StatusUnauthorized, "device not registered; use TOTP verification")
		return
	}
	if devErr != nil {
		writeErr(w, http.StatusInternalServerError, "device lookup failed")
		return
	}
	if dev.UserID != u.UserID || dev.Revoked {
		writeErr(w, http.StatusForbidden, "device is not available for this account")
		return
	}
	if err := s.store.UpsertDevice(store.Device{
		DeviceID:     req.DeviceID,
		UserID:       u.UserID,
		DeviceName:   req.DeviceName,
		PushPlatform: "none",
		CreatedAt:    now,
		LastSeenAt:   now,
	}); err != nil {
		if errors.Is(err, store.ErrConflict) {
			writeErr(w, http.StatusForbidden, "device is not available for this account")
		} else {
			writeErr(w, http.StatusInternalServerError, "device upsert failed")
		}
		return
	}

	rawTok, tokHash, err := auth.NewToken()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "token error")
		return
	}
	exp := time.Now().Add(auth.SessionTTL).Unix()
	if err := s.store.CreateSession(tokHash, u.UserID, req.DeviceID, exp); err != nil {
		writeErr(w, http.StatusInternalServerError, "session error")
		return
	}

	s.auth.ClearAccountFailures(u.Username)
	writeJSON(w, http.StatusOK, map[string]any{
		"user_id":       u.UserID,
		"username":      u.Username,
		"role":          u.Role,
		"device_id":     req.DeviceID,
		"session_token": rawTok,
		"expires_at":    exp,
	})
}

func (s *Server) handleCreateInvite(w http.ResponseWriter, r *http.Request) {
	role, _ := r.Context().Value(ctxRole).(string)
	userID, _ := r.Context().Value(ctxUserID).(string)
	if role != "admin" {
		writeErr(w, http.StatusForbidden, "admin only")
		return
	}
	active, err := s.store.UserCount()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "db error")
		return
	}
	if active >= s.cfg.MaxUsers {
		writeErr(w, http.StatusForbidden, "user limit reached")
		return
	}
	code, hash, err := auth.NewInviteCode()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "invite error")
		return
	}
	exp := time.Now().Add(24 * time.Hour).Unix()
	if err := s.store.CreateInvite(hash, userID, "member", exp); err != nil {
		writeErr(w, http.StatusInternalServerError, "db error")
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"invite_code": code,
		"expires_at":  exp,
	})
}

func (s *Server) handleUpdateBundle(w http.ResponseWriter, r *http.Request) {
	userID, _ := r.Context().Value(ctxUserID).(string)
	var req struct {
		EncKeyBundle  string `json:"enc_key_bundle"`
		BundleVersion int    `json:"bundle_version"`
	}
	if err := decodeJSONBody(w, r, &req, 1<<20); err != nil || req.EncKeyBundle == "" {
		if err != nil {
			writeJSONDecodeError(w, err)
		} else {
			writeErr(w, http.StatusBadRequest, "enc_key_bundle required")
		}
		return
	}
	if req.BundleVersion == 0 {
		req.BundleVersion = 1 // Legacy clients can update only legacy accounts.
	}
	if req.BundleVersion != 1 && req.BundleVersion != 2 {
		writeErr(w, http.StatusBadRequest, "unsupported bundle version")
		return
	}
	if err := s.store.UpdateUserBundleVersion(userID, req.EncKeyBundle, req.BundleVersion); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, http.StatusConflict, "bundle version cannot be downgraded or account is missing")
		} else {
			writeErr(w, http.StatusInternalServerError, "db error")
		}
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleDeleteUser(w http.ResponseWriter, r *http.Request) {
	role, _ := r.Context().Value(ctxRole).(string)
	requesterID, _ := r.Context().Value(ctxUserID).(string)
	if role != "admin" {
		writeErr(w, http.StatusForbidden, "admin only")
		return
	}
	targetID := r.PathValue("id")
	if targetID == "" || targetID == requesterID {
		writeErr(w, http.StatusBadRequest, "cannot delete self")
		return
	}
	if err := s.store.DisableUser(targetID); err != nil {
		switch {
		case errors.Is(err, store.ErrNotFound):
			writeErr(w, http.StatusNotFound, "user not found")
		case errors.Is(err, store.ErrLastAdmin):
			writeErr(w, http.StatusConflict, "cannot disable the last active admin")
		default:
			writeErr(w, http.StatusInternalServerError, "db error")
		}
		return
	}
	s.auth.RevokeWebSocketTicketsForUser(targetID)
	s.hub.DisconnectUser(targetID)
	s.hub.BroadcastEvent("room.member_removed", map[string]any{"user_id": targetID}, "")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleListDevices(w http.ResponseWriter, r *http.Request) {
	userID, _ := r.Context().Value(ctxUserID).(string)
	currentDeviceID, _ := r.Context().Value(ctxDeviceID).(string)
	devs, err := s.store.ListActiveUserDevices(userID, time.Now().Unix())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "db error")
		return
	}
	for i := range devs {
		devs[i].IsCurrent = devs[i].DeviceID == currentDeviceID
	}
	writeJSON(w, http.StatusOK, map[string]any{"devices": devs})
}

func (s *Server) handleDeleteDevice(w http.ResponseWriter, r *http.Request) {
	userID, _ := r.Context().Value(ctxUserID).(string)
	did := r.PathValue("id")
	if err := s.store.RevokeDevice(userID, did); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, http.StatusNotFound, "device not found")
			return
		}
		writeErr(w, http.StatusInternalServerError, "db error")
		return
	}
	s.auth.RevokeWebSocketTicketsForDevice(userID, did)
	s.hub.DisconnectDevice(did)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleAdminResetTotp(w http.ResponseWriter, r *http.Request) {
	role, _ := r.Context().Value(ctxRole).(string)
	if role != "admin" {
		writeErr(w, http.StatusForbidden, "admin only")
		return
	}
	targetID := r.PathValue("id")
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	num := (uint32(b[0])<<24 | uint32(b[1])<<16 | uint32(b[2])<<8 | uint32(b[3])) % 1000000
	tempCode := fmt.Sprintf("%06d", num)
	if err := s.store.SetTempTotpCode(targetID, tempCode); err != nil {
		writeErr(w, http.StatusInternalServerError, "failed to reset totp")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"temp_code": tempCode})
}

func (s *Server) handleSetupMyTotp(w http.ResponseWriter, r *http.Request) {
	userID, _ := r.Context().Value(ctxUserID).(string)
	u, err := s.store.GetUserByID(userID)
	if err != nil {
		writeErr(w, http.StatusNotFound, "user not found")
		return
	}
	secret, err := totp.GenerateSecret()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "totp gen failed")
		return
	}
	uri := totp.OtpauthURI("HyperCord", u.Username, secret)
	writeJSON(w, http.StatusOK, map[string]any{
		"totp_secret": secret,
		"otpauth_uri": uri,
	})
}

func (s *Server) handleConfirmMyTotp(w http.ResponseWriter, r *http.Request) {
	userID, _ := r.Context().Value(ctxUserID).(string)
	var req struct {
		Secret string `json:"totp_secret"`
		Code   string `json:"code"`
	}
	if err := decodeJSONBody(w, r, &req, 16*1024); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	if req.Secret == "" || req.Code == "" {
		writeErr(w, http.StatusBadRequest, "totp_secret and code required")
		return
	}
	if !totp.Verify(req.Secret, strings.TrimSpace(req.Code), time.Now()) {
		writeErr(w, http.StatusBadRequest, "invalid totp code")
		return
	}
	if err := s.store.UpdateUserTotpSecret(userID, req.Secret); err != nil {
		writeErr(w, http.StatusInternalServerError, "failed to save totp")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
