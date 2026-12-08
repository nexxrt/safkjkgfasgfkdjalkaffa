package api

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"hypercord/server/internal/kanban"
	"hypercord/server/internal/store"
)

func (s *Server) handleGetWhiteboard(w http.ResponseWriter, r *http.Request) {
	boardID := strings.TrimSpace(r.URL.Query().Get("board_id"))
	if boardID == "" || len(boardID) > 64 {
		boardID = "default"
	}
	items, err := s.store.ListWhiteboardElements(boardID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "db error")
		return
	}
	boards, _ := s.store.ListWhiteboardBoards()
	writeJSON(w, http.StatusOK, map[string]any{"elements": items, "boards": boards, "board_id": boardID})
}

func writeKanbanServiceError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, kanban.ErrModuleDisabled):
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{
			"error":     "module is disabled",
			"module_id": "builtin.kanban",
		})
	case errors.Is(err, kanban.ErrNotFound), errors.Is(err, store.ErrNotFound):
		writeErr(w, http.StatusNotFound, "task not found")
	case errors.Is(err, kanban.ErrInvalidInput):
		writeErr(w, http.StatusBadRequest, strings.TrimPrefix(err.Error(), kanban.ErrInvalidInput.Error()+": "))
	default:
		writeErr(w, http.StatusInternalServerError, "db error")
	}
}

func (s *Server) handleListKanban(w http.ResponseWriter, r *http.Request) {
	res, err := s.kanban.ListTasks(kanban.ListFilter{})
	if err != nil {
		writeKanbanServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"tasks": res.Tasks})
}

func (s *Server) handleGetKanban(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	task, err := s.kanban.GetTask(id)
	if err != nil {
		writeKanbanServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, task)
}

func (s *Server) handleCreateKanban(w http.ResponseWriter, r *http.Request) {
	userID, _ := r.Context().Value(ctxUserID).(string)
	if _, perms, ok := s.currentUserPermissions(r); !ok || !perms.CanManageKanban {
		writeErr(w, http.StatusForbidden, "permission denied: can_manage_kanban")
		return
	}
	var req struct {
		Title       string                      `json:"title"`
		Description string                      `json:"description"`
		ColumnID    string                      `json:"column_id"`
		Priority    string                      `json:"priority"`
		AssigneeID  string                      `json:"assignee_id"`
		DueAt       *int64                      `json:"due_at"`
		Tags        []string                    `json:"tags"`
		Checklist   []store.KanbanChecklistItem `json:"checklist"`
		Attachments []store.KanbanAttachmentRef `json:"attachments"`
	}
	if err := decodeJSONBody(w, r, &req, 128*1024); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	enriched, err := s.kanban.CreateTask(userID, kanban.CreateTaskInput{
		Title:       req.Title,
		Description: req.Description,
		ColumnID:    req.ColumnID,
		Priority:    req.Priority,
		AssigneeRef: req.AssigneeID,
		DueAt:       req.DueAt,
		Tags:        req.Tags,
		Checklist:   req.Checklist,
		Attachments: req.Attachments,
		StrictEnums: false,
	})
	if err != nil {
		writeKanbanServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, enriched)
}

func (s *Server) handleUpdateKanban(w http.ResponseWriter, r *http.Request) {
	userID, _ := r.Context().Value(ctxUserID).(string)
	if _, perms, ok := s.currentUserPermissions(r); !ok || !perms.CanManageKanban {
		writeErr(w, http.StatusForbidden, "permission denied: can_manage_kanban")
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	var req struct {
		Title       *string                      `json:"title"`
		Description *string                      `json:"description"`
		ColumnID    *string                      `json:"column_id"`
		Priority    *string                      `json:"priority"`
		AssigneeID  *string                      `json:"assignee_id"`
		Position    *int                         `json:"position"`
		DueAt       *int64                       `json:"due_at"`
		ClearDueAt  bool                         `json:"clear_due_at"`
		Tags        *[]string                    `json:"tags"`
		Checklist   *[]store.KanbanChecklistItem `json:"checklist"`
		Attachments *[]store.KanbanAttachmentRef `json:"attachments"`
	}
	if err := decodeJSONBody(w, r, &req, 128*1024); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	enriched, err := s.kanban.UpdateTask(userID, id, kanban.UpdateTaskInput{
		Title:       req.Title,
		Description: req.Description,
		ColumnID:    req.ColumnID,
		Priority:    req.Priority,
		AssigneeRef: req.AssigneeID,
		Position:    req.Position,
		DueAt:       req.DueAt,
		ClearDueAt:  req.ClearDueAt,
		Tags:        req.Tags,
		Checklist:   req.Checklist,
		Attachments: req.Attachments,
	})
	if err != nil {
		writeKanbanServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, enriched)
}

func (s *Server) handleDeleteKanban(w http.ResponseWriter, r *http.Request) {
	userID, _ := r.Context().Value(ctxUserID).(string)
	if _, perms, ok := s.currentUserPermissions(r); !ok || !perms.CanManageKanban {
		writeErr(w, http.StatusForbidden, "permission denied: can_manage_kanban")
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	if err := s.kanban.DeleteTask(userID, id); err != nil {
		writeKanbanServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleListKanbanComments(w http.ResponseWriter, r *http.Request) {
	taskID := strings.TrimSpace(r.PathValue("id"))
	comments, err := s.kanban.ListComments(taskID)
	if err != nil {
		writeKanbanServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"comments": comments})
}

func (s *Server) handleCreateKanbanComment(w http.ResponseWriter, r *http.Request) {
	userID, _ := r.Context().Value(ctxUserID).(string)
	if _, perms, ok := s.currentUserPermissions(r); !ok || !perms.CanManageKanban {
		writeErr(w, http.StatusForbidden, "permission denied: can_manage_kanban")
		return
	}
	taskID := strings.TrimSpace(r.PathValue("id"))
	var req struct {
		Body string `json:"body"`
	}
	if err := decodeJSONBody(w, r, &req, 32*1024); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	c, err := s.kanban.CreateComment(userID, taskID, req.Body)
	if err != nil {
		writeKanbanServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"comment": c})
}

func (s *Server) handleDeleteKanbanComment(w http.ResponseWriter, r *http.Request) {
	userID, _ := r.Context().Value(ctxUserID).(string)
	role, _ := r.Context().Value(ctxRole).(string)
	taskID := strings.TrimSpace(r.PathValue("id"))
	commentID := strings.TrimSpace(r.PathValue("comment_id"))
	if err := s.kanban.DeleteComment(userID, role, taskID, commentID); err != nil {
		if errors.Is(err, kanban.ErrNotFound) || errors.Is(err, store.ErrNotFound) {
			writeErr(w, http.StatusNotFound, "comment not found")
			return
		}
		writeKanbanServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleListPollVotes(w http.ResponseWriter, r *http.Request) {
	userID, _ := r.Context().Value(ctxUserID).(string)
	role, _ := r.Context().Value(ctxRole).(string)
	msgID := strings.TrimSpace(r.PathValue("id"))
	chID, err := s.store.GetMessageChannelID(msgID)
	if err != nil {
		writeErr(w, http.StatusNotFound, "message not found")
		return
	}
	allowed, err := s.store.CanUserAccessChannel(chID, userID, role)
	if err != nil || !allowed {
		writeErr(w, http.StatusNotFound, "message not found")
		return
	}
	msg, err := s.store.GetMessageByID(msgID)
	if err != nil || msg.Deleted {
		writeErr(w, http.StatusNotFound, "message not found")
		return
	}
	votes, err := s.store.ListPollVotes(msgID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "db error")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"message_id": msgID, "votes": votes})
}

func (s *Server) handleTogglePollVote(w http.ResponseWriter, r *http.Request) {
	userID, _ := r.Context().Value(ctxUserID).(string)
	role, _ := r.Context().Value(ctxRole).(string)
	msgID := strings.TrimSpace(r.PathValue("id"))
	var req struct {
		OptionIdx int  `json:"option_idx"`
		Multi     bool `json:"multi"`
	}
	if err := decodeJSONBody(w, r, &req, 4096); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	if req.OptionIdx < 0 || req.OptionIdx > 20 {
		writeErr(w, http.StatusBadRequest, "invalid option_idx")
		return
	}
	active, err := s.store.TogglePollVoteForUser(msgID, req.OptionIdx, userID, role, req.Multi, time.Now().Unix())
	if err != nil {
		if errors.Is(err, store.ErrNotFound) || errors.Is(err, store.ErrChannelAccessDenied) {
			writeErr(w, http.StatusNotFound, "message not found")
			return
		}
		writeErr(w, http.StatusInternalServerError, "db error")
		return
	}
	votes, _ := s.store.ListPollVotes(msgID)
	if chID, chErr := s.store.GetMessageChannelID(msgID); chErr == nil {
		s.hub.BroadcastChannelEvent(chID, "msg.poll.vote", map[string]any{
			"message_id": msgID,
			"option_idx": req.OptionIdx,
			"user_id":    userID,
			"active":     active,
			"votes":      votes,
		}, "")
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "active": active, "votes": votes})
}
