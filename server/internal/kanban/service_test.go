package kanban_test

import (
	"errors"
	"path/filepath"
	"sync"
	"testing"

	"hypercord/server/internal/kanban"
	"hypercord/server/internal/store"
)

func TestKanbanServiceSingleOwnerLifecycle(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "kanban.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	if err := st.CreateUserAndDevice(store.User{
		UserID:         "u-alice",
		Username:       "alice",
		Role:           "admin",
		AuthPubkey:     make([]byte, 32),
		IdentityPubkey: make([]byte, 32),
	}, store.Device{
		DeviceID:   "dev-alice",
		UserID:     "u-alice",
		DeviceName: "desktop",
	}, nil); err != nil {
		t.Fatalf("create user: %v", err)
	}

	var mu sync.Mutex
	var events []string
	enabled := true

	svc := kanban.NewService(st, func(eventType string, payload map[string]any) {
		mu.Lock()
		defer mu.Unlock()
		act, _ := payload["action"].(string)
		events = append(events, eventType+":"+act)
	}, func() bool { return enabled })

	created, err := svc.CreateTask("u-alice", kanban.CreateTaskInput{
		Title:       "Vertical slice task",
		Description: "Single owner verification",
		ColumnID:    "todo",
		Priority:    "high",
		AssigneeRef: "@alice",
		Tags:        []string{"arch-03", "arch-03"},
		StrictEnums: true,
	})
	if err != nil {
		t.Fatalf("CreateTask failed: %v", err)
	}
	if created.AssigneeID != "u-alice" {
		t.Fatalf("expected @alice -> u-alice, got %q", created.AssigneeID)
	}
	if len(created.Tags) != 1 || created.Tags[0] != "arch-03" {
		t.Fatalf("expected deduplicated tags, got %#v", created.Tags)
	}

	moved, err := svc.MoveTask("u-alice", created.TaskID, "in_progress", nil)
	if err != nil {
		t.Fatalf("MoveTask failed: %v", err)
	}
	if moved.ColumnID != "in_progress" {
		t.Fatalf("expected in_progress, got %q", moved.ColumnID)
	}

	// Disable module -> every operation must fail closed with ErrModuleDisabled.
	enabled = false
	if _, err := svc.ListTasks(kanban.ListFilter{}); !errors.Is(err, kanban.ErrModuleDisabled) {
		t.Fatalf("expected ErrModuleDisabled on ListTasks, got %v", err)
	}
	if _, err := svc.CreateTask("u-alice", kanban.CreateTaskInput{Title: "blocked"}); !errors.Is(err, kanban.ErrModuleDisabled) {
		t.Fatalf("expected ErrModuleDisabled on CreateTask, got %v", err)
	}
	if _, err := svc.GetTask(created.TaskID); !errors.Is(err, kanban.ErrModuleDisabled) {
		t.Fatalf("expected ErrModuleDisabled on GetTask, got %v", err)
	}

	// Re-enable -> persisted task and audit history remain intact.
	enabled = true
	res, err := svc.ListTasks(kanban.ListFilter{})
	if err != nil {
		t.Fatalf("ListTasks after re-enable: %v", err)
	}
	if res.Total != 1 || res.Tasks[0].TaskID != created.TaskID || res.Columns["in_progress"] != 1 {
		t.Fatalf("unexpected ListResult after re-enable: %+v", res)
	}
	auditEvents, _, latestID, err := svc.ListEvents(0, created.TaskID, 20)
	if err != nil || len(auditEvents) != 2 || latestID == 0 {
		t.Fatalf("expected 2 audit events, got %d (latest=%d, err=%v)", len(auditEvents), latestID, err)
	}

	mu.Lock()
	gotBroadcasts := append([]string(nil), events...)
	mu.Unlock()
	if len(gotBroadcasts) != 2 || gotBroadcasts[0] != "kanban.updated:create" || gotBroadcasts[1] != "kanban.updated:update" {
		t.Fatalf("unexpected broadcasts: %#v", gotBroadcasts)
	}
}
