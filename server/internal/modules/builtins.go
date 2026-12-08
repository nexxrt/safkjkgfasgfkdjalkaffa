package modules

const (
	// Package metadata is independent of product release compatibility.
	bundledModuleVersion = "2.0.0"

	BuiltinWhiteboardID = "builtin.whiteboard"
	BuiltinKanbanID     = "builtin.kanban"
	BuiltinMCPID        = "builtin.mcp"
	BuiltinTamagotchiID = "builtin.tamagotchi"

	// PluginSoundpadID is the official removable Soundpad plugin ID (migrated from legacy builtin.soundpad).
	PluginSoundpadID = "plugin.soundpad"
	// BuiltinSoundpadID is kept only as a legacy migration alias for pre-v2.3.0 databases.
	BuiltinSoundpadID = "builtin.soundpad"
)

// BuiltinManifests returns the canonical manifests for HyperCord's four core built-in hybrid modules.
// Built-ins are preinstalled, enabled by default, toggleable by admins, and protected from deletion.
func BuiltinManifests() []Manifest {
	minRefresh := float64(3)
	maxRefresh := float64(60)
	return []Manifest{
		{
			ID:             BuiltinWhiteboardID,
			Name:           "Доска (Whiteboard)",
			Version:        bundledModuleVersion,
			Description:    "Совместная бесконечная доска для схем, заметок и рисунков в реальном времени.",
			Kind:           KindHybrid,
			Builtin:        true,
			APIVersion:     CoreAPIVersion,
			MinCoreVersion: bundledModuleVersion,
			Author:         "HyperCord Core",
			Icon:           "board",
			Category:       "collaboration",
			Permissions: []Permission{
				PermEventsSubscribe,
				PermEventsEmit,
				PermFilesWrite,
				PermUIRail,
				PermUICommandPalette,
				PermServerRoutes,
				PermServerWS,
				PermStorageModule,
			},
			Entrypoints: Entrypoints{
				Client: &ClientEntrypoint{
					Slot:        "modal",
					ViewType:    "builtin",
					BuiltinView: "whiteboard",
					Title:       "Доска (Whiteboard)",
				},
				Server: &ServerEntrypoint{
					Routes:   []string{"/api/whiteboard"},
					WSEvents: []string{"wb.upsert", "wb.delete", "wb.clear", "wb.cursor", "board.draw", "board.clear"},
					Actions:  []string{"status", "boards.list", "board.get"},
				},
			},
			SettingsSchema: []SettingField{
				{Key: "show_cursors", Type: "boolean", Label: "Показывать курсоры участников", Default: true},
				{Key: "default_board", Type: "string", Label: "Доска по умолчанию", Default: "default"},
			},
		},
		{
			ID:             BuiltinKanbanID,
			Name:           "Задачи (Kanban)",
			Version:        bundledModuleVersion,
			Description:    "Командная Kanban-доска с комментариями, чек-листами, дедлайнами и E2EE-вложениями.",
			Kind:           KindHybrid,
			Builtin:        true,
			APIVersion:     CoreAPIVersion,
			MinCoreVersion: bundledModuleVersion,
			Author:         "HyperCord Core",
			Icon:           "check",
			Category:       "collaboration",
			Permissions: []Permission{
				PermEventsSubscribe,
				PermEventsEmit,
				PermFilesRead,
				PermFilesWrite,
				PermUIRail,
				PermUICommandPalette,
				PermUIMessageAction,
				PermServerRoutes,
				PermServerWS,
				PermStorageModule,
			},
			Entrypoints: Entrypoints{
				Client: &ClientEntrypoint{
					Slot:        "modal",
					ViewType:    "builtin",
					BuiltinView: "kanban",
					Title:       "Задачи (Kanban)",
				},
				Server: &ServerEntrypoint{
					Routes:   []string{"/api/kanban", "/api/kanban/{id}", "/api/kanban/{id}/comments"},
					WSEvents: []string{"kanban.updated"},
					Actions:  []string{"status", "tasks.list"},
				},
			},
			SettingsSchema: []SettingField{
				{Key: "show_overdue_badges", Type: "boolean", Label: "Подсвечивать просроченные дедлайны", Default: true},
			},
		},
		{
			ID:             BuiltinMCPID,
			Name:           "MCP Server и боты",
			Version:        bundledModuleVersion,
			Description:    "Zero-Knowledge E2EE MCP-сервер (Streamable HTTP + stdio) и управление ботами.",
			Kind:           KindHybrid,
			Builtin:        true,
			APIVersion:     CoreAPIVersion,
			MinCoreVersion: bundledModuleVersion,
			Author:         "HyperCord Core",
			Icon:           "puzzle",
			Category:       "integration",
			Permissions: []Permission{
				PermEventsSubscribe,
				PermEventsEmit,
				PermChannelsRead,
				PermChannelsWrite,
				PermMessagesRead,
				PermMessagesWrite,
				PermFilesRead,
				PermUISettingsTab,
				PermUICommandPalette,
				PermServerRoutes,
				PermServerWS,
				PermMCPTools,
			},
			Entrypoints: Entrypoints{
				Client: &ClientEntrypoint{
					Slot:        "settings_tab",
					ViewType:    "builtin",
					BuiltinView: "mcp",
					Title:       "MCP и боты",
				},
				Server: &ServerEntrypoint{
					Routes:  []string{"/mcp", "/api/admin/mcp-keys", "/api/bots", "/api/mcp/ws-ticket"},
					Actions: []string{"status"},
				},
			},
			SettingsSchema: []SettingField{
				{Key: "auto_grant_room_keys", Type: "boolean", Label: "Автоматически выдавать эпохи ключей ботам", Default: true},
			},
		},
		{
			ID:             BuiltinTamagotchiID,
			Name:           "Тамагочи и монитор",
			Version:        bundledModuleVersion,
			Description:    "Живой питомец-монитор сервера: графики RTT, доступности, потерь пакетов, версии и SSH.",
			Kind:           KindHybrid,
			Builtin:        true,
			APIVersion:     CoreAPIVersion,
			MinCoreVersion: bundledModuleVersion,
			Author:         "HyperCord Core",
			Icon:           "tune",
			Category:       "monitoring",
			Permissions: []Permission{
				PermEventsSubscribe,
				PermTelemetryRead,
				PermUIRail,
				PermUICommandPalette,
				PermStorageModule,
			},
			Entrypoints: Entrypoints{
				Client: &ClientEntrypoint{
					Slot:        "widget",
					ViewType:    "builtin",
					BuiltinView: "tamagotchi",
					Title:       "Монитор сервера",
				},
				Server: &ServerEntrypoint{
					Actions: []string{"status", "metrics.snapshot"},
				},
			},
			SettingsSchema: []SettingField{
				{Key: "poll_interval_sec", Type: "number", Label: "Период опроса (сек)", Default: float64(5), Min: &minRefresh, Max: &maxRefresh},
				{Key: "show_ssh_counter", Type: "boolean", Label: "Показывать счётчик SSH-попыток", Default: true},
			},
		},
	}
}

// SoundpadManifest returns the canonical manifest for HyperCord's removable Soundpad plugin.
func SoundpadManifest() Manifest {
	return Manifest{
		ID:             PluginSoundpadID,
		Name:           "Soundpad (Звуки)",
		Version:        bundledModuleVersion,
		Description:    "Общие звуковые эффекты и загружаемые аудио-сэмплы для комнаты и звонков.",
		Kind:           KindHybrid,
		Builtin:        false,
		APIVersion:     CoreAPIVersion,
		MinCoreVersion: bundledModuleVersion,
		Author:         "HyperCord",
		Icon:           "music",
		Category:       "collaboration",
		Permissions: []Permission{
			PermEventsSubscribe,
			PermEventsEmit,
			PermFilesRead,
			PermFilesWrite,
			PermUIRail,
			PermUICommandPalette,
			PermServerRoutes,
			PermServerWS,
			PermStorageModule,
		},
		Entrypoints: Entrypoints{
			Client: &ClientEntrypoint{
				Slot:        "modal",
				ViewType:    "builtin",
				BuiltinView: "soundpad",
				Title:       "Soundpad",
			},
			Server: &ServerEntrypoint{
				Routes:   []string{"/api/soundpad", "/api/soundpad/{id}"},
				WSEvents: []string{"soundpad.trigger"},
				Actions:  []string{"status", "sounds.list"},
			},
		},
		SettingsSchema: []SettingField{
			{Key: "allow_custom_uploads", Type: "boolean", Label: "Разрешить загрузку пользовательских звуков", Default: true},
		},
	}
}

// OptionalPreinstalledManifests returns first-party removable plugins seeded once on fresh servers.
// Once an admin uninstalls one of these plugins, Bootstrap will NOT re-install it across restarts.
func OptionalPreinstalledManifests() []Manifest {
	return []Manifest{SoundpadManifest()}
}
