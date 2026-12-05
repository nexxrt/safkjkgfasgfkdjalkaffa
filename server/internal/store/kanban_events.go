package store

import (
	"database/sql"
	"time"
)

// KanbanEvent captures an auditable mutation on a Kanban task.
type KanbanEvent struct {
	EventID     int64  `json:"event_id"`
	TaskID      string `json:"task_id"`
	Action      string `json:"action"`
	ActorUserID string `json:"actor_user_id"`
	BeforeJSON  string `json:"before_json,omitempty"`
	AfterJSON   string `json:"after_json,omitempty"`
	CreatedAt   int64  `json:"created_at"`
}

// RecordKanbanEvent appends an immutable Kanban history entry and returns its event_id.
func (s *Store) RecordKanbanEvent(ev KanbanEvent) (int64, error) {
	if ev.CreatedAt <= 0 {
		ev.CreatedAt = time.Now().Unix()
	}
	res, err := s.DB.Exec(
		`INSERT INTO kanban_events (task_id, action, actor_user_id, before_json, after_json, created_at)
		 VALUES (?, ?, ?, ?, ?, ?)`,
		ev.TaskID, ev.Action, ev.ActorUserID, ev.BeforeJSON, ev.AfterJSON, ev.CreatedAt,
	)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// ListKanbanEvents returns Kanban events strictly newer than afterID, optionally filtered by taskID.
func (s *Store) ListKanbanEvents(afterID int64, taskID string, limit int) ([]KanbanEvent, error) {
	if limit <= 0 || limit > 200 {
		limit = 100
	}
	var rows *sql.Rows
	var err error
	if taskID != "" {
		rows, err = s.DB.Query(
			`SELECT event_id, task_id, action, actor_user_id, before_json, after_json, created_at
			 FROM kanban_events
			 WHERE event_id > ? AND task_id = ?
			 ORDER BY event_id ASC
			 LIMIT ?`,
			afterID, taskID, limit,
		)
	} else {
		rows, err = s.DB.Query(
			`SELECT event_id, task_id, action, actor_user_id, before_json, after_json, created_at
			 FROM kanban_events
			 WHERE event_id > ?
			 ORDER BY event_id ASC
			 LIMIT ?`,
			afterID, limit,
		)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]KanbanEvent, 0)
	for rows.Next() {
		var ev KanbanEvent
		if err := rows.Scan(&ev.EventID, &ev.TaskID, &ev.Action, &ev.ActorUserID, &ev.BeforeJSON, &ev.AfterJSON, &ev.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, ev)
	}
	return out, rows.Err()
}

// LatestKanbanEventID returns the highest recorded kanban_events.event_id (0 if empty).
func (s *Store) LatestKanbanEventID() (int64, error) {
	var id sql.NullInt64
	if err := s.DB.QueryRow(`SELECT MAX(event_id) FROM kanban_events`).Scan(&id); err != nil {
		return 0, err
	}
	if !id.Valid {
		return 0, nil
	}
	return id.Int64, nil
}
