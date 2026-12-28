package photos

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"famframe/internal/crypto"
	"famframe/internal/netguard"
)

type SyncConfig struct {
	ImmichConfigured bool
	ImmichURL        string
	ImmichAlbumID    string
	HasAPIKey        bool
	LastSync         *time.Time
	LastError        string
	WatchDir         string
	WatchActive      bool
}

func (s *Service) GetSyncConfig(ctx context.Context, householdID string) SyncConfig {
	var cfg SyncConfig
	var keyEnc []byte
	_ = s.db.QueryRow(ctx, `
		SELECT immich_url, immich_api_key_enc, immich_album_id, immich_last_sync, immich_last_error
		FROM households WHERE id = $1
	`, householdID).Scan(&cfg.ImmichURL, &keyEnc, &cfg.ImmichAlbumID, &cfg.LastSync, &cfg.LastError)
	cfg.HasAPIKey = len(keyEnc) > 0
	cfg.ImmichConfigured = cfg.ImmichURL != "" && cfg.ImmichAlbumID != "" && cfg.HasAPIKey
	cfg.WatchDir = s.watchDir
	if s.watchDir != "" {
		if st, err := os.Stat(s.watchDir); err == nil && st.IsDir() {
			cfg.WatchActive = true
		}
	}
	return cfg
}

func (s *Service) SaveImmichConfig(ctx context.Context, householdID, serverURL, apiKey, albumID string) error {
	serverURL = strings.TrimRight(strings.TrimSpace(serverURL), "/")
	apiKey = strings.TrimSpace(apiKey)
	albumID = strings.TrimSpace(albumID)

	// Allow users to paste the full Immich album browser URL (e.g. https://photos.home/albums/<uuid>)
	if idx := strings.LastIndex(albumID, "/albums/"); idx >= 0 {
		albumID = strings.Trim(albumID[idx+len("/albums/"):], "/")
		if q := strings.IndexAny(albumID, "?#"); q >= 0 {
			albumID = albumID[:q]
		}
	}

	if serverURL == "" && albumID == "" {
		_, err := s.db.Exec(ctx, `
			UPDATE households
			SET immich_url = '', immich_api_key_enc = NULL, immich_album_id = '', immich_last_error = ''
			WHERE id = $1
		`, householdID)
		return err
	}
	if serverURL == "" || albumID == "" {
		return errors.New("Immich Server URL and Album ID are required")
	}
	if _, err := netguard.ValidateOutboundURL(serverURL); err != nil {
		return fmt.Errorf("invalid Immich Server URL: %w", err)
	}

	if apiKey == "" {
		var existing []byte
		_ = s.db.QueryRow(ctx, `SELECT immich_api_key_enc FROM households WHERE id = $1`, householdID).Scan(&existing)
		if len(existing) == 0 {
			return errors.New("Immich API Key is required")
		}
		_, err := s.db.Exec(ctx, `
			UPDATE households
			SET immich_url = $1, immich_album_id = $2, immich_last_error = ''
			WHERE id = $3
		`, serverURL, albumID, householdID)
		return err
	}

	enc, err := crypto.Encrypt(s.encKey, []byte(apiKey))
	if err != nil {
		return err
	}
	_, err = s.db.Exec(ctx, `
		UPDATE households
		SET immich_url = $1, immich_api_key_enc = $2, immich_album_id = $3, immich_last_error = ''
		WHERE id = $4
	`, serverURL, enc, albumID, householdID)
	return err
}

func (s *Service) ensureNamedAlbum(ctx context.Context, householdID, name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		name = "Auto-Synced Photos"
	}
	var id string
	err := s.db.QueryRow(ctx, `
		SELECT id FROM photo_albums WHERE household_id = $1 AND LOWER(name) = LOWER($2) LIMIT 1
	`, householdID, name).Scan(&id)
	if err == nil && id != "" {
		return id, nil
	}
	err = s.db.QueryRow(ctx, `
		INSERT INTO photo_albums (household_id, name, in_screensaver)
		VALUES ($1, $2, true)
		RETURNING id
	`, householdID, name).Scan(&id)
	return id, err
}

func (s *Service) hasExternalPhoto(ctx context.Context, householdID, source, extID string) bool {
	var exists bool
	_ = s.db.QueryRow(ctx, `
		SELECT EXISTS(SELECT 1 FROM photos WHERE household_id = $1 AND external_source = $2 AND external_id = $3)
	`, householdID, source, extID).Scan(&exists)
	return exists
}

// SyncImmich pulls new photos from the configured Immich album into FamFrame.
func (s *Service) SyncImmich(ctx context.Context, householdID string) (int, error) {
	var serverURL, albumID string
	var keyEnc []byte
	err := s.db.QueryRow(ctx, `
		SELECT immich_url, immich_api_key_enc, immich_album_id
		FROM households WHERE id = $1
	`, householdID).Scan(&serverURL, &keyEnc, &albumID)
	if err != nil || serverURL == "" || albumID == "" || len(keyEnc) == 0 {
		return 0, nil
	}

	apiKeyBytes, err := crypto.Decrypt(s.encKey, keyEnc)
	if err != nil {
		s.recordImmichError(ctx, householdID, "could not decrypt Immich API key")
		return 0, err
	}
	apiKey := string(apiKeyBytes)

	albumEndpoint := strings.TrimRight(serverURL, "/") + "/api/albums/" + albumID
	if _, err := netguard.ValidateOutboundURL(albumEndpoint); err != nil {
		s.recordImmichError(ctx, householdID, err.Error())
		return 0, err
	}

	client := netguard.NewSafeHTTPClient(25 * time.Second)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, albumEndpoint, nil)
	if err != nil {
		s.recordImmichError(ctx, householdID, err.Error())
		return 0, err
	}
	req.Header.Set("x-api-key", apiKey)
	req.Header.Set("Accept", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		s.recordImmichError(ctx, householdID, "connect failed: "+err.Error())
		return 0, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		msg := fmt.Sprintf("Immich returned HTTP %d (check API key & Album ID)", resp.StatusCode)
		s.recordImmichError(ctx, householdID, msg)
		return 0, errors.New(msg)
	}

	var album struct {
		AlbumName string `json:"albumName"`
		Assets    []struct {
			ID               string `json:"id"`
			Type             string `json:"type"`
			OriginalFileName string `json:"originalFileName"`
			ExifInfo         struct {
				Description string `json:"description"`
			} `json:"exifInfo"`
		} `json:"assets"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&album); err != nil {
		s.recordImmichError(ctx, householdID, "invalid Immich response: "+err.Error())
		return 0, err
	}

	localAlbumName := strings.TrimSpace(album.AlbumName)
	if localAlbumName == "" {
		localAlbumName = "Immich Sync"
	}
	localAlbumID, err := s.ensureNamedAlbum(ctx, householdID, localAlbumName)
	if err != nil {
		return 0, err
	}

	imported := 0
	const maxPerRun = 60
	for _, asset := range album.Assets {
		if imported >= maxPerRun || ctx.Err() != nil {
			break
		}
		if !strings.EqualFold(asset.Type, "IMAGE") || asset.ID == "" {
			continue
		}
		if s.hasExternalPhoto(ctx, householdID, "immich", asset.ID) {
			continue
		}

		// Use Immich's high-res preview thumbnail (fast, already tone-mapped/HEIC-decoded to JPEG!)
		thumbURL := strings.TrimRight(serverURL, "/") + "/api/assets/" + asset.ID + "/thumbnail?size=preview"
		imgReq, err := http.NewRequestWithContext(ctx, http.MethodGet, thumbURL, nil)
		if err != nil {
			continue
		}
		imgReq.Header.Set("x-api-key", apiKey)
		imgResp, err := client.Do(imgReq)
		if err != nil {
			continue
		}
		if imgResp.StatusCode == http.StatusOK {
			caption := strings.TrimSpace(asset.ExifInfo.Description)
			_, upErr := s.uploadWithExternal(ctx, householdID, &localAlbumID, caption, "immich", asset.ID, imgResp.Body)
			if upErr == nil {
				imported++
			}
		}
		imgResp.Body.Close()
	}

	_, _ = s.db.Exec(ctx, `UPDATE households SET immich_last_sync = NOW(), immich_last_error = '' WHERE id = $1`, householdID)
	return imported, nil
}

func (s *Service) recordImmichError(ctx context.Context, householdID, msg string) {
	_, _ = s.db.Exec(ctx, `UPDATE households SET immich_last_error = $1 WHERE id = $2`, msg, householdID)
}

// SyncWatchFolder imports any new image files placed in the mounted PHOTOS_WATCH_DIR (e.g. /data/watch).
func (s *Service) SyncWatchFolder(ctx context.Context, householdID string) (int, error) {
	if s.watchDir == "" {
		return 0, nil
	}
	st, err := os.Stat(s.watchDir)
	if err != nil || !st.IsDir() {
		return 0, nil
	}

	var localAlbumID string
	imported := 0
	const maxPerRun = 60

	_ = filepath.WalkDir(s.watchDir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil || ctx.Err() != nil || imported >= maxPerRun {
			return nil
		}
		if d.IsDir() {
			rel, _ := filepath.Rel(s.watchDir, path)
			if rel != "." && strings.Count(rel, string(filepath.Separator)) >= 2 {
				return filepath.SkipDir
			}
			return nil
		}
		if !isSupportedWatchExt(filepath.Ext(d.Name())) {
			return nil
		}
		info, err := d.Info()
		if err != nil || info.Size() == 0 || info.Size() > 25<<20 {
			return nil
		}
		rel, _ := filepath.Rel(s.watchDir, path)
		extID := fmt.Sprintf("%s|%d|%d", filepath.ToSlash(rel), info.Size(), info.ModTime().Unix())
		if s.hasExternalPhoto(ctx, householdID, "watch", extID) {
			return nil
		}

		if localAlbumID == "" {
			aid, err := s.ensureNamedAlbum(ctx, householdID, "Folder Sync")
			if err != nil {
				return err
			}
			localAlbumID = aid
		}

		f, err := os.Open(path)
		if err != nil {
			return nil
		}
		_, upErr := s.uploadWithExternal(ctx, householdID, &localAlbumID, "", "watch", extID, f)
		f.Close()
		if upErr == nil {
			imported++
		}
		return nil
	})

	return imported, nil
}

// SyncAllSources runs both Immich and Watched Folder sync for one household.
func (s *Service) SyncAllSources(ctx context.Context, householdID string) (int, error) {
	n1, err1 := s.SyncImmich(ctx, householdID)
	n2, err2 := s.SyncWatchFolder(ctx, householdID)
	if err1 != nil {
		return n1 + n2, err1
	}
	return n1 + n2, err2
}

// StartSyncWorker periodically imports new photos from Immich and/or mounted watch folder.
func (s *Service) StartSyncWorker(ctx context.Context, interval time.Duration) {
	runAll := func() {
		rows, err := s.db.Query(ctx, `SELECT id FROM households ORDER BY created_at ASC`)
		if err != nil {
			return
		}
		var ids []string
		for rows.Next() {
			var id string
			if rows.Scan(&id) == nil {
				ids = append(ids, id)
			}
		}
		rows.Close()

		for i, hid := range ids {
			if ctx.Err() != nil {
				return
			}
			if n, err := s.SyncImmich(ctx, hid); err != nil {
				slog.Warn("immich photo sync failed", "household", hid, "err", err)
			} else if n > 0 {
				slog.Info("immich photo sync imported", "household", hid, "count", n)
			}
			// Watch folder applies to primary household so multi-household DBs don't duplicate
			if i == 0 {
				if n, err := s.SyncWatchFolder(ctx, hid); err == nil && n > 0 {
					slog.Info("watch folder imported photos", "household", hid, "count", n)
				}
			}
		}
	}

	go func() {
		// Short initial delay so startup stays instant
		select {
		case <-ctx.Done():
			return
		case <-time.After(15 * time.Second):
		}
		runAll()
		t := time.NewTicker(interval)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				runAll()
			}
		}
	}()
}

func isSupportedWatchExt(ext string) bool {
	switch strings.ToLower(ext) {
	case ".jpg", ".jpeg", ".png", ".webp", ".gif":
		return true
	default:
		return false
	}
}
