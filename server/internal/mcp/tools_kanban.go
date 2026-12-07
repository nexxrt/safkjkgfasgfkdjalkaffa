package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"hypercord/server/internal/store"
)

func (s *Server) recordKanbanMutation(actorUserID, action, taskID string, before, after *store.KanbanTask, ts int64) {
	var beforeJSON, afterJSON string
	if before != nil {
		if b, err := json.Marshal(before); err == nil {
			beforeJSON = string(b)
		}
	}
	if after != nil {
		if b, err := json.Marshal(after); err == nil {
			afterJSON = string(b)
		}
	}
	_, _ = s.store.RecordKanbanEvent(store.KanbanEvent{
		TaskID:      taskID,
		Action:      action,
		ActorUserID: actorUserID,
		BeforeJSON:  beforeJSON,
		AfterJSON:   afterJSON,
		CreatedAt:   ts,
	})
}

func validKanbanColumn(col string) bool {
	switch col {
	case "todo", "in_progress", "review", "done":
		return true
	default:
		return false
	}
}

func validKanbanPriority(prio string) bool {
	switch prio {
	case "low", "medium", "high":
		return true
	default:
		return false
	}
}

func (s *Server) resolveAssigneeRef(raw string) (string, error) {
	ref := strings.TrimSpace(raw)
	if ref == "" {
		return "", nil
	}
	if u, err := s.store.GetUserByUsernameOrID(ref); err == nil && !u.Disabled {
		return u.UserID, nil
	}
	return ref, nil
}

func (s *Server) registerKanbanTools() {
	s.registerTool(ToolDef{
		Name:          "kanban_list_tasks",
		ModuleID:      "builtin.kanban",
		Description:   "List Kanban tasks with optional filters by column, priority, assignee, or text search",
		RequiredScope: ScopeKanbanRead,
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"column_id":   map[string]any{"type": "string", "enum": []string{"todo", "in_progress", "review", "done"}},
				"priority":    map[string]any{"type": "string", "enum": []string{"low", "medium", "high"}},
				"assignee_id": map[string]any{"type": "string"},
				"search":      map[string]any{"type": "string"},
				"limit":       map[string]any{"type": "integer", "minimum": 1, "maximum": 500},
				"offset":      map[string]any{"type": "integer", "minimum": 0},
			},
		},
		Handler: func(ctx context.Context, actor *Actor, args map[string]any) (any, error) {
			col, hasCol, err := optString(args, "column_id")
			if err != nil {
				return nil, err
			}
			if hasCol && col != "" && !validKanbanColumn(col) {
				return nil, fmt.Errorf("%w: invalid column_id %q", errInvalidParams, col)
			}
			prio, hasPrio, err := optString(args, "priority")
			if err != nil {
				return nil, err
			}
			if hasPrio && prio != "" && !validKanbanPriority(prio) {
				return nil, fmt.Errorf("%w: invalid priority %q", errInvalidParams, prio)
			}
			assigneeID, _, err := optString(args, "assignee_id")
			if err != nil {
				return nil, err
			}
			if assigneeID == "" {
				assigneeID, _, err = optString(args, "assignee")
				if err != nil {
					return nil, err
				}
			}
			if assigneeID != "" {
				assigneeID, _ = s.resolveAssigneeRef(assigneeID)
			}
			search, _, err := optString(args, "search")
			if err != nil {
				return nil, err
			}
			limit, hasLimit, err := optInt(args, "limit")
			if err != nil {
				return nil, err
			}
			if !hasLimit || limit <= 0 || limit > 500 {
				limit = 200
			}
			offset, _, err := optInt(args, "offset")
			if err != nil {
				return nil, err
			}
			if offset < 0 {
				offset = 0
			}

			all, err := s.store.ListKanbanTasks()
			if err != nil {
				return nil, err
			}
			summary := map[string]int{"todo": 0, "in_progress": 0, "review": 0, "done": 0}
			filtered := make([]store.KanbanTask, 0, len(all))
			q := strings.ToLower(search)
			for _, t := range all {
				summary[t.ColumnID]++
				if col != "" && t.ColumnID != col {
					continue
				}
				if prio != "" && t.Priority != prio {
					continue
				}
				if assigneeID != "" && t.AssigneeID != assigneeID {
					continue
				}
				if q != "" && !strings.Contains(strings.ToLower(t.Title), q) && !strings.Contains(strings.ToLower(t.Description), q) {
					continue
				}
				filtered = append(filtered, t)
			}
			total := len(filtered)
			if offset >= total {
				filtered = []store.KanbanTask{}
			} else {
				end := offset + limit
				if end > total {
					end = total
				}
				filtered = filtered[offset:end]
			}
			return map[string]any{
				"tasks":   filtered,
				"total":   total,
				"columns": summary,
			}, nil
		},
	})

	s.registerTool(ToolDef{
		Name:          "kanban_get_task",
		ModuleID:      "builtin.kanban",
		Description:   "Get a single Kanban task by task_id",
		RequiredScope: ScopeKanbanRead,
		InputSchema: map[string]any{
			"type":     "object",
			"required": []string{"task_id"},
			"properties": map[string]any{
				"task_id": map[string]any{"type": "string"},
			},
		},
		Handler: func(ctx context.Context, actor *Actor, args map[string]any) (any, error) {
			taskID, err := reqString(args, "task_id")
			if err != nil {
				return nil, err
			}
			t, err := s.store.GetKanbanTask(taskID)
			if err != nil {
				return nil, err
			}
			return map[string]any{"task": t}, nil
		},
	})

	s.registerTool(ToolDef{
		Name:          "kanban_create_task",
		ModuleID:      "builtin.kanban",
		Description:   "Create a new Kanban task and broadcast the update to connected clients",
		RequiredScope: ScopeKanbanWrite,
		InputSchema: map[string]any{
			"type":     "object",
			"required": []string{"title"},
			"properties": map[string]any{
				"title":       map[string]any{"type": "string", "minLength": 1, "maxLength": 200},
				"description": map[string]any{"type": "string", "maxLength": 8000},
				"column_id":   map[string]any{"type": "string", "enum": []string{"todo", "in_progress", "review", "done"}},
				"priority":    map[string]any{"type": "string", "enum": []string{"low", "medium", "high"}},
				"assignee_id": map[string]any{"type": "string"},
				"assignee":    map[string]any{"type": "string", "description": "Optional alias for assignee_id; accepts user_id or @username"},
				"position":    map[string]any{"type": "integer"},
			},
		},
		Handler: func(ctx context.Context, actor *Actor, args map[string]any) (any, error) {
			title, err := reqString(args, "title")
			if err != nil {
				return nil, err
			}
			if len([]rune(title)) > 200 {
				return nil, fmt.Errorf("%w: title exceeds 200 characters", errInvalidParams)
			}
			desc, _, err := optString(args, "description")
			if err != nil {
				return nil, err
			}
			if len([]rune(desc)) > 8000 {
				return nil, fmt.Errorf("%w: description exceeds 8000 characters", errInvalidParams)
			}
			col, hasCol, err := optString(args, "column_id")
			if err != nil {
				return nil, err
			}
			if !hasCol || col == "" {
				col = "todo"
			} else if !validKanbanColumn(col) {
				return nil, fmt.Errorf("%w: invalid column_id %q", errInvalidParams, col)
			}
			prio, hasPrio, err := optString(args, "priority")
			if err != nil {
				return nil, err
			}
			if !hasPrio || prio == "" {
				prio = "medium"
			} else if !validKanbanPriority(prio) {
				return nil, fmt.Errorf("%w: invalid priority %q", errInvalidParams, prio)
			}
			assigneeID, _, err := optString(args, "assignee_id")
			if err != nil {
				return nil, err
			}
			if assigneeID == "" {
				assigneeID, _, err = optString(args, "assignee")
				if err != nil {
					return nil, err
				}
			}
			if assigneeID != "" {
				assigneeID, _ = s.resolveAssigneeRef(assigneeID)
			}
			if ok, err := s.store.ValidateActiveAssignee(assigneeID); err != nil {
				return nil, err
			} else if !ok {
				return nil, fmt.Errorf("%w: assignee_id %q does not match an active user", errInvalidParams, assigneeID)
			}

			now := time.Now().Unix()
			pos, hasPos, err := optInt(args, "position")
			if err != nil {
				return nil, err
			}
			if !hasPos {
				pos = int(now % 1000000)
			}
			t := store.KanbanTask{
				TaskID:      uuid.NewString(),
				Title:       title,
				Description: desc,
				ColumnID:    col,
				Priority:    prio,
				AssigneeID:  assigneeID,
				Position:    pos,
				CreatedBy:   actor.UserID,
				UpdatedBy:   actor.UserID,
				CreatedAt:   now,
				UpdatedAt:   now,
			}
			if err := s.store.CreateKanbanTask(t); err != nil {
				return nil, err
			}
			s.recordKanbanMutation(actor.UserID, "create", t.TaskID, nil, &t, now)
			s.broadcastEvent("kanban.updated", map[string]any{"action": "create", "task": t})
			return map[string]any{"task": t}, nil
		},
	})

	s.registerTool(ToolDef{
		Name:          "kanban_update_task",
		ModuleID:      "builtin.kanban",
		Description:   "Partially update an existing Kanban task and broadcast the update",
		RequiredScope: ScopeKanbanWrite,
		InputSchema: map[string]any{
			"type":     "object",
			"required": []string{"task_id"},
			"properties": map[string]any{
				"task_id":     map[string]any{"type": "string"},
				"title":       map[string]any{"type": "string", "minLength": 1, "maxLength": 200},
				"description": map[string]any{"type": "string", "maxLength": 8000},
				"column_id":   map[string]any{"type": "string", "enum": []string{"todo", "in_progress", "review", "done"}},
				"priority":    map[string]any{"type": "string", "enum": []string{"low", "medium", "high"}},
				"assignee_id": map[string]any{"type": "string"},
				"assignee":    map[string]any{"type": "string", "description": "Optional alias for assignee_id; accepts user_id or @username"},
				"position":    map[string]any{"type": "integer"},
			},
		},
		Handler: func(ctx context.Context, actor *Actor, args map[string]any) (any, error) {
			taskID, err := reqString(args, "task_id")
			if err != nil {
				return nil, err
			}
			before, err := s.store.GetKanbanTask(taskID)
			if err != nil {
				return nil, err
			}
			cur := before
			if title, has, err := optString(args, "title"); err != nil {
				return nil, err
			} else if has {
				if title == "" || len([]rune(title)) > 200 {
					return nil, fmt.Errorf("%w: invalid title", errInvalidParams)
				}
				cur.Title = title
			}
			if desc, has, err := optString(args, "description"); err != nil {
				return nil, err
			} else if has {
				if len([]rune(desc)) > 8000 {
					return nil, fmt.Errorf("%w: description exceeds 8000 characters", errInvalidParams)
				}
				cur.Description = desc
			}
			if col, has, err := optString(args, "column_id"); err != nil {
				return nil, err
			} else if has {
				if !validKanbanColumn(col) {
					return nil, fmt.Errorf("%w: invalid column_id %q", errInvalidParams, col)
				}
				cur.ColumnID = col
			}
			if prio, has, err := optString(args, "priority"); err != nil {
				return nil, err
			} else if has {
				if !validKanbanPriority(prio) {
					return nil, fmt.Errorf("%w: invalid priority %q", errInvalidParams, prio)
				}
				cur.Priority = prio
			}
			assigneeID, hasAssignee, err := optString(args, "assignee_id")
			if err != nil {
				return nil, err
			}
			if !hasAssignee {
				assigneeID, hasAssignee, err = optString(args, "assignee")
				if err != nil {
					return nil, err
				}
			}
			if hasAssignee {
				if assigneeID != "" {
					assigneeID, _ = s.resolveAssigneeRef(assigneeID)
				}
				if ok, err := s.store.ValidateActiveAssignee(assigneeID); err != nil {
					return nil, err
				} else if !ok {
					return nil, fmt.Errorf("%w: assignee_id %q does not match an active user", errInvalidParams, assigneeID)
				}
				cur.AssigneeID = assigneeID
			}
			if pos, has, err := optInt(args, "position"); err != nil {
				return nil, err
			} else if has {
				cur.Position = pos
			}

			cur.UpdatedBy = actor.UserID
			cur.UpdatedAt = time.Now().Unix()
			if err := s.store.UpdateKanbanTask(cur); err != nil {
				return nil, err
			}
			if before != cur {
				s.recordKanbanMutation(actor.UserID, "update", cur.TaskID, &before, &cur, cur.UpdatedAt)
			}
			s.broadcastEvent("kanban.updated", map[string]any{"action": "update", "task": cur})
			return map[string]any{"task": cur}, nil
		},
	})

	s.registerTool(ToolDef{
		Name:          "kanban_move_task",
		ModuleID:      "builtin.kanban",
		Description:   "Move a Kanban task to a target column and optional position",
		RequiredScope: ScopeKanbanWrite,
		InputSchema: map[string]any{
			"type":     "object",
			"required": []string{"task_id", "column_id"},
			"properties": map[string]any{
				"task_id":   map[string]any{"type": "string"},
				"column_id": map[string]any{"type": "string", "enum": []string{"todo", "in_progress", "review", "done"}},
				"position":  map[string]any{"type": "integer"},
			},
		},
		Handler: func(ctx context.Context, actor *Actor, args map[string]any) (any, error) {
			taskID, err := reqString(args, "task_id")
			if err != nil {
				return nil, err
			}
			col, err := reqString(args, "column_id")
			if err != nil {
				return nil, err
			}
			if !validKanbanColumn(col) {
				return nil, fmt.Errorf("%w: invalid column_id %q", errInvalidParams, col)
			}
			before, err := s.store.GetKanbanTask(taskID)
			if err != nil {
				return nil, err
			}
			cur := before
			cur.ColumnID = col
			if pos, has, err := optInt(args, "position"); err != nil {
				return nil, err
			} else if has {
				cur.Position = pos
			}
			cur.UpdatedBy = actor.UserID
			cur.UpdatedAt = time.Now().Unix()
			if err := s.store.UpdateKanbanTask(cur); err != nil {
				return nil, err
			}
			if before != cur {
				s.recordKanbanMutation(actor.UserID, "move", cur.TaskID, &before, &cur, cur.UpdatedAt)
			}
			s.broadcastEvent("kanban.updated", map[string]any{"action": "update", "task": cur})
			return map[string]any{"task": cur}, nil
		},
	})

	s.registerTool(ToolDef{
		Name:          "kanban_assign_task",
		ModuleID:      "builtin.kanban",
		Description:   "Assign or unassign a Kanban task by user_id or username",
		RequiredScope: ScopeKanbanWrite,
		InputSchema: map[string]any{
			"type":     "object",
			"required": []string{"task_id"},
			"properties": map[string]any{
				"task_id":     map[string]any{"type": "string"},
				"assignee_id": map[string]any{"type": "string"},
				"username":    map[string]any{"type": "string"},
			},
		},
		Handler: func(ctx context.Context, actor *Actor, args map[string]any) (any, error) {
			taskID, err := reqString(args, "task_id")
			if err != nil {
				return nil, err
			}
			assigneeID, hasID, err := optString(args, "assignee_id")
			if err != nil {
				return nil, err
			}
			username, hasUser, err := optString(args, "username")
			if err != nil {
				return nil, err
			}
			if !hasID && hasUser && username != "" {
				resolvedID, _ := s.resolveAssigneeRef(username)
				if ok, err := s.store.ValidateActiveAssignee(resolvedID); err != nil {
					return nil, err
				} else if !ok || resolvedID == "" {
					return nil, fmt.Errorf("%w: user %q not found", errInvalidParams, username)
				}
				assigneeID = resolvedID
			} else if assigneeID != "" {
				assigneeID, _ = s.resolveAssigneeRef(assigneeID)
			}
			if ok, err := s.store.ValidateActiveAssignee(assigneeID); err != nil {
				return nil, err
			} else if !ok {
				return nil, fmt.Errorf("%w: assignee_id %q does not match an active user", errInvalidParams, assigneeID)
			}
			before, err := s.store.GetKanbanTask(taskID)
			if err != nil {
				return nil, err
			}
			cur := before
			cur.AssigneeID = assigneeID
			cur.UpdatedBy = actor.UserID
			cur.UpdatedAt = time.Now().Unix()
			if err := s.store.UpdateKanbanTask(cur); err != nil {
				return nil, err
			}
			if before != cur {
				s.recordKanbanMutation(actor.UserID, "assign", cur.TaskID, &before, &cur, cur.UpdatedAt)
			}
			s.broadcastEvent("kanban.updated", map[string]any{"action": "update", "task": cur})
			return map[string]any{"task": cur}, nil
		},
	})

	s.registerTool(ToolDef{
		Name:          "kanban_delete_task",
		ModuleID:      "builtin.kanban",
		Description:   "Delete a Kanban task by task_id and broadcast deletion",
		RequiredScope: ScopeKanbanWrite,
		InputSchema: map[string]any{
			"type":     "object",
			"required": []string{"task_id"},
			"properties": map[string]any{
				"task_id": map[string]any{"type": "string"},
			},
		},
		Handler: func(ctx context.Context, actor *Actor, args map[string]any) (any, error) {
			taskID, err := reqString(args, "task_id")
			if err != nil {
				return nil, err
			}
			before, err := s.store.GetKanbanTask(taskID)
			if err != nil {
				return nil, err
			}
			if err := s.store.DeleteKanbanTask(taskID); err != nil {
				return nil, err
			}
			s.recordKanbanMutation(actor.UserID, "delete", taskID, &before, nil, time.Now().Unix())
			s.broadcastEvent("kanban.updated", map[string]any{"action": "delete", "task_id": taskID})
			return map[string]any{"ok": true, "task_id": taskID}, nil
		},
	})

	s.registerTool(ToolDef{
		Name:          "kanban_list_events",
		ModuleID:      "builtin.kanban",
		Description:   "List Kanban audit events newer than after_id for history bots and automation",
		RequiredScope: ScopeKanbanRead,
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"after_id": map[string]any{"type": "integer", "minimum": 0},
				"task_id":  map[string]any{"type": "string"},
				"limit":    map[string]any{"type": "integer", "minimum": 1, "maximum": 200},
			},
		},
		Handler: func(ctx context.Context, actor *Actor, args map[string]any) (any, error) {
			afterID, _, err := optInt64(args, "after_id")
			if err != nil {
				return nil, err
			}
			if afterID < 0 {
				afterID = 0
			}
			taskID, _, err := optString(args, "task_id")
			if err != nil {
				return nil, err
			}
			limit, hasLimit, err := optInt(args, "limit")
			if err != nil {
				return nil, err
			}
			if !hasLimit || limit <= 0 || limit > 200 {
				limit = 100
			}
			events, err := s.store.ListKanbanEvents(afterID, taskID, limit)
			if err != nil {
				return nil, err
			}
			latestID, err := s.store.LatestKanbanEventID()
			if err != nil {
				return nil, err
			}
			nextAfterID := afterID
			if len(events) > 0 {
				nextAfterID = events[len(events)-1].EventID
			}
			return map[string]any{
				"events":          events,
				"next_after_id":   nextAfterID,
				"latest_event_id": latestID,
			}, nil
		},
	})
}
