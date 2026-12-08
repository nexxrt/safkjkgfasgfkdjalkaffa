package kanban

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"hypercord/server/internal/store"
)

var (
	ErrModuleDisabled = errors.New("kanban module is disabled")
	ErrInvalidInput   = errors.New("invalid kanban input")
	ErrNotFound       = errors.New("kanban task not found")
)

// EnrichedTask combines a persisted KanbanTask row with its structured metadata.
type EnrichedTask struct {
	store.KanbanTask
	DueAt       *int64                      `json:"due_at,omitempty"`
	Tags        []string                    `json:"tags"`
	Checklist   []store.KanbanChecklistItem `json:"checklist"`
	Attachments []store.KanbanAttachmentRef `json:"attachments"`
}

// ListFilter filters Kanban tasks for REST and MCP callers.
type ListFilter struct {
	ColumnID    string
	Priority    string
	AssigneeRef string
	Search      string
	Limit       int
	Offset      int
}

// ListResult contains filtered tasks, total match count, and per-column summary.
type ListResult struct {
	Tasks   []EnrichedTask `json:"tasks"`
	Total   int            `json:"total"`
	Columns map[string]int `json:"columns"`
}

// CreateTaskInput holds validated fields for creating a Kanban task.
type CreateTaskInput struct {
	Title       string
	Description string
	ColumnID    string
	Priority    string
	AssigneeRef string
	Position    *int
	DueAt       *int64
	Tags        []string
	Checklist   []store.KanbanChecklistItem
	Attachments []store.KanbanAttachmentRef
	StrictEnums bool // When true (MCP), invalid non-empty column/priority fails instead of defaulting
}

// UpdateTaskInput holds partial update fields for a Kanban task.
type UpdateTaskInput struct {
	Title       *string
	Description *string
	ColumnID    *string
	Priority    *string
	AssigneeRef *string
	Position    *int
	DueAt       *int64
	ClearDueAt  bool
	Tags        *[]string
	Checklist   *[]store.KanbanChecklistItem
	Attachments *[]store.KanbanAttachmentRef
}

// Broadcaster publishes real-time Kanban events to connected WebSocket clients.
type Broadcaster func(eventType string, payload map[string]any)

// Service is the single backend owner of the builtin.kanban vertical slice.
// Both HTTP API handlers and MCP tools delegate through Service so validation,
// audit logging, WebSocket broadcasts, and module-enabled enforcement never diverge.
type Service struct {
	store     *store.Store
	broadcast Broadcaster
	isEnabled func() bool
}

// NewService constructs a Kanban domain service backed by store, broadcaster, and module gate.
func NewService(st *store.Store, broadcast Broadcaster, isEnabled func() bool) *Service {
	return &Service{
		store:     st,
		broadcast: broadcast,
		isEnabled: isEnabled,
	}
}

// SetEnabledChecker updates the live module-enabled gate (e.g. after module registry init).
func (s *Service) SetEnabledChecker(fn func() bool) {
	s.isEnabled = fn
}

func (s *Service) checkEnabled() error {
	if s.isEnabled != nil && !s.isEnabled() {
		return ErrModuleDisabled
	}
	return nil
}

// ValidColumn reports whether col is a supported Kanban board column.
func ValidColumn(col string) bool {
	switch col {
	case "todo", "in_progress", "review", "done":
		return true
	default:
		return false
	}
}

// ValidPriority reports whether prio is a supported Kanban priority.
func ValidPriority(prio string) bool {
	switch prio {
	case "low", "medium", "high":
		return true
	default:
		return false
	}
}

// MergeTask merges a KanbanTask row with its structured metadata, initializing nil slices to [].
func MergeTask(t store.KanbanTask, meta store.KanbanTaskMeta) EnrichedTask {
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
	return EnrichedTask{
		KanbanTask:  t,
		DueAt:       meta.DueAt,
		Tags:        tags,
		Checklist:   checklist,
		Attachments: attachments,
	}
}

func (s *Service) resolveAssigneeRef(raw string) string {
	ref := strings.TrimSpace(raw)
	if ref == "" || s.store == nil {
		return ""
	}
	if u, err := s.store.GetUserByUsernameOrID(ref); err == nil && !u.Disabled {
		return u.UserID
	}
	return ref
}

func (s *Service) recordMutation(actorUserID, action, taskID string, before, after *store.KanbanTask, ts int64) {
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

func (s *Service) emitBroadcast(payload map[string]any) {
	if s.broadcast != nil {
		s.broadcast("kanban.updated", payload)
	}
}

// ListTasks returns enriched tasks matching filter along with column counts.
func (s *Service) ListTasks(filter ListFilter) (ListResult, error) {
	if err := s.checkEnabled(); err != nil {
		return ListResult{}, err
	}
	if filter.ColumnID != "" && !ValidColumn(filter.ColumnID) {
		return ListResult{}, fmt.Errorf("%w: invalid column_id %q", ErrInvalidInput, filter.ColumnID)
	}
	if filter.Priority != "" && !ValidPriority(filter.Priority) {
		return ListResult{}, fmt.Errorf("%w: invalid priority %q", ErrInvalidInput, filter.Priority)
	}
	assigneeID := ""
	if strings.TrimSpace(filter.AssigneeRef) != "" {
		assigneeID = s.resolveAssigneeRef(filter.AssigneeRef)
	}

	all, err := s.store.ListKanbanTasks()
	if err != nil {
		return ListResult{}, err
	}
	metas, _ := s.store.ListAllKanbanTaskMeta()

	summary := map[string]int{"todo": 0, "in_progress": 0, "review": 0, "done": 0}
	filtered := make([]EnrichedTask, 0, len(all))
	q := strings.ToLower(strings.TrimSpace(filter.Search))
	for _, t := range all {
		summary[t.ColumnID]++
		if filter.ColumnID != "" && t.ColumnID != filter.ColumnID {
			continue
		}
		if filter.Priority != "" && t.Priority != filter.Priority {
			continue
		}
		if assigneeID != "" && t.AssigneeID != assigneeID {
			continue
		}
		if q != "" && !strings.Contains(strings.ToLower(t.Title), q) && !strings.Contains(strings.ToLower(t.Description), q) {
			continue
		}
		filtered = append(filtered, MergeTask(t, metas[t.TaskID]))
	}
	total := len(filtered)
	offset := filter.Offset
	if offset < 0 {
		offset = 0
	}
	if filter.Limit > 0 {
		if offset >= total {
			filtered = []EnrichedTask{}
		} else {
			end := offset + filter.Limit
			if end > total {
				end = total
			}
			filtered = filtered[offset:end]
		}
	} else if offset > 0 {
		if offset >= total {
			filtered = []EnrichedTask{}
		} else {
			filtered = filtered[offset:]
		}
	}

	return ListResult{
		Tasks:   filtered,
		Total:   total,
		Columns: summary,
	}, nil
}

// GetTask loads a single enriched Kanban task by ID.
func (s *Service) GetTask(taskID string) (EnrichedTask, error) {
	if err := s.checkEnabled(); err != nil {
		return EnrichedTask{}, err
	}
	id := strings.TrimSpace(taskID)
	if id == "" {
		return EnrichedTask{}, fmt.Errorf("%w: missing task id", ErrInvalidInput)
	}
	task, err := s.store.GetKanbanTask(id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return EnrichedTask{}, ErrNotFound
		}
		return EnrichedTask{}, err
	}
	meta, _ := s.store.GetKanbanTaskMeta(id)
	return MergeTask(task, meta), nil
}

// CreateTask validates input, persists the task & metadata, records an audit event, and broadcasts.
func (s *Service) CreateTask(actorUserID string, in CreateTaskInput) (EnrichedTask, error) {
	if err := s.checkEnabled(); err != nil {
		return EnrichedTask{}, err
	}
	title := strings.TrimSpace(in.Title)
	if title == "" || len([]rune(title)) > 200 {
		return EnrichedTask{}, fmt.Errorf("%w: invalid title", ErrInvalidInput)
	}
	desc := strings.TrimSpace(in.Description)
	if len([]rune(desc)) > 8000 {
		return EnrichedTask{}, fmt.Errorf("%w: description exceeds 8000 characters", ErrInvalidInput)
	}
	col := strings.TrimSpace(in.ColumnID)
	if col == "" {
		col = "todo"
	} else if !ValidColumn(col) {
		if in.StrictEnums {
			return EnrichedTask{}, fmt.Errorf("%w: invalid column_id %q", ErrInvalidInput, col)
		}
		col = "todo"
	}
	prio := strings.TrimSpace(in.Priority)
	if prio == "" {
		prio = "medium"
	} else if !ValidPriority(prio) {
		if in.StrictEnums {
			return EnrichedTask{}, fmt.Errorf("%w: invalid priority %q", ErrInvalidInput, prio)
		}
		prio = "medium"
	}
	assigneeID := s.resolveAssigneeRef(in.AssigneeRef)
	if ok, err := s.store.ValidateActiveAssignee(assigneeID); err != nil {
		return EnrichedTask{}, err
	} else if !ok {
		return EnrichedTask{}, fmt.Errorf("%w: assignee_id %q does not match an active user", ErrInvalidInput, assigneeID)
	}
	atts, attErr := sanitizeAttachments(in.Attachments)
	if attErr != nil {
		return EnrichedTask{}, fmt.Errorf("%w: %s", ErrInvalidInput, attErr.Error())
	}

	now := time.Now().Unix()
	pos := int(now % 1000000)
	if in.Position != nil {
		pos = *in.Position
	}
	t := store.KanbanTask{
		TaskID:      uuid.NewString(),
		Title:       title,
		Description: desc,
		ColumnID:    col,
		Priority:    prio,
		AssigneeID:  assigneeID,
		Position:    pos,
		CreatedBy:   actorUserID,
		UpdatedBy:   actorUserID,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	if err := s.store.CreateKanbanTask(t); err != nil {
		return EnrichedTask{}, err
	}
	meta := store.KanbanTaskMeta{
		DueAt:       in.DueAt,
		Tags:        sanitizeTags(in.Tags),
		Checklist:   sanitizeChecklist(in.Checklist),
		Attachments: atts,
	}
	if err := s.store.UpdateKanbanTaskMeta(t.TaskID, meta); err != nil {
		return EnrichedTask{}, err
	}
	enriched := MergeTask(t, meta)
	s.recordMutation(actorUserID, "create", t.TaskID, nil, &t, now)
	s.emitBroadcast(map[string]any{"action": "create", "task": enriched})
	return enriched, nil
}

// UpdateTask partially updates a Kanban task and/or its metadata, records an audit event, and broadcasts.
func (s *Service) UpdateTask(actorUserID, taskID string, in UpdateTaskInput) (EnrichedTask, error) {
	if err := s.checkEnabled(); err != nil {
		return EnrichedTask{}, err
	}
	id := strings.TrimSpace(taskID)
	if id == "" {
		return EnrichedTask{}, fmt.Errorf("%w: missing task id", ErrInvalidInput)
	}
	before, err := s.store.GetKanbanTask(id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return EnrichedTask{}, ErrNotFound
		}
		return EnrichedTask{}, err
	}
	cur := before
	if in.Title != nil {
		title := strings.TrimSpace(*in.Title)
		if title == "" || len([]rune(title)) > 200 {
			return EnrichedTask{}, fmt.Errorf("%w: invalid title", ErrInvalidInput)
		}
		cur.Title = title
	}
	if in.Description != nil {
		desc := strings.TrimSpace(*in.Description)
		if len([]rune(desc)) > 8000 {
			return EnrichedTask{}, fmt.Errorf("%w: description exceeds 8000 characters", ErrInvalidInput)
		}
		cur.Description = desc
	}
	if in.ColumnID != nil {
		col := strings.TrimSpace(*in.ColumnID)
		if !ValidColumn(col) {
			return EnrichedTask{}, fmt.Errorf("%w: invalid column_id %q", ErrInvalidInput, col)
		}
		cur.ColumnID = col
	}
	if in.Priority != nil {
		prio := strings.TrimSpace(*in.Priority)
		if !ValidPriority(prio) {
			return EnrichedTask{}, fmt.Errorf("%w: invalid priority %q", ErrInvalidInput, prio)
		}
		cur.Priority = prio
	}
	if in.AssigneeRef != nil {
		assigneeID := s.resolveAssigneeRef(*in.AssigneeRef)
		if ok, err := s.store.ValidateActiveAssignee(assigneeID); err != nil {
			return EnrichedTask{}, err
		} else if !ok {
			return EnrichedTask{}, fmt.Errorf("%w: assignee_id %q does not match an active user", ErrInvalidInput, assigneeID)
		}
		cur.AssigneeID = assigneeID
	}
	if in.Position != nil {
		cur.Position = *in.Position
	}

	var validatedAtts []store.KanbanAttachmentRef
	if in.Attachments != nil {
		atts, attErr := sanitizeAttachments(*in.Attachments)
		if attErr != nil {
			return EnrichedTask{}, fmt.Errorf("%w: %s", ErrInvalidInput, attErr.Error())
		}
		validatedAtts = atts
	}

	cur.UpdatedBy = actorUserID
	cur.UpdatedAt = time.Now().Unix()
	if err := s.store.UpdateKanbanTask(cur); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return EnrichedTask{}, ErrNotFound
		}
		return EnrichedTask{}, err
	}
	if before != cur {
		action := "update"
		if before.ColumnID != cur.ColumnID && before.Title == cur.Title && before.Description == cur.Description && before.Priority == cur.Priority && before.AssigneeID == cur.AssigneeID {
			action = "move"
		} else if before.AssigneeID != cur.AssigneeID && before.Title == cur.Title && before.Description == cur.Description && before.Priority == cur.Priority && before.ColumnID == cur.ColumnID {
			action = "assign"
		}
		s.recordMutation(actorUserID, action, cur.TaskID, &before, &cur, cur.UpdatedAt)
	}

	meta, _ := s.store.GetKanbanTaskMeta(cur.TaskID)
	metaChanged := false
	if in.ClearDueAt {
		meta.DueAt = nil
		metaChanged = true
	} else if in.DueAt != nil {
		v := *in.DueAt
		meta.DueAt = &v
		metaChanged = true
	}
	if in.Tags != nil {
		meta.Tags = sanitizeTags(*in.Tags)
		metaChanged = true
	}
	if in.Checklist != nil {
		meta.Checklist = sanitizeChecklist(*in.Checklist)
		metaChanged = true
	}
	if in.Attachments != nil {
		meta.Attachments = validatedAtts
		metaChanged = true
	}
	if metaChanged {
		if err := s.store.UpdateKanbanTaskMeta(cur.TaskID, meta); err != nil {
			return EnrichedTask{}, err
		}
	}
	enriched := MergeTask(cur, meta)
	s.emitBroadcast(map[string]any{"action": "update", "task": enriched})
	return enriched, nil
}

// MoveTask moves a Kanban task to columnID with an optional position.
func (s *Service) MoveTask(actorUserID, taskID, columnID string, position *int) (EnrichedTask, error) {
	col := columnID
	return s.UpdateTask(actorUserID, taskID, UpdateTaskInput{
		ColumnID: &col,
		Position: position,
	})
}

// AssignTask assigns or unassigns a Kanban task by user_id or @username.
func (s *Service) AssignTask(actorUserID, taskID, assigneeRef string) (EnrichedTask, error) {
	ref := assigneeRef
	return s.UpdateTask(actorUserID, taskID, UpdateTaskInput{
		AssigneeRef: &ref,
	})
}

// DeleteTask deletes a Kanban task, records an audit event, and broadcasts deletion.
func (s *Service) DeleteTask(actorUserID, taskID string) error {
	if err := s.checkEnabled(); err != nil {
		return err
	}
	id := strings.TrimSpace(taskID)
	if id == "" {
		return fmt.Errorf("%w: missing task id", ErrInvalidInput)
	}
	before, err := s.store.GetKanbanTask(id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return ErrNotFound
		}
		return err
	}
	if err := s.store.DeleteKanbanTask(id); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return ErrNotFound
		}
		return err
	}
	s.recordMutation(actorUserID, "delete", id, &before, nil, time.Now().Unix())
	s.emitBroadcast(map[string]any{"action": "delete", "task_id": id})
	return nil
}

// ListComments returns all comments for taskID.
func (s *Service) ListComments(taskID string) ([]store.KanbanComment, error) {
	if err := s.checkEnabled(); err != nil {
		return nil, err
	}
	id := strings.TrimSpace(taskID)
	if _, err := s.store.GetKanbanTask(id); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return s.store.ListKanbanComments(id)
}

// CreateComment adds a comment to taskID and broadcasts the update.
func (s *Service) CreateComment(actorUserID, taskID, rawBody string) (store.KanbanComment, error) {
	if err := s.checkEnabled(); err != nil {
		return store.KanbanComment{}, err
	}
	id := strings.TrimSpace(taskID)
	if _, err := s.store.GetKanbanTask(id); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return store.KanbanComment{}, ErrNotFound
		}
		return store.KanbanComment{}, err
	}
	body := strings.TrimSpace(rawBody)
	if body == "" || len([]rune(body)) > 4000 {
		return store.KanbanComment{}, fmt.Errorf("%w: invalid comment body", ErrInvalidInput)
	}
	c := store.KanbanComment{
		CommentID:    uuid.NewString(),
		TaskID:       id,
		AuthorUserID: actorUserID,
		Body:         body,
		CreatedAt:    time.Now().Unix(),
	}
	if err := s.store.CreateKanbanComment(c); err != nil {
		return store.KanbanComment{}, err
	}
	s.emitBroadcast(map[string]any{"action": "comment", "task_id": id, "comment": c})
	return c, nil
}

// DeleteComment removes a Kanban comment if owned by actor or actor is admin.
func (s *Service) DeleteComment(actorUserID, actorRole, taskID, commentID string) error {
	if err := s.checkEnabled(); err != nil {
		return err
	}
	id := strings.TrimSpace(taskID)
	cid := strings.TrimSpace(commentID)
	if err := s.store.DeleteKanbanComment(id, cid, actorUserID, actorRole); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return ErrNotFound
		}
		return err
	}
	s.emitBroadcast(map[string]any{"action": "comment_deleted", "task_id": id, "comment_id": cid})
	return nil
}

// ListEvents returns Kanban audit events newer than afterID.
func (s *Service) ListEvents(afterID int64, taskID string, limit int) ([]store.KanbanEvent, int64, int64, error) {
	if err := s.checkEnabled(); err != nil {
		return nil, afterID, 0, err
	}
	if afterID < 0 {
		afterID = 0
	}
	if limit <= 0 || limit > 200 {
		limit = 100
	}
	events, err := s.store.ListKanbanEvents(afterID, strings.TrimSpace(taskID), limit)
	if err != nil {
		return nil, afterID, 0, err
	}
	latestID, err := s.store.LatestKanbanEventID()
	if err != nil {
		return nil, afterID, 0, err
	}
	nextAfterID := afterID
	if len(events) > 0 {
		nextAfterID = events[len(events)-1].EventID
	}
	return events, nextAfterID, latestID, nil
}

func sanitizeTags(raw []string) []string {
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

func sanitizeChecklist(items []store.KanbanChecklistItem) []store.KanbanChecklistItem {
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

func sanitizeAttachments(raw []store.KanbanAttachmentRef) ([]store.KanbanAttachmentRef, error) {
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
