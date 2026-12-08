package api

import (
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"

	"hypercord/server/internal/store"
)

func (s *Server) handleGetMediaState(w http.ResponseWriter, r *http.Request) {
	channelID := strings.TrimSpace(r.URL.Query().Get("channel_id"))
	if channelID == "" {
		channelID = "general"
	}
	if len(channelID) > 128 {
		writeErr(w, http.StatusBadRequest, "invalid channel_id")
		return
	}
	if channelID != "global" {
		userID, _ := r.Context().Value(ctxUserID).(string)
		role, _ := r.Context().Value(ctxRole).(string)
		allowed, err := s.store.CanUserAccessChannel(channelID, userID, role)
		if errors.Is(err, store.ErrNotFound) || (err == nil && !allowed) {
			writeErr(w, http.StatusNotFound, "not found")
			return
		}
		if err != nil {
			s.log.Error("media state channel access check failed", "channel_id", channelID, "err", err)
			writeErr(w, http.StatusInternalServerError, "db error")
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"state": s.hub.GetMediaState(channelID)})
}

const (
	maxSharedMediaBytes             int64 = 25 << 20
	sharedMediaRequestOverhead            = 64 << 10
	maxConcurrentSharedMediaUploads       = 4
)

func (s *Server) handleUploadSharedMedia(w http.ResponseWriter, r *http.Request) {
	if _, perms, ok := s.currentUserPermissions(r); !ok || !perms.CanUseSharedMedia {
		writeErr(w, http.StatusForbidden, "permission denied: can_use_shared_media")
		return
	}
	channelIDs := r.URL.Query()["channel_id"]
	if len(channelIDs) != 1 {
		writeErr(w, http.StatusBadRequest, "channel_id is required")
		return
	}
	channelID := strings.TrimSpace(channelIDs[0])
	if channelID == "" || len(channelID) > 128 {
		writeErr(w, http.StatusBadRequest, "invalid channel_id")
		return
	}

	userID, _ := r.Context().Value(ctxUserID).(string)
	role, _ := r.Context().Value(ctxRole).(string)
	if channelID != "global" {
		allowed, err := s.store.CanUserAccessChannel(channelID, userID, role)
		if errors.Is(err, store.ErrNotFound) || (err == nil && !allowed) {
			writeErr(w, http.StatusNotFound, "not found")
			return
		}
		if err != nil {
			s.log.Error("shared media upload channel access check failed", "channel_id", channelID, "err", err)
			writeErr(w, http.StatusInternalServerError, "db error")
			return
		}
	}

	select {
	case s.sharedMediaUploadSem <- struct{}{}:
		defer func() { <-s.sharedMediaUploadSem }()
	default:
		w.Header().Set("Retry-After", "2")
		writeErr(w, http.StatusTooManyRequests, "too many concurrent media uploads")
		return
	}

	if r.ContentLength > maxSharedMediaBytes+sharedMediaRequestOverhead {
		writeErr(w, http.StatusRequestEntityTooLarge, "media file too large")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxSharedMediaBytes+sharedMediaRequestOverhead)
	parseErr := r.ParseMultipartForm(1 << 20)
	if r.MultipartForm != nil {
		defer r.MultipartForm.RemoveAll()
	}
	if parseErr != nil {
		var maxErr *http.MaxBytesError
		if errors.As(parseErr, &maxErr) {
			writeErr(w, http.StatusRequestEntityTooLarge, "media file too large")
		} else {
			writeErr(w, http.StatusBadRequest, "invalid multipart form")
		}
		return
	}

	file, header, err := r.FormFile("file")
	if err != nil {
		writeErr(w, http.StatusBadRequest, "missing file")
		return
	}
	defer file.Close()

	ext := strings.ToLower(filepath.Ext(header.Filename))
	switch ext {
	case ".mp3", ".ogg", ".wav", ".m4a", ".aac", ".opus", ".flac", ".mp4", ".webm":
	default:
		writeErr(w, http.StatusBadRequest, "unsupported media format")
		return
	}
	if header.Size > maxSharedMediaBytes {
		writeErr(w, http.StatusRequestEntityTooLarge, "media file too large")
		return
	}

	dir := filepath.Join(s.cfg.DataDir, "shared_media")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		s.log.Error("create shared media directory failed", "err", err)
		writeErr(w, http.StatusInternalServerError, "storage error")
		return
	}
	mediaID := uuid.NewString() + ext
	dstPath := filepath.Join(dir, mediaID)
	dst, err := os.OpenFile(dstPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		s.log.Error("create shared media file failed", "err", err)
		writeErr(w, http.StatusInternalServerError, "storage error")
		return
	}
	written, copyErr := io.Copy(dst, io.LimitReader(file, maxSharedMediaBytes+1))
	syncErr := dst.Sync()
	closeErr := dst.Close()
	if copyErr != nil || syncErr != nil || closeErr != nil {
		_ = os.Remove(dstPath)
		s.log.Error("write shared media file failed", "copy_err", copyErr, "sync_err", syncErr, "close_err", closeErr)
		writeErr(w, http.StatusInternalServerError, "storage error")
		return
	}
	if written == 0 {
		_ = os.Remove(dstPath)
		writeErr(w, http.StatusBadRequest, "empty media file")
		return
	}
	if written > maxSharedMediaBytes {
		_ = os.Remove(dstPath)
		writeErr(w, http.StatusRequestEntityTooLarge, "media file too large")
		return
	}

	now := time.Now()
	ttlDays := s.cfg.FileTTLDays
	if ttlDays <= 0 || ttlDays > 3650 {
		ttlDays = 30
	}
	media := store.SharedMedia{
		MediaID: mediaID, ChannelID: channelID, UploaderUserID: userID,
		Size: written, CreatedAt: now.Unix(),
		ExpiresAt: now.Add(time.Duration(ttlDays) * 24 * time.Hour).Unix(),
	}
	if err := s.store.CreateSharedMediaWithinQuota(media, s.cfg.StorageQuotaBytes,
		store.DefaultSharedMediaQuotaPerUser, store.DefaultMaxSharedMediaItemsPerUser); err != nil {
		_ = os.Remove(dstPath)
		if errors.Is(err, store.ErrUploadLimitReached) {
			writeErr(w, http.StatusTooManyRequests, "shared media item limit reached")
			return
		}
		if errors.Is(err, store.ErrQuotaExceeded) {
			writeErr(w, http.StatusInsufficientStorage, "storage quota exceeded")
			return
		}
		s.log.Error("register shared media failed", "media_id", mediaID, "err", err)
		writeErr(w, http.StatusInternalServerError, "db error")
		return
	}

	title := strings.ToValidUTF8(strings.TrimSpace(header.Filename), "")
	if title == "" {
		title = mediaID
	}
	if runes := []rune(title); len(runes) > 255 {
		title = string(runes[:255])
	}
	writeJSON(w, http.StatusCreated, map[string]any{"id": mediaID, "url": "/api/media/" + mediaID, "title": title})
}

func validSharedMediaID(mediaID string) bool {
	if len(mediaID) < 40 || len(mediaID) > 48 {
		return false
	}
	ext := strings.ToLower(filepath.Ext(mediaID))
	switch ext {
	case ".mp3", ".ogg", ".wav", ".m4a", ".aac", ".opus", ".flac", ".mp4", ".webm":
	default:
		return false
	}
	if filepath.Ext(mediaID) != ext {
		return false
	}
	base := strings.TrimSuffix(mediaID, ext)
	parsed, err := uuid.Parse(base)
	return err == nil && parsed.String() == base
}

func sharedMediaContentType(mediaID string) string {
	switch strings.ToLower(filepath.Ext(mediaID)) {
	case ".mp3":
		return "audio/mpeg"
	case ".ogg", ".opus":
		return "audio/ogg"
	case ".wav":
		return "audio/wav"
	case ".m4a":
		return "audio/mp4"
	case ".aac":
		return "audio/aac"
	case ".flac":
		return "audio/flac"
	case ".mp4":
		return "video/mp4"
	case ".webm":
		return "video/webm"
	default:
		return "application/octet-stream"
	}
}

func (s *Server) handleDownloadSharedMedia(w http.ResponseWriter, r *http.Request) {
	mediaID := r.PathValue("id")
	if !validSharedMediaID(mediaID) {
		writeErr(w, http.StatusNotFound, "not found")
		return
	}
	media, err := s.store.GetSharedMedia(mediaID)
	if errors.Is(err, store.ErrNotFound) || (err == nil && media.ExpiresAt <= time.Now().Unix()) {
		writeErr(w, http.StatusNotFound, "not found")
		return
	}
	if err != nil {
		s.log.Error("shared media metadata lookup failed", "media_id", mediaID, "err", err)
		writeErr(w, http.StatusInternalServerError, "db error")
		return
	}

	if media.ChannelID != "global" {
		userID, _ := r.Context().Value(ctxUserID).(string)
		role, _ := r.Context().Value(ctxRole).(string)
		allowed, err := s.store.CanUserAccessChannel(media.ChannelID, userID, role)
		if errors.Is(err, store.ErrNotFound) || (err == nil && !allowed) {
			writeErr(w, http.StatusNotFound, "not found")
			return
		}
		if err != nil {
			s.log.Error("shared media download channel access check failed", "media_id", mediaID, "channel_id", media.ChannelID, "err", err)
			writeErr(w, http.StatusInternalServerError, "db error")
			return
		}
	}

	filePath := filepath.Join(s.cfg.DataDir, "shared_media", mediaID)
	file, err := os.Open(filePath)
	if err != nil {
		if os.IsNotExist(err) {
			writeErr(w, http.StatusNotFound, "not found")
		} else {
			s.log.Error("open shared media failed", "media_id", mediaID, "err", err)
			writeErr(w, http.StatusInternalServerError, "storage error")
		}
		return
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() != media.Size {
		s.log.Error("shared media file integrity check failed", "media_id", mediaID, "expected_size", media.Size, "err", err)
		writeErr(w, http.StatusInternalServerError, "storage integrity error")
		return
	}

	w.Header().Set("Content-Type", sharedMediaContentType(mediaID))
	w.Header().Set("Content-Disposition", "inline")
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeContent(w, r, mediaID, info.ModTime(), file)
}
