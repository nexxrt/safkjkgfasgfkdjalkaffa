package main

import (
	"bufio"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"hypercord/server/internal/api"
	"hypercord/server/internal/auth"
	"hypercord/server/internal/config"
	"hypercord/server/internal/push"
	"hypercord/server/internal/store"
	"hypercord/server/internal/ws"

	"github.com/google/uuid"
)

func main() {
	loadDotEnv(".env")
	loadDotEnv(filepath.Join("..", ".env"))

	cfg := config.Load()
	lvl := slog.LevelInfo
	switch strings.ToLower(strings.TrimSpace(os.Getenv("LOG_LEVEL"))) {
	case "production", "warn":
		lvl = slog.LevelWarn
	case "debug", "verbose":
		lvl = slog.LevelDebug
	}
	log := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: lvl}))

	st, err := store.Open(cfg.DataDir)
	if err != nil {
		log.Error("failed to open store", "err", err)
		os.Exit(1)
	}
	defer func() { _ = st.Close() }()
	recovered, err := st.RecoverInterruptedBlobCompletions()
	if err != nil {
		log.Error("recover interrupted uploads failed", "err", err)
		os.Exit(1)
	}
	if recovered > 0 {
		log.Warn("recovered interrupted uploads", "count", recovered)
	}
	runExpiredCleanup(st, log)

	am := auth.NewManager()
	hub := ws.NewHub(st, log)
	pushEnabled := false
	if credFile := strings.TrimSpace(os.Getenv("FIREBASE_CREDENTIALS_FILE")); credFile != "" {
		if ps, err := push.NewSender(credFile, log); err != nil {
			log.Warn("fcm push disabled", "err", err)
		} else if ps != nil {
			hub.SetPushSender(ps)
			pushEnabled = true
			log.Info("fcm push enabled")
		}
	}
	srv := api.NewServer(cfg, st, am, hub, log)

	httpServer := &http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           srv.Routes(),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       90 * time.Second,
		MaxHeaderBytes:    32 * 1024,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if pushEnabled {
		hub.StartPushWorkers(ctx)
		defer hub.StopPushWorkers()
	}

	go func() {
		ticker := time.NewTicker(1 * time.Hour)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				runExpiredCleanup(st, log)
			}
		}
	}()

	go func() {
		log.Info("HyperCord server listening", "addr", cfg.HTTPAddr, "data_dir", cfg.DataDir, "max_users", cfg.MaxUsers)
		if err := httpServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Error("http server error", "err", err)
			os.Exit(1)
		}
	}()

	<-ctx.Done()
	log.Info("shutting down...")
	hub.CloseSFU()
	shCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = httpServer.Shutdown(shCtx)
}

func runExpiredCleanup(st *store.Store, log *slog.Logger) {
	now := time.Now().Unix()
	expired, err := st.CleanupExpired(now)
	if err != nil {
		log.Error("expired data cleanup failed", "err", err)
		return
	}
	cleanupExpiredArtifacts(st.DataDir, expired, log)

	expiredMedia, err := st.ListExpiredSharedMedia(now)
	if err != nil {
		log.Error("expired shared media listing failed", "err", err)
		return
	}
	removedMedia := cleanupExpiredSharedMediaArtifacts(st.DataDir, expiredMedia, log)
	if err := st.DeleteExpiredSharedMedia(removedMedia, now); err != nil {
		log.Error("expired shared media metadata cleanup failed", "err", err)
	}
}

func cleanupExpiredSharedMediaArtifacts(dataDir string, ids []string, log *slog.Logger) []string {
	removed := make([]string, 0, len(ids))
	allowedExtensions := map[string]struct{}{
		".mp3": {}, ".ogg": {}, ".wav": {}, ".m4a": {}, ".aac": {},
		".opus": {}, ".flac": {}, ".mp4": {}, ".webm": {},
	}
	for _, id := range ids {
		ext := filepath.Ext(id)
		base := strings.TrimSuffix(id, ext)
		parsed, err := uuid.Parse(base)
		if err != nil || parsed.String() != base {
			log.Warn("skip cleanup for invalid shared media identifier", "media_id", id)
			continue
		}
		if _, ok := allowedExtensions[ext]; !ok {
			log.Warn("skip cleanup for unsupported shared media extension", "media_id", id)
			continue
		}
		mediaPath := filepath.Join(dataDir, "shared_media", id)
		if err := os.Remove(mediaPath); err != nil && !errors.Is(err, os.ErrNotExist) {
			log.Warn("remove expired shared media failed", "media_id", id, "err", err)
			continue
		}
		removed = append(removed, id)
	}
	return removed
}

func cleanupExpiredArtifacts(dataDir string, ids []string, log *slog.Logger) {
	for _, id := range ids {
		parsed, err := uuid.Parse(id)
		if err != nil || parsed.String() != strings.ToLower(id) {
			log.Warn("skip cleanup for invalid blob identifier", "blob_id", id)
			continue
		}
		blobPath := filepath.Join(dataDir, "blobs", id[:2], id)
		if err := os.Remove(blobPath); err != nil && !errors.Is(err, os.ErrNotExist) {
			log.Warn("remove expired blob failed", "blob_id", id, "err", err)
		}
		uploadPath := filepath.Join(dataDir, "uploads", id)
		if err := os.RemoveAll(uploadPath); err != nil {
			log.Warn("remove expired upload chunks failed", "blob_id", id, "err", err)
		}
		_ = os.Remove(filepath.Dir(blobPath))
	}
}

func loadDotEnv(path string) {
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		v = strings.TrimSpace(v)
		if os.Getenv(k) == "" {
			_ = os.Setenv(k, v)
		}
	}
}
