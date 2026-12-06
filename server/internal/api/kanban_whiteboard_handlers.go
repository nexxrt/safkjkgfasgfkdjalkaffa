package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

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

type enrichedKanbanTask struct {
	store.KanbanTask
	DueAt       *int64                      `json:"due_at,omitempty"`
	Tags        []string                    `json:"tags"`
	Checklist   []store.KanbanChecklistItem `json:"checklist"`
	Attachments []store.KanbanAttachmentRef `json:"attachments"`
}

func mergeKanbanTask(t store.KanbanTask, meta store.KanbanTaskMeta) enrichedKanbanTask {
	tags := meta.Tags
	if tags == nil {
		tags = []string{}
	}
	checklist := meta.Checklist
	if checklist == nil {
		checklist = []store.KanbanChecklistItem{}
	}
	attachments := meta.Attachments
	if attachments == nil {
		attachments = []store.KanbanAttachmentRef{}
	}
	return enrichedKanbanTask{
		KanbanTask:  t,
		DueAt:       meta.DueAt,
		Tags:        tags,
		Checklist:   checklist,
		Attachments: attachments,
	}
}

func (s *Server) handleListKanban(w http.ResponseWriter, r *http.Request) {
	tasks, err := s.store.ListKanbanTasks()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "db error")
		return
	}
	metas, _ := s.store.ListAllKanbanTaskMeta()
	out := make([]enrichedKanbanTask, 0, len(tasks))
	for _, t := range tasks {
		out = append(out, mergeKanbanTask(t, metas[t.TaskID]))
	}
	writeJSON(w, http.StatusOK, map[string]any{"tasks": out})
}

func (s *Server) handleGetKanban(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeErr(w, http.StatusBadRequest, "missing task id")
		return
	}
	task, err := s.store.GetKanbanTask(id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, http.StatusNotFound, "task not found")
			return
		}
		writeErr(w, http.StatusInternalServerError, "db error")
		return
	}
	meta, _ := s.store.GetKanbanTaskMeta(id)
	writeJSON(w, http.StatusOK, mergeKanbanTask(task, meta))
}

func (s *Server) handleCreateKanban(w http.ResponseWriter, r *http.Request) {
	userID, _ := r.Context().Value(ctxUserID).(string)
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
	title := strings.TrimSpace(req.Title)
	if title == "" || len([]rune(title)) > 200 {
		writeErr(w, http.StatusBadRequest, "invalid title")
		return
	}
	desc := strings.TrimSpace(req.Description)
	if len([]rune(desc)) > 8000 {
		writeErr(w, http.StatusBadRequest, "description too long")
		return
	}
	col := req.ColumnID
	if col != "todo" && col != "in_progress" && col != "review" && col != "done" {
		col = "todo"
	}
	prio := req.Priority
	if prio != "low" && prio != "medium" && prio != "high" {
		prio = "medium"
	}
	assigneeID := strings.TrimSpace(req.AssigneeID)
	if ok, err := s.store.ValidateActiveAssignee(assigneeID); err != nil {
		writeErr(w, http.StatusInternalServerError, "db error")
		return
	} else if !ok {
		writeErr(w, http.StatusBadRequest, "invalid assignee_id")
		return
	}
	now := time.Now().Unix()
	t := store.KanbanTask{
		TaskID:      uuid.NewString(),
		Title:       title,
		Description: desc,
		ColumnID:    col,
		Priority:    prio,
		AssigneeID:  assigneeID,
		Position:    int(now % 1000000),
		CreatedBy:   userID,
		UpdatedBy:   userID,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	atts, attErr := sanitizeKanbanAttachments(req.Attachments)
	if attErr != nil {
		writeErr(w, http.StatusBadRequest, attErr.Error())
		return
	}
	if err := s.store.CreateKanbanTask(t); err != nil {
		writeErr(w, http.StatusInternalServerError, "db error")
		return
	}
	meta := store.KanbanTaskMeta{
		DueAt:       req.DueAt,
		Tags:        sanitizeKanbanTags(req.Tags),
		Checklist:   sanitizeKanbanChecklist(req.Checklist),
		Attachments: atts,
	}
	if err := s.store.UpdateKanbanTaskMeta(t.TaskID, meta); err != nil {
		writeErr(w, http.StatusInternalServerError, "db error")
		return
	}
	enriched := mergeKanbanTask(t, meta)
	if afterBytes, err := json.Marshal(t); err == nil {
		_, _ = s.store.RecordKanbanEvent(store.KanbanEvent{
			TaskID:      t.TaskID,
			Action:      "create",
			ActorUserID: userID,
			AfterJSON:   string(afterBytes),
			CreatedAt:   now,
		})
	}
	s.hub.BroadcastEvent("kanban.updated", map[string]any{"action": "create", "task": enriched}, "")
	writeJSON(w, http.StatusCreated, enriched)
}

func sanitizeKanbanTags(raw []string) []string {
	out := make([]string, 0, len(raw))
	seen := make(map[string]struct{}, len(raw))
	for _, tag := range raw {
		clean := strings.TrimSpace(tag)
		if clean == "" || len([]rune(clean)) > 32 {
			continue
		}
		if _, dup := seen[clean]; dup {
			continue
		}
		seen[clean] = struct{}{}
		out = append(out, clean)
		if len(out) >= 16 {
			break
		}
	}
	return out
}

func sanitizeKanbanChecklist(items []store.KanbanChecklistItem) []store.KanbanChecklistItem {
	out := make([]store.KanbanChecklistItem, 0, len(items))
	for _, it := range items {
		txt := strings.TrimSpace(it.Text)
		if txt == "" {
			continue
		}
		if len([]rune(txt)) > 200 {
			txt = string([]rune(txt)[:200])
		}
		id := strings.TrimSpace(it.ID)
		if id == "" {
			id = uuid.NewString()[:8]
		}
		out = append(out, store.KanbanChecklistItem{ID: id, Text: txt, Done: it.Done})
		if len(out) >= 50 {
			break
		}
	}
	return out
}

func sanitizeKanbanAttachments(raw []store.KanbanAttachmentRef) ([]store.KanbanAttachmentRef, error) {
	if len(raw) > 10 {
		return nil, errors.New("at most 10 attachments allowed per task")
	}
	out := make([]store.KanbanAttachmentRef, 0, len(raw))
	for _, a := range raw {
		blobID := strings.TrimSpace(a.BlobID)
		if _, err := uuid.Parse(blobID); err != nil {
			return nil, errors.New("invalid attachment blob_id")
		}
		name := strings.TrimSpace(a.FileName)
		if name == "" {
			return nil, errors.New("attachment file_name required")
		}
		if len([]rune(name)) > 255 {
			name = string([]rune(name)[:255])
		}
		if a.FileSize < 0 || a.FileChunkSize < 0 || a.FileChunkCount < 0 {
			return nil, errors.New("invalid attachment size metadata")
		}
		if len(a.SealedFileKey) > 2048 || len(a.FileID) > 128 {
			return nil, errors.New("attachment key metadata too large")
		}
		out = append(out, store.KanbanAttachmentRef{
			BlobID:                blobID,
			FileName:              name,
			FileSize:              a.FileSize,
			SealedFileKey:         strings.TrimSpace(a.SealedFileKey),
			KeyEpoch:              a.KeyEpoch,
			FileID:                strings.TrimSpace(a.FileID),
			FileChunkSize:         a.FileChunkSize,
			FileChunkCount:        a.FileChunkCount,
			FileEncryptionVersion: a.FileEncryptionVersion,
		})
	}
	return out, nil
}

func (s *Server) handleUpdateKanban(w http.ResponseWriter, r *http.Request) {
	userID, _ := r.Context().Value(ctxUserID).(string)
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeErr(w, http.StatusBadRequest, "missing task id")
		return
	}
	before, err := s.store.GetKanbanTask(id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, http.StatusNotFound, "task not found")
			return
		}
		writeErr(w, http.StatusInternalServerError, "db error")
		return
	}
	cur := before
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
	if req.Title != nil {
		title := strings.TrimSpace(*req.Title)
		if title == "" || len([]rune(title)) > 200 {
			writeErr(w, http.StatusBadRequest, "invalid title")
			return
		}
		cur.Title = title
	}
	if req.Description != nil {
		desc := strings.TrimSpace(*req.Description)
		if len([]rune(desc)) > 8000 {
			writeErr(w, http.StatusBadRequest, "description too long")
			return
		}
		cur.Description = desc
	}
	if req.ColumnID != nil {
		col := *req.ColumnID
		if col != "todo" && col != "in_progress" && col != "review" && col != "done" {
			writeErr(w, http.StatusBadRequest, "invalid column_id")
			return
		}
		cur.ColumnID = col
	}
	if req.Priority != nil {
		prio := *req.Priority
		if prio != "low" && prio != "medium" && prio != "high" {
			writeErr(w, http.StatusBadRequest, "invalid priority")
			return
		}
		cur.Priority = prio
	}
	if req.AssigneeID != nil {
		assigneeID := strings.TrimSpace(*req.AssigneeID)
		if ok, err := s.store.ValidateActiveAssignee(assigneeID); err != nil {
			writeErr(w, http.StatusInternalServerError, "db error")
			return
		} else if !ok {
			writeErr(w, http.StatusBadRequest, "invalid assignee_id")
			return
		}
		cur.AssigneeID = assigneeID
	}
	if req.Position != nil {
		cur.Position = *req.Position
	}
	cur.UpdatedBy = userID
	cur.UpdatedAt = time.Now().Unix()
	if err := s.store.UpdateKanbanTask(cur); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, http.StatusNotFound, "task not found")
			return
		}
		writeErr(w, http.StatusInternalServerError, "db error")
		return
	}
	if before != cur {
		action := "update"
		if before.ColumnID != cur.ColumnID && before.Title == cur.Title && before.Description == cur.Description && before.Priority == cur.Priority && before.AssigneeID == cur.AssigneeID {
			action = "move"
		} else if before.AssigneeID != cur.AssigneeID && before.Title == cur.Title && before.Description == cur.Description && before.Priority == cur.Priority && before.ColumnID == cur.ColumnID {
			action = "assign"
		}
		beforeBytes, errBefore := json.Marshal(before)
		afterBytes, errAfter := json.Marshal(cur)
		if errBefore == nil && errAfter == nil {
			_, _ = s.store.RecordKanbanEvent(store.KanbanEvent{
				TaskID:      cur.TaskID,
				Action:      action,
				ActorUserID: userID,
				BeforeJSON:  string(beforeBytes),
				AfterJSON:   string(afterBytes),
				CreatedAt:   cur.UpdatedAt,
			})
		}
	}
	meta, _ := s.store.GetKanbanTaskMeta(cur.TaskID)
	metaChanged := false
	if req.ClearDueAt {
		meta.DueAt = nil
		metaChanged = true
	} else if req.DueAt != nil {
		v := *req.DueAt
		meta.DueAt = &v
		metaChanged = true
	}
	if req.Tags != nil {
		meta.Tags = sanitizeKanbanTags(*req.Tags)
		metaChanged = true
	}
	if req.Checklist != nil {
		meta.Checklist = sanitizeKanbanChecklist(*req.Checklist)
		metaChanged = true
	}
	if req.Attachments != nil {
		atts, attErr := sanitizeKanbanAttachments(*req.Attachments)
		if attErr != nil {
			writeErr(w, http.StatusBadRequest, attErr.Error())
			return
		}
		meta.Attachments = atts
		metaChanged = true
	}
	if metaChanged {
		if err := s.store.UpdateKanbanTaskMeta(cur.TaskID, meta); err != nil {
			writeErr(w, http.StatusInternalServerError, "db error")
			return
		}
	}
	enriched := mergeKanbanTask(cur, meta)
	s.hub.BroadcastEvent("kanban.updated", map[string]any{"action": "update", "task": enriched}, "")
	writeJSON(w, http.StatusOK, enriched)
}

func (s *Server) handleDeleteKanban(w http.ResponseWriter, r *http.Request) {
	userID, _ := r.Context().Value(ctxUserID).(string)
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeErr(w, http.StatusBadRequest, "missing task id")
		return
	}
	before, err := s.store.GetKanbanTask(id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, http.StatusNotFound, "task not found")
			return
		}
		writeErr(w, http.StatusInternalServerError, "db error")
		return
	}
	if err := s.store.DeleteKanbanTask(id); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, http.StatusNotFound, "task not found")
			return
		}
		writeErr(w, http.StatusInternalServerError, "db error")
		return
	}
	if beforeBytes, err := json.Marshal(before); err == nil {
		_, _ = s.store.RecordKanbanEvent(store.KanbanEvent{
			TaskID:      id,
			Action:      "delete",
			ActorUserID: userID,
			BeforeJSON:  string(beforeBytes),
			CreatedAt:   time.Now().Unix(),
		})
	}
	s.hub.BroadcastEvent("kanban.updated", map[string]any{"action": "delete", "task_id": id}, "")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleListKanbanComments(w http.ResponseWriter, r *http.Request) {
	taskID := strings.TrimSpace(r.PathValue("id"))
	if _, err := s.store.GetKanbanTask(taskID); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, http.StatusNotFound, "task not found")
			return
		}
		writeErr(w, http.StatusInternalServerError, "db error")
		return
	}
	comments, err := s.store.ListKanbanComments(taskID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "db error")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"comments": comments})
}

func (s *Server) handleCreateKanbanComment(w http.ResponseWriter, r *http.Request) {
	userID, _ := r.Context().Value(ctxUserID).(string)
	taskID := strings.TrimSpace(r.PathValue("id"))
	if _, err := s.store.GetKanbanTask(taskID); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, http.StatusNotFound, "task not found")
			return
		}
		writeErr(w, http.StatusInternalServerError, "db error")
		return
	}
	var req struct {
		Body string `json:"body"`
	}
	if err := decodeJSONBody(w, r, &req, 32*1024); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	body := strings.TrimSpace(req.Body)
	if body == "" || len([]rune(body)) > 4000 {
		writeErr(w, http.StatusBadRequest, "invalid comment body")
		return
	}
	c := store.KanbanComment{
		CommentID:    uuid.NewString(),
		TaskID:       taskID,
		AuthorUserID: userID,
		Body:         body,
		CreatedAt:    time.Now().Unix(),
	}
	if err := s.store.CreateKanbanComment(c); err != nil {
		writeErr(w, http.StatusInternalServerError, "db error")
		return
	}
	s.hub.BroadcastEvent("kanban.updated", map[string]any{"action": "comment", "task_id": taskID, "comment": c}, "")
	writeJSON(w, http.StatusCreated, map[string]any{"comment": c})
}

func (s *Server) handleDeleteKanbanComment(w http.ResponseWriter, r *http.Request) {
	userID, _ := r.Context().Value(ctxUserID).(string)
	role, _ := r.Context().Value(ctxRole).(string)
	taskID := strings.TrimSpace(r.PathValue("id"))
	commentID := strings.TrimSpace(r.PathValue("comment_id"))
	if err := s.store.DeleteKanbanComment(taskID, commentID, userID, role); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, http.StatusNotFound, "comment not found")
			return
		}
		writeErr(w, http.StatusInternalServerError, "db error")
		return
	}
	s.hub.BroadcastEvent("kanban.updated", map[string]any{"action": "comment_deleted", "task_id": taskID, "comment_id": commentID}, "")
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
