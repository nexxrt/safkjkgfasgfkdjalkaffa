package api

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/google/uuid"

	"hypercord/server/internal/store"
)

const maxUploadChunkBytes int64 = 4 << 20

func expectedChunkCount(size int64) int {
	if size <= 0 {
		return 0
	}
	return int((size + maxUploadChunkBytes - 1) / maxUploadChunkBytes)
}

func expectedChunkSize(size int64, index int) int64 {
	count := expectedChunkCount(size)
	if index < 0 || index >= count {
		return 0
	}
	remaining := size - int64(index)*maxUploadChunkBytes
	if remaining > maxUploadChunkBytes {
		return maxUploadChunkBytes
	}
	return remaining
}

func validBlobID(value string) bool {
	_, err := uuid.Parse(value)
	return err == nil
}

func (s *Server) handleCreateUpload(w http.ResponseWriter, r *http.Request) {
	userID, _ := r.Context().Value(ctxUserID).(string)
	if _, perms, ok := s.currentUserPermissions(r); !ok || !perms.CanUploadFiles {
		writeErr(w, http.StatusForbidden, "permission denied: can_upload_files")
		return
	}
	var req struct {
		Size       int64 `json:"size"`
		ChunkCount int   `json:"chunk_count"`
	}
	if err := decodeJSONBody(w, r, &req, 64*1024); err != nil || req.Size <= 0 || req.ChunkCount <= 0 {
		if err != nil {
			writeJSONDecodeError(w, err)
		} else {
			writeErr(w, http.StatusBadRequest, "invalid size or chunk_count")
		}
		return
	}
	if req.Size > s.cfg.MaxFileBytes {
		writeErr(w, http.StatusRequestEntityTooLarge, "file exceeds max size")
		return
	}
	if req.ChunkCount != expectedChunkCount(req.Size) {
		writeErr(w, http.StatusBadRequest, "chunk_count does not match file size")
		return
	}

	uploadID := uuid.NewString()
	now := time.Now().Unix()
	var exp *int64
	if s.cfg.FileTTLDays > 0 {
		v := now + int64(s.cfg.FileTTLDays)*86400
		exp = &v
	}
	blob := store.Blob{
		BlobID:         uploadID,
		UploaderUserID: userID,
		Size:           req.Size,
		Status:         "uploading",
		ChunkCount:     req.ChunkCount,
		CreatedAt:      now,
		ExpiresAt:      exp,
	}
	if err := s.store.CreateBlobWithinQuota(blob, s.cfg.StorageQuotaBytes); err != nil {
		if errors.Is(err, store.ErrUploadLimitReached) {
			writeErr(w, http.StatusTooManyRequests, "file count or active upload limit reached")
		} else if errors.Is(err, store.ErrQuotaExceeded) {
			writeErr(w, http.StatusInsufficientStorage, "storage quota exceeded")
		} else {
			writeErr(w, http.StatusInternalServerError, "db error")
		}
		return
	}
	if err := os.MkdirAll(filepath.Join(s.store.DataDir, "uploads", uploadID), 0o700); err != nil {
		_ = s.store.DeleteBlob(uploadID)
		writeErr(w, http.StatusInternalServerError, "fs error")
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"upload_id": uploadID})
}

func (s *Server) handleUploadChunk(w http.ResponseWriter, r *http.Request) {
	userID, _ := r.Context().Value(ctxUserID).(string)
	uploadID := r.PathValue("upload_id")
	if !validBlobID(uploadID) {
		writeErr(w, http.StatusBadRequest, "invalid upload_id")
		return
	}
	n, err := strconv.Atoi(r.PathValue("n"))
	if err != nil || n < 0 {
		writeErr(w, http.StatusBadRequest, "invalid chunk index")
		return
	}
	b, err := s.store.GetBlob(uploadID)
	if err == nil && b.ExpiresAt != nil && *b.ExpiresAt < time.Now().Unix() {
		writeErr(w, http.StatusNotFound, "blob not found")
		return
	}
	if err != nil || b.Status != "uploading" || b.UploaderUserID != userID || b.ChunkCount != expectedChunkCount(b.Size) {
		writeErr(w, http.StatusNotFound, "upload not found")
		return
	}
	expectedSize := expectedChunkSize(b.Size, n)
	if expectedSize == 0 {
		writeErr(w, http.StatusBadRequest, "invalid chunk index")
		return
	}

	uploadDir := filepath.Join(s.store.DataDir, "uploads", uploadID)
	if err := os.MkdirAll(uploadDir, 0o700); err != nil {
		writeErr(w, http.StatusInternalServerError, "fs error")
		return
	}
	tmp, err := os.CreateTemp(uploadDir, fmt.Sprintf(".%d-*.part", n))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "fs error")
		return
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }()
	written, copyErr := io.Copy(tmp, io.LimitReader(r.Body, expectedSize+1))
	if copyErr != nil {
		_ = tmp.Close()
		writeErr(w, http.StatusInternalServerError, "write error")
		return
	}
	if written != expectedSize {
		_ = tmp.Close()
		writeErr(w, http.StatusBadRequest, "chunk size does not match declared file size")
		return
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		writeErr(w, http.StatusInternalServerError, "write error")
		return
	}
	if err := tmp.Close(); err != nil {
		writeErr(w, http.StatusInternalServerError, "write error")
		return
	}
	chunkPath := filepath.Join(uploadDir, fmt.Sprintf("%d.part", n))
	if err := os.Rename(tmpName, chunkPath); err != nil {
		writeErr(w, http.StatusInternalServerError, "write error")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// handleUploadStatus returns received chunk indices for Resumable File Transfer v3.
func (s *Server) handleUploadStatus(w http.ResponseWriter, r *http.Request) {
	userID, _ := r.Context().Value(ctxUserID).(string)
	uploadID := r.PathValue("upload_id")
	if !validBlobID(uploadID) {
		writeErr(w, http.StatusBadRequest, "invalid upload_id")
		return
	}
	b, err := s.store.GetBlob(uploadID)
	if err != nil || b.UploaderUserID != userID {
		writeErr(w, http.StatusNotFound, "upload not found")
		return
	}
	if b.ExpiresAt != nil && *b.ExpiresAt < time.Now().Unix() {
		writeErr(w, http.StatusNotFound, "upload expired")
		return
	}
	received := make([]int, 0, b.ChunkCount)
	if b.Status == "complete" {
		for i := 0; i < b.ChunkCount; i++ {
			received = append(received, i)
		}
	} else {
		uploadDir := filepath.Join(s.store.DataDir, "uploads", uploadID)
		for i := 0; i < b.ChunkCount; i++ {
			chunkPath := filepath.Join(uploadDir, fmt.Sprintf("%d.part", i))
			if st, err := os.Stat(chunkPath); err == nil && st.Size() == expectedChunkSize(b.Size, i) {
				received = append(received, i)
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"upload_id":       b.BlobID,
		"status":          b.Status,
		"size":            b.Size,
		"chunk_count":     b.ChunkCount,
		"received_chunks": received,
	})
}

func (s *Server) handleCompleteUpload(w http.ResponseWriter, r *http.Request) {
	userID, _ := r.Context().Value(ctxUserID).(string)
	uploadID := r.PathValue("upload_id")
	if !validBlobID(uploadID) {
		writeErr(w, http.StatusBadRequest, "invalid upload_id")
		return
	}
	b, err := s.store.GetBlob(uploadID)
	if err == nil && b.ExpiresAt != nil && *b.ExpiresAt < time.Now().Unix() {
		writeErr(w, http.StatusNotFound, "blob not found")
		return
	}
	if err != nil || b.Status != "uploading" || b.UploaderUserID != userID || b.ChunkCount != expectedChunkCount(b.Size) {
		writeErr(w, http.StatusNotFound, "upload not found")
		return
	}
	if err := s.store.ClaimBlobCompletion(uploadID, userID, b.Size, time.Now().Unix()); err != nil {
		writeErr(w, http.StatusConflict, "upload is already being completed or is no longer active")
		return
	}
	completed := false
	defer func() {
		if !completed {
			_ = s.store.ReleaseBlobCompletion(uploadID, userID)
		}
	}()
	if b.Size <= 0 || b.Size > s.cfg.MaxFileBytes {
		writeErr(w, http.StatusRequestEntityTooLarge, "file exceeds max size")
		return
	}

	blobDir := filepath.Join(s.store.DataDir, "blobs", uploadID[:2])
	if err := os.MkdirAll(blobDir, 0o750); err != nil {
		writeErr(w, http.StatusInternalServerError, "fs error")
		return
	}
	out, err := os.CreateTemp(blobDir, "."+uploadID+"-*.tmp")
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "fs error")
		return
	}
	tmpPath := out.Name()
	defer func() { _ = os.Remove(tmpPath) }()

	var totalSize int64
	for i := 0; i < b.ChunkCount; i++ {
		chunkPath := filepath.Join(s.store.DataDir, "uploads", uploadID, fmt.Sprintf("%d.part", i))
		chunk, openErr := os.Open(chunkPath)
		if openErr != nil {
			_ = out.Close()
			writeErr(w, http.StatusBadRequest, fmt.Sprintf("missing chunk %d", i))
			return
		}
		expectedSize := expectedChunkSize(b.Size, i)
		info, statErr := chunk.Stat()
		if statErr != nil || info.Size() != expectedSize {
			_ = chunk.Close()
			_ = out.Close()
			writeErr(w, http.StatusBadRequest, fmt.Sprintf("invalid chunk %d size", i))
			return
		}
		written, copyErr := io.CopyN(out, chunk, expectedSize)
		_ = chunk.Close()
		if copyErr != nil || written != expectedSize {
			_ = out.Close()
			writeErr(w, http.StatusBadRequest, fmt.Sprintf("invalid chunk %d", i))
			return
		}
		totalSize += written
	}
	if totalSize != b.Size || totalSize > s.cfg.MaxFileBytes {
		_ = out.Close()
		writeErr(w, http.StatusBadRequest, "assembled file size does not match reservation")
		return
	}
	if err := out.Sync(); err != nil {
		_ = out.Close()
		writeErr(w, http.StatusInternalServerError, "write error")
		return
	}
	if err := out.Close(); err != nil {
		writeErr(w, http.StatusInternalServerError, "write error")
		return
	}

	finalPath := filepath.Join(blobDir, uploadID)
	if err := os.Rename(tmpPath, finalPath); err != nil {
		writeErr(w, http.StatusInternalServerError, "finalize error")
		return
	}
	if err := s.store.CompleteBlobForUser(uploadID, userID, totalSize, time.Now().Unix()); err != nil {
		_ = os.Remove(finalPath)
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, http.StatusConflict, "upload is no longer active")
		} else {
			writeErr(w, http.StatusInternalServerError, "db error")
		}
		return
	}
	completed = true
	s.removeUploadArtifacts(uploadID)
	writeJSON(w, http.StatusOK, map[string]any{"blob_id": uploadID, "size": totalSize})
}

func (s *Server) handleDownloadFile(w http.ResponseWriter, r *http.Request) {
	blobID := r.PathValue("blob_id")
	if !validBlobID(blobID) {
		writeErr(w, http.StatusBadRequest, "invalid blob_id")
		return
	}
	b, err := s.store.GetBlob(blobID)
	if err == nil && b.ExpiresAt != nil && *b.ExpiresAt < time.Now().Unix() {
		writeErr(w, http.StatusNotFound, "blob not found")
		return
	}
	if err != nil || b.Status != "complete" {
		writeErr(w, http.StatusNotFound, "file not found")
		return
	}
	finalPath := filepath.Join(s.store.DataDir, "blobs", blobID[:2], blobID)
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", "attachment; filename=\"encrypted-blob.bin\"")
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeFile(w, r, finalPath)
}

func (s *Server) handleListFiles(w http.ResponseWriter, r *http.Request) {
	userID, _ := r.Context().Value(ctxUserID).(string)
	role, _ := r.Context().Value(ctxRole).(string)
	var blobs []store.Blob
	var err error
	if role == "admin" {
		blobs, err = s.store.ListCompleteBlobsAt(time.Now().Unix())
	} else {
		blobs, err = s.store.ListCompleteBlobsForUserAt(userID, time.Now().Unix())
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "db error")
		return
	}
	if blobs == nil {
		blobs = []store.Blob{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"files": blobs})
}

func (s *Server) removeUploadArtifacts(blobID string) {
	if !validBlobID(blobID) {
		s.log.Warn("skip upload cleanup for invalid blob identifier", "blob_id", blobID)
		return
	}
	if err := os.RemoveAll(filepath.Join(s.store.DataDir, "uploads", blobID)); err != nil {
		s.log.Warn("remove upload chunks failed", "blob_id", blobID, "err", err)
	}
}

func (s *Server) removeBlobArtifacts(blobID string) {
	if !validBlobID(blobID) {
		s.log.Warn("skip blob cleanup for invalid identifier", "blob_id", blobID)
		return
	}
	blobPath := filepath.Join(s.store.DataDir, "blobs", blobID[:2], blobID)
	if err := os.Remove(blobPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		s.log.Warn("remove blob file failed", "blob_id", blobID, "err", err)
	}
	s.removeUploadArtifacts(blobID)
	_ = os.Remove(filepath.Dir(blobPath))
}

func (s *Server) handleDeleteAllFiles(w http.ResponseWriter, r *http.Request) {
	role, _ := r.Context().Value(ctxRole).(string)
	if role != "admin" {
		writeErr(w, http.StatusForbidden, "admin only")
		return
	}
	ids, err := s.store.DeleteAllBlobs()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "db error")
		return
	}
	for _, id := range ids {
		s.removeBlobArtifacts(id)
	}
	s.hub.BroadcastEvent("file.deleted", map[string]any{"all": true}, "")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "deleted": len(ids)})
}

func (s *Server) handleDeleteFile(w http.ResponseWriter, r *http.Request) {
	blobID := r.PathValue("blob_id")
	if !validBlobID(blobID) {
		writeErr(w, http.StatusBadRequest, "invalid blob_id")
		return
	}
	b, err := s.store.GetBlob(blobID)
	if err != nil {
		writeErr(w, http.StatusNotFound, "file not found")
		return
	}
	userID, _ := r.Context().Value(ctxUserID).(string)
	role, _ := r.Context().Value(ctxRole).(string)
	if role != "admin" && b.UploaderUserID != userID {
		writeErr(w, http.StatusForbidden, "only the uploader or an admin can delete this file")
		return
	}
	if role == "admin" {
		err = s.store.DeleteBlob(blobID)
	} else {
		err = s.store.DeleteBlobForUser(blobID, userID)
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "db error")
		return
	}
	s.removeBlobArtifacts(blobID)
	s.hub.BroadcastEvent("file.deleted", map[string]any{"blob_id": blobID}, "")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleQuota(w http.ResponseWriter, r *http.Request) {
	used, err := s.store.TotalStoredBytesAt(time.Now().Unix())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "db error")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"used_bytes":  used,
		"quota_bytes": s.cfg.StorageQuotaBytes,
	})
}
