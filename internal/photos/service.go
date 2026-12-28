package photos

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"famframe/internal/sse"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

type Album struct {
	ID            string
	HouseholdID   string
	Name          string
	InScreensaver bool
	PhotoCount    int
}

var ErrDuplicatePhoto = errors.New("photo already exists in your family frame")

type Photo struct {
	ID            string
	HouseholdID   string
	AlbumID       *string
	Filename      string
	ThumbFilename string
	Caption       string
	Width         int
	Height        int
	ContentHash   string
	CreatedAt     time.Time
}

type Service struct {
	db        *pgxpool.Pool
	photosDir string
	watchDir  string
	encKey    []byte
	broker    *sse.Broker
}

func NewService(db *pgxpool.Pool, photosDir, watchDir string, encKey []byte, broker *sse.Broker) *Service {
	_ = os.MkdirAll(photosDir, 0o755)
	return &Service{
		db:        db,
		photosDir: photosDir,
		watchDir:  strings.TrimSpace(watchDir),
		encKey:    encKey,
		broker:    broker,
	}
}

func (s *Service) PhotosDir() string {
	return s.photosDir
}

func (s *Service) ListAlbums(ctx context.Context, householdID string) ([]Album, error) {
	rows, err := s.db.Query(ctx, `
		SELECT a.id, a.household_id, a.name, a.in_screensaver, COUNT(p.id)
		FROM photo_albums a
		LEFT JOIN photos p ON p.album_id = a.id
		WHERE a.household_id = $1
		GROUP BY a.id
		ORDER BY a.created_at ASC
	`, householdID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var list []Album
	for rows.Next() {
		var a Album
		if err := rows.Scan(&a.ID, &a.HouseholdID, &a.Name, &a.InScreensaver, &a.PhotoCount); err != nil {
			return nil, err
		}
		list = append(list, a)
	}
	return list, rows.Err()
}

func (s *Service) CreateAlbum(ctx context.Context, householdID, name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return errors.New("album name is required")
	}
	_, err := s.db.Exec(ctx, `INSERT INTO photo_albums (household_id, name, in_screensaver) VALUES ($1, $2, true)`, householdID, name)
	if err == nil && s.broker != nil {
		s.broker.Publish(householdID, "photos", "refresh")
	}
	return err
}

func (s *Service) ToggleAlbumScreensaver(ctx context.Context, householdID, albumID string) error {
	_, err := s.db.Exec(ctx, `
		UPDATE photo_albums SET in_screensaver = NOT in_screensaver
		WHERE id = $1 AND household_id = $2
	`, albumID, householdID)
	if err == nil && s.broker != nil {
		s.broker.Publish(householdID, "photos", "refresh")
	}
	return err
}

func (s *Service) ListPhotos(ctx context.Context, householdID, albumID string) ([]Photo, error) {
	query := `
		SELECT id, household_id, album_id, filename, thumb_filename, caption, width, height, created_at
		FROM photos
		WHERE household_id = $1
	`
	args := []any{householdID}
	if albumID != "" {
		query += ` AND album_id = $2`
		args = append(args, albumID)
	}
	query += ` ORDER BY created_at DESC`

	rows, err := s.db.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var list []Photo
	for rows.Next() {
		var p Photo
		if err := rows.Scan(&p.ID, &p.HouseholdID, &p.AlbumID, &p.Filename, &p.ThumbFilename, &p.Caption, &p.Width, &p.Height, &p.CreatedAt); err != nil {
			return nil, err
		}
		list = append(list, p)
	}
	return list, rows.Err()
}

func (s *Service) ListScreensaverPhotos(ctx context.Context, householdID, order string) ([]Photo, error) {
	orderSQL := "ORDER BY p.created_at DESC"
	if order == "oldest" {
		orderSQL = "ORDER BY p.created_at ASC"
	}
	rows, err := s.db.Query(ctx, `
		SELECT p.id, p.household_id, p.album_id, p.filename, p.thumb_filename, p.caption, p.width, p.height, p.content_hash, p.created_at
		FROM photos p
		LEFT JOIN photo_albums a ON a.id = p.album_id
		WHERE p.household_id = $1 AND (a.id IS NULL OR a.in_screensaver = true)
		`+orderSQL, householdID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var list []Photo
	for rows.Next() {
		var p Photo
		if err := rows.Scan(&p.ID, &p.HouseholdID, &p.AlbumID, &p.Filename, &p.ThumbFilename, &p.Caption, &p.Width, &p.Height, &p.ContentHash, &p.CreatedAt); err != nil {
			return nil, err
		}
		list = append(list, p)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return DeduplicatePhotos(list), nil
}

// DeduplicatePhotos removes exact content-hash duplicates while preserving original slice order.
func DeduplicatePhotos(in []Photo) []Photo {
	if len(in) <= 1 {
		return in
	}
	seen := make(map[string]struct{}, len(in))
	out := make([]Photo, 0, len(in))
	for _, p := range in {
		if p.ContentHash != "" {
			if _, ok := seen[p.ContentHash]; ok {
				continue
			}
			seen[p.ContentHash] = struct{}{}
		}
		out = append(out, p)
	}
	return out
}

// BackfillContentHashes computes SHA-256 hashes for any existing photos created before migration 010.
func (s *Service) BackfillContentHashes(ctx context.Context) {
	rows, err := s.db.Query(ctx, `SELECT id, household_id, filename FROM photos WHERE content_hash = ''`)
	if err != nil {
		return
	}
	type item struct {
		id, hid, filename string
	}
	var pending []item
	for rows.Next() {
		var it item
		if err := rows.Scan(&it.id, &it.hid, &it.filename); err == nil {
			pending = append(pending, it)
		}
	}
	rows.Close()

	for _, it := range pending {
		if ctx.Err() != nil {
			return
		}
		fullPath := filepath.Join(s.photosDir, it.hid, filepath.Base(it.filename))
		data, err := os.ReadFile(fullPath)
		if err != nil {
			continue
		}
		sum := sha256.Sum256(data)
		hash := hex.EncodeToString(sum[:])
		_, _ = s.db.Exec(ctx, `UPDATE photos SET content_hash = $1 WHERE id = $2 AND content_hash = ''`, hash, it.id)
	}
}

// Upload decodes an image, applies EXIF orientation automatically, resizes for crisp wall-frame playback (<=1920px) + thumbnail (<=600px), and stores both.
func (s *Service) Upload(ctx context.Context, householdID string, albumID *string, caption string, r io.Reader) (*Photo, error) {
	return s.uploadWithExternal(ctx, householdID, albumID, caption, "", "", r)
}

func (s *Service) uploadWithExternal(ctx context.Context, householdID string, albumID *string, caption, extSource, extID string, r io.Reader) (*Photo, error) {
	raw, err := io.ReadAll(io.LimitReader(r, 25<<20))
	if err != nil {
		return nil, fmt.Errorf("read upload: %w", err)
	}
	orient := readJPEGOrientation(raw)
	src, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, fmt.Errorf("unsupported image format (use JPEG, PNG, WebP, or GIF): %w", err)
	}
	if orient > 1 {
		src = applyOrientation(src, orient)
	}

	displayImg := resizeFit(src, 1920, 1920)
	thumbImg := resizeFit(src, 600, 600)

	var displayBuf bytes.Buffer
	if err := jpeg.Encode(&displayBuf, displayImg, &jpeg.Options{Quality: 86}); err != nil {
		return nil, err
	}
	sum := sha256.Sum256(displayBuf.Bytes())
	contentHash := hex.EncodeToString(sum[:])

	var existingID string
	if err := s.db.QueryRow(ctx, `
		SELECT id FROM photos WHERE household_id = $1 AND content_hash = $2 LIMIT 1
	`, householdID, contentHash).Scan(&existingID); err == nil && existingID != "" {
		return nil, ErrDuplicatePhoto
	}

	dir := filepath.Join(s.photosDir, householdID)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}

	id := uuid.NewString()
	filename := id + ".jpg"
	thumbName := id + "_thumb.jpg"

	if err := os.WriteFile(filepath.Join(dir, filename), displayBuf.Bytes(), 0o644); err != nil {
		return nil, err
	}
	if err := saveJPEG(filepath.Join(dir, thumbName), thumbImg, 80); err != nil {
		_ = os.Remove(filepath.Join(dir, filename))
		return nil, err
	}

	bounds := displayImg.Bounds()
	var p Photo
	err = s.db.QueryRow(ctx, `
		INSERT INTO photos (household_id, album_id, filename, thumb_filename, caption, width, height, content_hash, external_source, external_id)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
		RETURNING id, household_id, album_id, filename, thumb_filename, caption, width, height, content_hash, created_at
	`, householdID, albumID, filename, thumbName, strings.TrimSpace(caption), bounds.Dx(), bounds.Dy(), contentHash, extSource, extID).Scan(
		&p.ID, &p.HouseholdID, &p.AlbumID, &p.Filename, &p.ThumbFilename, &p.Caption, &p.Width, &p.Height, &p.ContentHash, &p.CreatedAt,
	)
	if err != nil {
		_ = os.Remove(filepath.Join(dir, filename))
		_ = os.Remove(filepath.Join(dir, thumbName))
		return nil, err
	}
	if s.broker != nil {
		s.broker.Publish(householdID, "photos", "refresh")
	}
	return &p, nil
}

// Rotate90 rotates an already-uploaded photo 90° clockwise, rewrites display + thumb with cache-busting filenames, and updates DB dimensions.
func (s *Service) Rotate90(ctx context.Context, householdID, photoID string) error {
	var oldFile, oldThumb string
	err := s.db.QueryRow(ctx, `
		SELECT filename, thumb_filename FROM photos WHERE id = $1 AND household_id = $2
	`, photoID, householdID).Scan(&oldFile, &oldThumb)
	if err != nil {
		return err
	}

	dir := filepath.Join(s.photosDir, householdID)
	f, err := os.Open(filepath.Join(dir, oldFile))
	if err != nil {
		return err
	}
	src, _, err := image.Decode(f)
	f.Close()
	if err != nil {
		return err
	}

	rotated := rotate90CW(src)
	thumb := resizeFit(rotated, 600, 600)

	newID := uuid.NewString()
	newFile := newID + ".jpg"
	newThumb := newID + "_thumb.jpg"

	var rotBuf bytes.Buffer
	if err := jpeg.Encode(&rotBuf, rotated, &jpeg.Options{Quality: 88}); err != nil {
		return err
	}
	rotSum := sha256.Sum256(rotBuf.Bytes())
	rotHash := hex.EncodeToString(rotSum[:])

	if err := os.WriteFile(filepath.Join(dir, newFile), rotBuf.Bytes(), 0o644); err != nil {
		return err
	}
	if err := saveJPEG(filepath.Join(dir, newThumb), thumb, 82); err != nil {
		_ = os.Remove(filepath.Join(dir, newFile))
		return err
	}

	b := rotated.Bounds()
	_, err = s.db.Exec(ctx, `
		UPDATE photos SET filename = $1, thumb_filename = $2, width = $3, height = $4, content_hash = $5
		WHERE id = $6 AND household_id = $7
	`, newFile, newThumb, b.Dx(), b.Dy(), rotHash, photoID, householdID)
	if err != nil {
		_ = os.Remove(filepath.Join(dir, newFile))
		_ = os.Remove(filepath.Join(dir, newThumb))
		return err
	}

	_ = os.Remove(filepath.Join(dir, oldFile))
	_ = os.Remove(filepath.Join(dir, oldThumb))
	if s.broker != nil {
		s.broker.Publish(householdID, "photos", "refresh")
	}
	return nil
}

func (s *Service) Delete(ctx context.Context, householdID, photoID string) error {
	var filename, thumb string
	err := s.db.QueryRow(ctx, `
		DELETE FROM photos WHERE id = $1 AND household_id = $2
		RETURNING filename, thumb_filename
	`, photoID, householdID).Scan(&filename, &thumb)
	if err != nil {
		return err
	}
	dir := filepath.Join(s.photosDir, householdID)
	_ = os.Remove(filepath.Join(dir, filename))
	_ = os.Remove(filepath.Join(dir, thumb))
	if s.broker != nil {
		s.broker.Publish(householdID, "photos", "refresh")
	}
	return nil
}

func (s *Service) FilePath(householdID, filename string) (string, error) {
	clean := filepath.Base(filename)
	if clean != filename || strings.Contains(clean, "..") {
		return "", errors.New("invalid filename")
	}
	return filepath.Join(s.photosDir, householdID, clean), nil
}

func resizeFit(src image.Image, maxW, maxH int) image.Image {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= maxW && h <= maxH {
		return src
	}
	scaleW := float64(maxW) / float64(w)
	scaleH := float64(maxH) / float64(h)
	scale := scaleW
	if scaleH < scale {
		scale = scaleH
	}
	nw := int(float64(w) * scale)
	nh := int(float64(h) * scale)
	if nw < 1 {
		nw = 1
	}
	if nh < 1 {
		nh = 1
	}
	dst := image.NewRGBA(image.Rect(0, 0, nw, nh))
	draw.CatmullRom.Scale(dst, dst.Bounds(), src, b, draw.Over, nil)
	return dst
}

func saveJPEG(path string, img image.Image, quality int) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return jpeg.Encode(f, img, &jpeg.Options{Quality: quality})
}
