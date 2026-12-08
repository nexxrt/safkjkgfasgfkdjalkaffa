package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
)

// UserPermissions defines granular per-user capabilities configurable by an admin.
// Admins always resolve to all permissions enabled.
// Members default to legacy member behavior unless explicitly overridden in users.permissions_json.
type UserPermissions struct {
	CanCreateChannels       bool `json:"can_create_channels"`
	CanDeleteAnyMessages    bool `json:"can_delete_any_messages"`
	CanEditOwnMessages      bool `json:"can_edit_own_messages"`
	CanDeleteOwnMessages    bool `json:"can_delete_own_messages"`
	CanPinMessages          bool `json:"can_pin_messages"`
	CanUploadFiles          bool `json:"can_upload_files"`
	CanManageKanban         bool `json:"can_manage_kanban"`
	CanUseWhiteboard        bool `json:"can_use_whiteboard"`
	CanUseVoice             bool `json:"can_use_voice"`
	CanUseP2PCalls          bool `json:"can_use_p2p_calls"`
	CanTriggerFX            bool `json:"can_trigger_fx"`
	CanUseSharedMedia       bool `json:"can_use_shared_media"`
	CanInstallClientPlugins bool `json:"can_install_client_plugins"`
}

var validPermissionKeys = map[string]struct{}{
	"can_create_channels":        {},
	"can_delete_any_messages":    {},
	"can_edit_own_messages":      {},
	"can_delete_own_messages":    {},
	"can_pin_messages":           {},
	"can_upload_files":           {},
	"can_manage_kanban":          {},
	"can_use_whiteboard":         {},
	"can_use_voice":              {},
	"can_use_p2p_calls":          {},
	"can_trigger_fx":             {},
	"can_use_shared_media":       {},
	"can_install_client_plugins": {},
}

func DefaultUserPermissions(role string) UserPermissions {
	if role == "admin" {
		return UserPermissions{
			CanCreateChannels:       true,
			CanDeleteAnyMessages:    true,
			CanEditOwnMessages:      true,
			CanDeleteOwnMessages:    true,
			CanPinMessages:          true,
			CanUploadFiles:          true,
			CanManageKanban:         true,
			CanUseWhiteboard:        true,
			CanUseVoice:             true,
			CanUseP2PCalls:          true,
			CanTriggerFX:            true,
			CanUseSharedMedia:       true,
			CanInstallClientPlugins: true,
		}
	}
	return UserPermissions{
		CanCreateChannels:       false,
		CanDeleteAnyMessages:    false,
		CanEditOwnMessages:      true,
		CanDeleteOwnMessages:    true,
		CanPinMessages:          true,
		CanUploadFiles:          true,
		CanManageKanban:         true,
		CanUseWhiteboard:        true,
		CanUseVoice:             true,
		CanUseP2PCalls:          true,
		CanTriggerFX:            true,
		CanUseSharedMedia:       true,
		CanInstallClientPlugins: true,
	}
}

func ResolveUserPermissions(role, rawJSON string) UserPermissions {
	p := DefaultUserPermissions(role)
	if role == "admin" || rawJSON == "" || rawJSON == "{}" {
		return p
	}
	var overrides map[string]bool
	if err := json.Unmarshal([]byte(rawJSON), &overrides); err != nil {
		return p
	}
	for k, v := range overrides {
		switch k {
		case "can_create_channels":
			p.CanCreateChannels = v
		case "can_delete_any_messages":
			p.CanDeleteAnyMessages = v
		case "can_edit_own_messages":
			p.CanEditOwnMessages = v
		case "can_delete_own_messages":
			p.CanDeleteOwnMessages = v
		case "can_pin_messages":
			p.CanPinMessages = v
		case "can_upload_files":
			p.CanUploadFiles = v
		case "can_manage_kanban":
			p.CanManageKanban = v
		case "can_use_whiteboard":
			p.CanUseWhiteboard = v
		case "can_use_voice":
			p.CanUseVoice = v
		case "can_use_p2p_calls":
			p.CanUseP2PCalls = v
		case "can_trigger_fx":
			p.CanTriggerFX = v
		case "can_use_shared_media":
			p.CanUseSharedMedia = v
		case "can_install_client_plugins":
			p.CanInstallClientPlugins = v
		}
	}
	return p
}

// ValidatePermissionsMap rejects unknown permission keys so callers fail closed.
func ValidatePermissionsMap(patch map[string]bool) error {
	for k := range patch {
		if _, ok := validPermissionKeys[k]; !ok {
			return fmt.Errorf("unknown permission key: %s", k)
		}
	}
	return nil
}

// UpdateUserPermissions merges validated permission overrides into users.permissions_json
// for a human user account and returns the updated User with resolved Permissions.
func (s *Store) UpdateUserPermissions(userID string, patch map[string]bool) (User, error) {
	return s.UpdateUserAuthority(userID, nil, patch)
}

// UpdateUserAuthority applies a role change and permission overrides in one
// transaction and returns the committed authority snapshot. Caller authorization
// remains the responsibility of the calling operation.
func (s *Store) UpdateUserAuthority(userID string, role *string, patch map[string]bool) (User, error) {
	if role != nil && *role != "admin" && *role != "member" {
		return User{}, ErrConflict
	}
	if err := ValidatePermissionsMap(patch); err != nil {
		return User{}, fmt.Errorf("%w: %v", ErrConflict, err)
	}
	tx, err := s.DB.Begin()
	if err != nil {
		return User{}, err
	}
	defer func() { _ = tx.Rollback() }()
	if role != nil {
		if err := updateUserRoleTx(tx, userID, *role); err != nil {
			return User{}, err
		}
	}
	if role == nil || len(patch) != 0 {
		if err := updateUserPermissionsTx(tx, userID, patch); err != nil {
			return User{}, err
		}
	}
	updated, err := getUserByID(tx, userID)
	if err != nil {
		return User{}, err
	}
	if err := tx.Commit(); err != nil {
		return User{}, err
	}
	return updated, nil
}

func updateUserPermissionsTx(tx *sql.Tx, userID string, patch map[string]bool) error {
	var existingJSON string
	var isBot int
	if err := tx.QueryRow(`SELECT permissions_json, is_bot FROM users WHERE user_id = ?`, userID).Scan(&existingJSON, &isBot); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		return err
	}
	if isBot != 0 {
		return ErrConflict
	}
	merged := make(map[string]bool)
	if existingJSON != "" && existingJSON != "{}" {
		if err := json.Unmarshal([]byte(existingJSON), &merged); err != nil {
			return err
		}
		if merged == nil {
			merged = make(map[string]bool)
		}
	}
	for k, v := range patch {
		merged[k] = v
	}
	encoded, err := json.Marshal(merged)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE users SET permissions_json = ? WHERE user_id = ?`, string(encoded), userID); err != nil {
		return err
	}
	return nil
}
