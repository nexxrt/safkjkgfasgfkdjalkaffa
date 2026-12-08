package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
)

// KanbanChecklistItem is a single subtask checkbox on a Kanban card.
type KanbanChecklistItem struct {
	ID   string `json:"id"`
	Text string `json:"text"`
	Done bool   `json:"done"`
}

// KanbanAttachmentRef references a client-encrypted E2EE file blob attached to a Kanban card.
// File decryption keys must be sealed client-side under the room key (SealedFileKey + KeyEpoch);
// raw plaintext FileKey is never persisted by the server.
type KanbanAttachmentRef struct {
	BlobID                string `json:"blob_id"`
	FileName              string `json:"file_name"`
	FileSize              int64  `json:"file_size"`
	SealedFileKey         string `json:"sealed_file_key,omitempty"`
	KeyEpoch              int    `json:"key_epoch,omitempty"`
	FileID                string `json:"file_id,omitempty"`
	FileChunkSize         int    `json:"file_chunk_size,omitempty"`
	FileChunkCount        int    `json:"file_chunk_count,omitempty"`
	FileEncryptionVersion int    `json:"file_encryption_version,omitempty"`
}

// KanbanTaskMeta holds extended fields stored on kanban_tasks (due_at, tags, checklist, E2EE attachments).
type KanbanTaskMeta struct {
	DueAt       *int64                `json:"due_at,omitempty"`
	Tags        []string              `json:"tags"`
	Checklist   []KanbanChecklistItem `json:"checklist"`
	Attachments []KanbanAttachmentRef `json:"attachments"`
}

// KanbanComment is a discussion comment attached to a Kanban card.
type KanbanComment struct {
	CommentID    string `json:"comment_id"`
	TaskID       string `json:"task_id"`
	AuthorUserID string `json:"author_user_id"`
	Body         string `json:"body"`
	CreatedAt    int64  `json:"created_at"`
}

func (s *Store) GetKanbanTaskMeta(taskID string) (KanbanTaskMeta, error) {
	var meta KanbanTaskMeta
	var due sql.NullInt64
	var tagsJSON, checklistJSON, attachJSON string
	err := s.DB.QueryRow(
		`SELECT due_at, tags_json, checklist_json, attachments_json FROM kanban_tasks WHERE task_id = ?`,
		taskID,
	).Scan(&due, &tagsJSON, &checklistJSON, &attachJSON)
	if errors.Is(err, sql.ErrNoRows) {
		return meta, ErrNotFound
	}
	if err != nil {
		return meta, err
	}
	if due.Valid {
		v := due.Int64
		meta.DueAt = &v
	}
	_ = json.Unmarshal([]byte(tagsJSON), &meta.Tags)
	_ = json.Unmarshal([]byte(checklistJSON), &meta.Checklist)
	_ = json.Unmarshal([]byte(attachJSON), &meta.Attachments)
	if meta.Tags == nil {
		meta.Tags = []string{}
	}
	if meta.Checklist == nil {
		meta.Checklist = []KanbanChecklistItem{}
	}
	if meta.Attachments == nil {
		meta.Attachments = []KanbanAttachmentRef{}
	}
	return meta, nil
}

func (s *Store) ListAllKanbanTaskMeta() (map[string]KanbanTaskMeta, error) {
	rows, err := s.DB.Query(`SELECT task_id, due_at, tags_json, checklist_json, attachments_json FROM kanban_tasks`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]KanbanTaskMeta)
	for rows.Next() {
		var id string
		var due sql.NullInt64
		var tagsJSON, checklistJSON, attachJSON string
		if err := rows.Scan(&id, &due, &tagsJSON, &checklistJSON, &attachJSON); err != nil {
			return nil, err
		}
		var m KanbanTaskMeta
		if due.Valid {
			v := due.Int64
			m.DueAt = &v
		}
		_ = json.Unmarshal([]byte(tagsJSON), &m.Tags)
		_ = json.Unmarshal([]byte(checklistJSON), &m.Checklist)
		_ = json.Unmarshal([]byte(attachJSON), &m.Attachments)
		if m.Tags == nil {
			m.Tags = []string{}
		}
		if m.Checklist == nil {
			m.Checklist = []KanbanChecklistItem{}
		}
		if m.Attachments == nil {
			m.Attachments = []KanbanAttachmentRef{}
		}
		out[id] = m
	}
	return out, rows.Err()
}

func (s *Store) UpdateKanbanTaskMeta(taskID string, meta KanbanTaskMeta) error {
	if meta.Tags == nil {
		meta.Tags = []string{}
	}
	if meta.Checklist == nil {
		meta.Checklist = []KanbanChecklistItem{}
	}
	if meta.Attachments == nil {
		meta.Attachments = []KanbanAttachmentRef{}
	}
	tagsB, err := json.Marshal(meta.Tags)
	if err != nil {
		return err
	}
	checkB, err := json.Marshal(meta.Checklist)
	if err != nil {
		return err
	}
	attB, err := json.Marshal(meta.Attachments)
	if err != nil {
		return err
	}
	res, err := s.DB.Exec(
		`UPDATE kanban_tasks SET due_at = ?, tags_json = ?, checklist_json = ?, attachments_json = ? WHERE task_id = ?`,
		meta.DueAt, string(tagsB), string(checkB), string(attB), taskID,
	)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) CreateKanbanComment(c KanbanComment) error {
	if strings.TrimSpace(c.Body) == "" {
		return ErrConflict
	}
	_, err := s.DB.Exec(
		`INSERT INTO kanban_comments (comment_id, task_id, author_user_id, body, created_at) VALUES (?, ?, ?, ?, ?)`,
		c.CommentID, c.TaskID, c.AuthorUserID, c.Body, c.CreatedAt,
	)
	return err
}

func (s *Store) ListKanbanComments(taskID string) ([]KanbanComment, error) {
	rows, err := s.DB.Query(
		`SELECT comment_id, task_id, author_user_id, body, created_at
		 FROM kanban_comments WHERE task_id = ? ORDER BY created_at ASC`, taskID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]KanbanComment, 0)
	for rows.Next() {
		var c KanbanComment
		if err := rows.Scan(&c.CommentID, &c.TaskID, &c.AuthorUserID, &c.Body, &c.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Store) DeleteKanbanComment(taskID, commentID, userID, role string) error {
	var res sql.Result
	var err error
	if role == "admin" {
		res, err = s.DB.Exec(`DELETE FROM kanban_comments WHERE task_id = ? AND comment_id = ?`, taskID, commentID)
	} else {
		res, err = s.DB.Exec(`DELETE FROM kanban_comments WHERE task_id = ? AND comment_id = ? AND author_user_id = ?`, taskID, commentID, userID)
	}
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// PollVote represents an anonymous-content option index vote on an E2EE poll message.
type PollVote struct {
	OptionIdx int    `json:"option_idx"`
	UserID    string `json:"user_id"`
}

func (s *Store) TogglePollVoteForUser(messageID string, optionIdx int, userID, role string, multi bool, now int64) (bool, error) {
	var active bool
	err := s.withMessageChannelAccess(messageID, userID, role, func(tx *sql.Tx) error {
		var deleted int
		if err := tx.QueryRow(`SELECT deleted FROM messages WHERE message_id = ?`, messageID).Scan(&deleted); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return ErrNotFound
			}
			return err
		}
		if deleted != 0 {
			return ErrNotFound
		}
		var exists int
		err := tx.QueryRow(`SELECT 1 FROM poll_votes WHERE message_id = ? AND option_idx = ? AND user_id = ?`, messageID, optionIdx, userID).Scan(&exists)
		if err == nil {
			_, delErr := tx.Exec(`DELETE FROM poll_votes WHERE message_id = ? AND option_idx = ? AND user_id = ?`, messageID, optionIdx, userID)
			active = false
			return delErr
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if !multi {
			if _, delErr := tx.Exec(`DELETE FROM poll_votes WHERE message_id = ? AND user_id = ?`, messageID, userID); delErr != nil {
				return delErr
			}
		}
		_, insErr := tx.Exec(`INSERT INTO poll_votes (message_id, option_idx, user_id, created_at) VALUES (?, ?, ?, ?)`, messageID, optionIdx, userID, now)
		active = true
		return insErr
	})
	return active, err
}

func (s *Store) ListPollVotes(messageID string) ([]PollVote, error) {
	rows, err := s.DB.Query(`SELECT option_idx, user_id FROM poll_votes WHERE message_id = ? ORDER BY option_idx ASC`, messageID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]PollVote, 0)
	for rows.Next() {
		var v PollVote
		if err := rows.Scan(&v.OptionIdx, &v.UserID); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}
