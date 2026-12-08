package mcp

import (
	"context"
	"errors"
	"fmt"

	"hypercord/server/internal/kanban"
	"hypercord/server/internal/store"
)

func mapKanbanErr(err error) error {
	if err == nil {
		return nil
	}
	switch {
	case errors.Is(err, kanban.ErrInvalidInput):
		return fmt.Errorf("%w: %s", errInvalidParams, err.Error())
	case errors.Is(err, kanban.ErrNotFound):
		return store.ErrNotFound
	default:
		return err
	}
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
			col, _, err := optString(args, "column_id")
			if err != nil {
				return nil, err
			}
			prio, _, err := optString(args, "priority")
			if err != nil {
				return nil, err
			}
			assigneeRef, _, err := optString(args, "assignee_id")
			if err != nil {
				return nil, err
			}
			if assigneeRef == "" {
				assigneeRef, _, err = optString(args, "assignee")
				if err != nil {
					return nil, err
				}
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

			res, err := s.kanban.ListTasks(kanban.ListFilter{
				ColumnID:    col,
				Priority:    prio,
				AssigneeRef: assigneeRef,
				Search:      search,
				Limit:       limit,
				Offset:      offset,
			})
			if err != nil {
				return nil, mapKanbanErr(err)
			}
			return map[string]any{
				"tasks":   res.Tasks,
				"total":   res.Total,
				"columns": res.Columns,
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
			t, err := s.kanban.GetTask(taskID)
			if err != nil {
				return nil, mapKanbanErr(err)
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
			desc, _, err := optString(args, "description")
			if err != nil {
				return nil, err
			}
			col, _, err := optString(args, "column_id")
			if err != nil {
				return nil, err
			}
			prio, _, err := optString(args, "priority")
			if err != nil {
				return nil, err
			}
			assigneeRef, _, err := optString(args, "assignee_id")
			if err != nil {
				return nil, err
			}
			if assigneeRef == "" {
				assigneeRef, _, err = optString(args, "assignee")
				if err != nil {
					return nil, err
				}
			}
			var posPtr *int
			if pos, hasPos, err := optInt(args, "position"); err != nil {
				return nil, err
			} else if hasPos {
				posPtr = &pos
			}

			t, err := s.kanban.CreateTask(actor.UserID, kanban.CreateTaskInput{
				Title:       title,
				Description: desc,
				ColumnID:    col,
				Priority:    prio,
				AssigneeRef: assigneeRef,
				Position:    posPtr,
				StrictEnums: true,
			})
			if err != nil {
				return nil, mapKanbanErr(err)
			}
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
			var in kanban.UpdateTaskInput
			if title, has, err := optString(args, "title"); err != nil {
				return nil, err
			} else if has {
				in.Title = &title
			}
			if desc, has, err := optString(args, "description"); err != nil {
				return nil, err
			} else if has {
				in.Description = &desc
			}
			if col, has, err := optString(args, "column_id"); err != nil {
				return nil, err
			} else if has {
				in.ColumnID = &col
			}
			if prio, has, err := optString(args, "priority"); err != nil {
				return nil, err
			} else if has {
				in.Priority = &prio
			}
			assigneeRef, hasAssignee, err := optString(args, "assignee_id")
			if err != nil {
				return nil, err
			}
			if !hasAssignee {
				assigneeRef, hasAssignee, err = optString(args, "assignee")
				if err != nil {
					return nil, err
				}
			}
			if hasAssignee {
				in.AssigneeRef = &assigneeRef
			}
			if pos, has, err := optInt(args, "position"); err != nil {
				return nil, err
			} else if has {
				in.Position = &pos
			}

			cur, err := s.kanban.UpdateTask(actor.UserID, taskID, in)
			if err != nil {
				return nil, mapKanbanErr(err)
			}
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
			var posPtr *int
			if pos, has, err := optInt(args, "position"); err != nil {
				return nil, err
			} else if has {
				posPtr = &pos
			}
			cur, err := s.kanban.MoveTask(actor.UserID, taskID, col, posPtr)
			if err != nil {
				return nil, mapKanbanErr(err)
			}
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
			ref := assigneeID
			if !hasID && hasUser {
				ref = username
			}
			cur, err := s.kanban.AssignTask(actor.UserID, taskID, ref)
			if err != nil {
				return nil, mapKanbanErr(err)
			}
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
			if err := s.kanban.DeleteTask(actor.UserID, taskID); err != nil {
				return nil, mapKanbanErr(err)
			}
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
			taskID, _, err := optString(args, "task_id")
			if err != nil {
				return nil, err
			}
			limit, hasLimit, err := optInt(args, "limit")
			if err != nil {
				return nil, err
			}
			if !hasLimit {
				limit = 100
			}
			events, nextAfterID, latestID, err := s.kanban.ListEvents(afterID, taskID, limit)
			if err != nil {
				return nil, mapKanbanErr(err)
			}
			return map[string]any{
				"events":          events,
				"next_after_id":   nextAfterID,
				"latest_event_id": latestID,
			}, nil
		},
	})
}
