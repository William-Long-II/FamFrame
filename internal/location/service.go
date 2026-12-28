package location

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"famframe/internal/crypto"
	"famframe/internal/sse"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type MemberLocation struct {
	MemberID      string
	MemberName    string
	MemberEmoji   string
	MemberColor   string
	MemberRole    string
	LocationToken string
	BusAliases    string
	HasLocation   bool
	Lat           float64
	Lon           float64
	AccuracyM     float64
	Battery       int // -1 if unknown
	SpeedMPS      float64
	PlaceName     string
	PlaceIcon     string
	Source        string
	UpdatedAt     time.Time
}

type SavedPlace struct {
	ID          string
	HouseholdID string
	Name        string
	Icon        string
	Lat         float64
	Lon         float64
	RadiusM     int
}

type BusEvent struct {
	ID          string
	HouseholdID string
	MemberID    *string
	MemberName  string
	MemberEmoji string
	MemberColor string
	Status      string // "boarded", "exited", "approaching", "delayed", "info"
	BusLabel    string
	Title       string
	RawMessage  string
	ReceivedAt  time.Time
}

type Service struct {
	db     *pgxpool.Pool
	broker *sse.Broker
	http   *http.Client
}

func NewService(db *pgxpool.Pool, broker *sse.Broker) *Service {
	return &Service{
		db:     db,
		broker: broker,
		http:   &http.Client{Timeout: 8 * time.Second},
	}
}

// HaversineMeters returns the great-circle distance in meters between two WGS-84 coordinates.
func HaversineMeters(lat1, lon1, lat2, lon2 float64) float64 {
	const earthRadius = 6371000.0
	rad := func(deg float64) float64 { return deg * math.Pi / 180.0 }
	dLat := rad(lat2 - lat1)
	dLon := rad(lon2 - lon1)
	a := math.Sin(dLat/2)*math.Sin(dLat/2) +
		math.Cos(rad(lat1))*math.Cos(rad(lat2))*math.Sin(dLon/2)*math.Sin(dLon/2)
	c := 2 * math.Atan2(math.Sqrt(a), math.Sqrt(1-a))
	return earthRadius * c
}

// MatchPlace returns the closest SavedPlace containing (lat, lon), if any.
func MatchPlace(lat, lon float64, places []SavedPlace) *SavedPlace {
	var best *SavedPlace
	bestDist := math.MaxFloat64
	for i := range places {
		p := &places[i]
		r := float64(p.RadiusM)
		if r < 25 {
			r = 150
		}
		d := HaversineMeters(lat, lon, p.Lat, p.Lon)
		if d <= r && d < bestDist {
			best = p
			bestDist = d
		}
	}
	return best
}

// EnsureMemberTokens ensures every family member in the household has a location_token.
func (s *Service) EnsureMemberTokens(ctx context.Context, householdID string) error {
	rows, err := s.db.Query(ctx, `
		SELECT id FROM family_members
		WHERE household_id = $1 AND location_token = ''
	`, householdID)
	if err != nil {
		return err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()
	for _, id := range ids {
		tok, err := crypto.RandomToken(18)
		if err != nil {
			return err
		}
		_, _ = s.db.Exec(ctx, `UPDATE family_members SET location_token = $1 WHERE id = $2 AND location_token = ''`, tok, id)
	}
	return nil
}

func (s *Service) RotateMemberToken(ctx context.Context, householdID, memberID string) (string, error) {
	tok, err := crypto.RandomToken(18)
	if err != nil {
		return "", err
	}
	_, err = s.db.Exec(ctx, `
		UPDATE family_members SET location_token = $1
		WHERE id = $2 AND household_id = $3
	`, tok, memberID, householdID)
	return tok, err
}

func (s *Service) GetMemberToken(ctx context.Context, householdID, memberID string) (string, string, error) {
	_ = s.EnsureMemberTokens(ctx, householdID)
	var name, tok string
	err := s.db.QueryRow(ctx, `
		SELECT name, location_token FROM family_members
		WHERE id = $1 AND household_id = $2
	`, memberID, householdID).Scan(&name, &tok)
	return name, tok, err
}

func (s *Service) UpdateMemberBusAliases(ctx context.Context, householdID, memberID, aliases string) error {
	_, err := s.db.Exec(ctx, `
		UPDATE family_members SET bus_aliases = $1
		WHERE id = $2 AND household_id = $3
	`, strings.TrimSpace(aliases), memberID, householdID)
	return err
}

func (s *Service) EnsureBusWebhookToken(ctx context.Context, householdID string) (string, error) {
	var tok string
	err := s.db.QueryRow(ctx, `SELECT bus_webhook_token FROM households WHERE id = $1`, householdID).Scan(&tok)
	if err != nil {
		return "", err
	}
	if tok != "" {
		return tok, nil
	}
	tok, err = crypto.RandomToken(18)
	if err != nil {
		return "", err
	}
	_, err = s.db.Exec(ctx, `UPDATE households SET bus_webhook_token = $1 WHERE id = $2 AND bus_webhook_token = ''`, tok, householdID)
	if err != nil {
		return "", err
	}
	_ = s.db.QueryRow(ctx, `SELECT bus_webhook_token FROM households WHERE id = $1`, householdID).Scan(&tok)
	return tok, nil
}

func (s *Service) RotateBusWebhookToken(ctx context.Context, householdID string) (string, error) {
	tok, err := crypto.RandomToken(18)
	if err != nil {
		return "", err
	}
	_, err = s.db.Exec(ctx, `UPDATE households SET bus_webhook_token = $1 WHERE id = $2`, tok, householdID)
	return tok, err
}

// ListMemberLocations returns every family member with their latest location (if reported).
func (s *Service) ListMemberLocations(ctx context.Context, householdID string) ([]MemberLocation, error) {
	_ = s.EnsureMemberTokens(ctx, householdID)
	rows, err := s.db.Query(ctx, `
		SELECT m.id, m.name, m.avatar_emoji, m.color, m.role, m.location_token, m.bus_aliases,
		       (ml.member_id IS NOT NULL) AS has_loc,
		       COALESCE(ml.lat, 0), COALESCE(ml.lon, 0), COALESCE(ml.accuracy_m, 0),
		       COALESCE(ml.battery, -1), COALESCE(ml.speed_mps, 0),
		       COALESCE(ml.place_name, ''), COALESCE(ml.place_icon, ''),
		       COALESCE(ml.source, ''), COALESCE(ml.updated_at, NOW())
		FROM family_members m
		LEFT JOIN member_locations ml ON ml.member_id = m.id
		WHERE m.household_id = $1
		ORDER BY m.sort_order ASC, m.created_at ASC
	`, householdID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []MemberLocation
	for rows.Next() {
		var item MemberLocation
		if err := rows.Scan(
			&item.MemberID, &item.MemberName, &item.MemberEmoji, &item.MemberColor, &item.MemberRole,
			&item.LocationToken, &item.BusAliases,
			&item.HasLocation, &item.Lat, &item.Lon, &item.AccuracyM,
			&item.Battery, &item.SpeedMPS, &item.PlaceName, &item.PlaceIcon,
			&item.Source, &item.UpdatedAt,
		); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

// ReportByToken ingests a location update authenticated by a member's secret location_token.
func (s *Service) ReportByToken(ctx context.Context, token string, lat, lon, accuracyM float64, battery int, speedMPS float64, source string) error {
	token = strings.TrimSpace(token)
	if token == "" {
		return errors.New("missing token")
	}
	var memberID, householdID string
	err := s.db.QueryRow(ctx, `
		SELECT id, household_id FROM family_members WHERE location_token = $1
	`, token).Scan(&memberID, &householdID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return errors.New("invalid location token")
		}
		return err
	}
	return s.ReportByMemberID(ctx, householdID, memberID, lat, lon, accuracyM, battery, speedMPS, source)
}

// ReportByMemberID stores a member's latest coordinates, resolves geofences, and broadcasts SSE.
func (s *Service) ReportByMemberID(ctx context.Context, householdID, memberID string, lat, lon, accuracyM float64, battery int, speedMPS float64, source string) error {
	if lat < -90 || lat > 90 || lon < -180 || lon > 180 {
		return errors.New("invalid coordinates")
	}
	if source == "" {
		source = "webhook"
	}
	if battery < -1 || battery > 100 {
		battery = -1
	}

	places, _ := s.ListPlaces(ctx, householdID)
	placeName, placeIcon := "", ""
	if matched := MatchPlace(lat, lon, places); matched != nil {
		placeName = matched.Name
		placeIcon = matched.Icon
	}

	_, err := s.db.Exec(ctx, `
		INSERT INTO member_locations (member_id, household_id, lat, lon, accuracy_m, battery, speed_mps, place_name, place_icon, source, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, NOW())
		ON CONFLICT (member_id) DO UPDATE
		SET lat = EXCLUDED.lat,
		    lon = EXCLUDED.lon,
		    accuracy_m = EXCLUDED.accuracy_m,
		    battery = CASE WHEN EXCLUDED.battery >= 0 THEN EXCLUDED.battery ELSE member_locations.battery END,
		    speed_mps = EXCLUDED.speed_mps,
		    place_name = EXCLUDED.place_name,
		    place_icon = EXCLUDED.place_icon,
		    source = EXCLUDED.source,
		    updated_at = NOW()
	`, memberID, householdID, lat, lon, accuracyM, battery, speedMPS, placeName, placeIcon, source)
	if err == nil && s.broker != nil {
		s.broker.Publish(householdID, "location", "refresh")
	}
	return err
}

// --- Saved Places (Geofences) ---

func (s *Service) ListPlaces(ctx context.Context, householdID string) ([]SavedPlace, error) {
	rows, err := s.db.Query(ctx, `
		SELECT id, household_id, name, icon, lat, lon, radius_m
		FROM saved_places
		WHERE household_id = $1
		ORDER BY created_at ASC
	`, householdID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var list []SavedPlace
	for rows.Next() {
		var p SavedPlace
		if err := rows.Scan(&p.ID, &p.HouseholdID, &p.Name, &p.Icon, &p.Lat, &p.Lon, &p.RadiusM); err != nil {
			return nil, err
		}
		list = append(list, p)
	}
	return list, rows.Err()
}

func (s *Service) CreatePlace(ctx context.Context, householdID, name, icon string, lat, lon float64, radiusM int) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return errors.New("place name is required")
	}
	if icon == "" {
		icon = "📍"
	}
	if radiusM < 50 {
		radiusM = 150
	}
	if radiusM > 5000 {
		radiusM = 5000
	}
	_, err := s.db.Exec(ctx, `
		INSERT INTO saved_places (household_id, name, icon, lat, lon, radius_m)
		VALUES ($1, $2, $3, $4, $5, $6)
	`, householdID, name, icon, lat, lon, radiusM)
	if err == nil {
		s.recomputePlaceLabels(ctx, householdID)
		if s.broker != nil {
			s.broker.Publish(householdID, "location", "refresh")
		}
	}
	return err
}

func (s *Service) DeletePlace(ctx context.Context, householdID, placeID string) error {
	_, err := s.db.Exec(ctx, `DELETE FROM saved_places WHERE id = $1 AND household_id = $2`, placeID, householdID)
	if err == nil {
		s.recomputePlaceLabels(ctx, householdID)
		if s.broker != nil {
			s.broker.Publish(householdID, "location", "refresh")
		}
	}
	return err
}

func (s *Service) recomputePlaceLabels(ctx context.Context, householdID string) {
	places, err := s.ListPlaces(ctx, householdID)
	if err != nil {
		return
	}
	locs, err := s.ListMemberLocations(ctx, householdID)
	if err != nil {
		return
	}
	for _, ml := range locs {
		if !ml.HasLocation {
			continue
		}
		pName, pIcon := "", ""
		if m := MatchPlace(ml.Lat, ml.Lon, places); m != nil {
			pName = m.Name
			pIcon = m.Icon
		}
		_, _ = s.db.Exec(ctx, `
			UPDATE member_locations SET place_name = $1, place_icon = $2
			WHERE member_id = $3
		`, pName, pIcon, ml.MemberID)
	}
}

// GeocodeAddress looks up an address or place query via OpenStreetMap Nominatim.
func (s *Service) GeocodeAddress(ctx context.Context, query string) (float64, float64, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return 0, 0, errors.New("address or coordinates required")
	}
	// Support direct "lat, lon" paste (e.g. from Google Maps)
	if parts := strings.Split(query, ","); len(parts) == 2 {
		lat, err1 := strconv.ParseFloat(strings.TrimSpace(parts[0]), 64)
		lon, err2 := strconv.ParseFloat(strings.TrimSpace(parts[1]), 64)
		if err1 == nil && err2 == nil && lat >= -90 && lat <= 90 && lon >= -180 && lon <= 180 {
			return lat, lon, nil
		}
	}

	reqURL := "https://nominatim.openstreetmap.org/search?format=json&limit=1&q=" + url.QueryEscape(query)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return 0, 0, err
	}
	req.Header.Set("User-Agent", "FamFrame/1.0 (self-hosted family wall planner)")
	resp, err := s.http.Do(req)
	if err != nil {
		return 0, 0, errors.New("could not look up address — try pasting lat, lon coordinates instead")
	}
	defer resp.Body.Close()

	var results []struct {
		Lat string `json:"lat"`
		Lon string `json:"lon"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&results); err != nil || len(results) == 0 {
		return 0, 0, errors.New("address not found — try a fuller address or paste lat, lon coordinates")
	}
	lat, err1 := strconv.ParseFloat(results[0].Lat, 64)
	lon, err2 := strconv.ParseFloat(results[0].Lon, 64)
	if err1 != nil || err2 != nil {
		return 0, 0, errors.New("invalid geocoding result")
	}
	return lat, lon, nil
}

// --- School Bus Notification Parsing & Storage ---

type MemberCandidate struct {
	ID      string
	Name    string
	Aliases string
}

type ParsedBusAlert struct {
	MemberID   *string
	MemberName string
	Status     string // "boarded", "exited", "approaching", "delayed", "info"
	BusLabel   string
}

var busNumberRe = regexp.MustCompile(`(?i)\b(?:bus|route)\s*#?\s*([0-9]+[A-Za-z]?)\b`)

// ParseBusNotification classifies a Where'sTheBus / school bus notification into a structured alert.
func ParseBusNotification(title, body string, candidates []MemberCandidate) ParsedBusAlert {
	combined := strings.TrimSpace(title + " " + body)
	lower := strings.ToLower(combined)

	res := ParsedBusAlert{
		Status: "info",
	}

	if m := busNumberRe.FindStringSubmatch(combined); len(m) >= 2 {
		res.BusLabel = "Bus " + strings.ToUpper(m[1])
	}

	// Detect status — check exited/off before boarded/on to avoid substring collisions.
	switch {
	case containsAny(lower, "got off", "off the bus", "left the bus", "exited", "departed", "dropped off", "scanned off", "unboarded", "stepped off", "arrived at school", "arrived home"):
		res.Status = "exited"
	case containsAny(lower, "got on", "on the bus", "boarded", "entered the bus", "picked up", "scanned on", "stepped on"):
		res.Status = "boarded"
	case containsAny(lower, "delay", "late", "behind schedule", "canceled", "cancelled", "substitute bus"):
		res.Status = "delayed"
	case containsAny(lower, "approaching", "minutes away", "min away", "arriving", "near your stop", "at your stop", "eta", "on its way"):
		res.Status = "approaching"
	}

	// Match family member by name or custom comma-separated bus_aliases (word boundary match).
	for i := range candidates {
		c := candidates[i]
		tokens := []string{c.Name}
		for _, a := range strings.Split(c.Aliases, ",") {
			if t := strings.TrimSpace(a); t != "" {
				tokens = append(tokens, t)
			}
		}
		for _, tok := range tokens {
			if matchWordInsensitive(combined, tok) || (res.BusLabel != "" && strings.EqualFold(normalizeBusAlias(tok), res.BusLabel)) {
				id := c.ID
				res.MemberID = &id
				res.MemberName = c.Name
				return res
			}
		}
	}

	return res
}

func normalizeBusAlias(tok string) string {
	if m := busNumberRe.FindStringSubmatch(tok); len(m) >= 2 {
		return "Bus " + strings.ToUpper(m[1])
	}
	return strings.TrimSpace(tok)
}

func containsAny(haystack string, needles ...string) bool {
	for _, n := range needles {
		if strings.Contains(haystack, n) {
			return true
		}
	}
	return false
}

func matchWordInsensitive(text, term string) bool {
	term = strings.TrimSpace(term)
	if term == "" {
		return false
	}
	re, err := regexp.Compile(`(?i)\b` + regexp.QuoteMeta(term) + `\b`)
	if err != nil {
		return strings.Contains(strings.ToLower(text), strings.ToLower(term))
	}
	return re.MatchString(text)
}

func (s *Service) IngestBusWebhookByToken(ctx context.Context, token, title, body string) (*BusEvent, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return nil, errors.New("missing token")
	}
	var householdID string
	err := s.db.QueryRow(ctx, `SELECT id FROM households WHERE bus_webhook_token = $1`, token).Scan(&householdID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, errors.New("invalid bus webhook token")
		}
		return nil, err
	}
	return s.RecordBusNotification(ctx, householdID, title, body)
}

func (s *Service) RecordBusNotification(ctx context.Context, householdID, title, body string) (*BusEvent, error) {
	title = strings.TrimSpace(title)
	body = strings.TrimSpace(body)
	if body == "" && title == "" {
		return nil, errors.New("notification message is empty")
	}
	if body == "" {
		body = title
		title = ""
	}

	rows, err := s.db.Query(ctx, `SELECT id, name, bus_aliases FROM family_members WHERE household_id = $1 ORDER BY sort_order ASC`, householdID)
	if err != nil {
		return nil, err
	}
	var candidates []MemberCandidate
	for rows.Next() {
		var c MemberCandidate
		if err := rows.Scan(&c.ID, &c.Name, &c.Aliases); err == nil {
			candidates = append(candidates, c)
		}
	}
	rows.Close()

	parsed := ParseBusNotification(title, body, candidates)

	var ev BusEvent
	err = s.db.QueryRow(ctx, `
		INSERT INTO bus_events (household_id, member_id, member_name, status, bus_label, title, raw_message)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		RETURNING id, household_id, member_id, member_name, status, bus_label, title, raw_message, received_at
	`, householdID, parsed.MemberID, parsed.MemberName, parsed.Status, parsed.BusLabel, title, body).Scan(
		&ev.ID, &ev.HouseholdID, &ev.MemberID, &ev.MemberName, &ev.Status, &ev.BusLabel, &ev.Title, &ev.RawMessage, &ev.ReceivedAt,
	)
	if err != nil {
		return nil, err
	}
	if s.broker != nil {
		s.broker.Publish(householdID, "location", "refresh")
		s.broker.Publish(householdID, "bus", "refresh")
	}
	return &ev, nil
}

func (s *Service) ListBusEvents(ctx context.Context, householdID string, since time.Time, limit int) ([]BusEvent, error) {
	if limit <= 0 {
		limit = 20
	}
	var rows pgx.Rows
	var err error
	if since.IsZero() {
		rows, err = s.db.Query(ctx, `
			SELECT b.id, b.household_id, b.member_id,
			       COALESCE(m.name, b.member_name, ''),
			       COALESCE(m.avatar_emoji, '🚌'),
			       COALESCE(m.color, '#F59E0B'),
			       b.status, b.bus_label, b.title, b.raw_message, b.received_at
			FROM bus_events b
			LEFT JOIN family_members m ON m.id = b.member_id
			WHERE b.household_id = $1
			ORDER BY b.received_at DESC
			LIMIT $2
		`, householdID, limit)
	} else {
		rows, err = s.db.Query(ctx, `
			SELECT b.id, b.household_id, b.member_id,
			       COALESCE(m.name, b.member_name, ''),
			       COALESCE(m.avatar_emoji, '🚌'),
			       COALESCE(m.color, '#F59E0B'),
			       b.status, b.bus_label, b.title, b.raw_message, b.received_at
			FROM bus_events b
			LEFT JOIN family_members m ON m.id = b.member_id
			WHERE b.household_id = $1 AND b.received_at >= $2
			ORDER BY b.received_at DESC
			LIMIT $3
		`, householdID, since.UTC(), limit)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var list []BusEvent
	for rows.Next() {
		var ev BusEvent
		if err := rows.Scan(
			&ev.ID, &ev.HouseholdID, &ev.MemberID,
			&ev.MemberName, &ev.MemberEmoji, &ev.MemberColor,
			&ev.Status, &ev.BusLabel, &ev.Title, &ev.RawMessage, &ev.ReceivedAt,
		); err != nil {
			return nil, err
		}
		list = append(list, ev)
	}
	return list, rows.Err()
}

func (s *Service) DeleteBusEvent(ctx context.Context, householdID, eventID string) error {
	_, err := s.db.Exec(ctx, `DELETE FROM bus_events WHERE id = $1 AND household_id = $2`, eventID, householdID)
	if err == nil && s.broker != nil {
		s.broker.Publish(householdID, "location", "refresh")
		s.broker.Publish(householdID, "bus", "refresh")
	}
	return err
}

func (s *Service) ClearBusEvents(ctx context.Context, householdID string) error {
	_, err := s.db.Exec(ctx, `DELETE FROM bus_events WHERE household_id = $1`, householdID)
	if err == nil && s.broker != nil {
		s.broker.Publish(householdID, "location", "refresh")
		s.broker.Publish(householdID, "bus", "refresh")
	}
	return err
}

// RelativeTime formats a compact human-readable elapsed time string (e.g., "Just now", "4m ago", "2h ago").
func RelativeTime(t time.Time, now time.Time) string {
	d := now.Sub(t)
	if d < 0 {
		d = 0
	}
	switch {
	case d < time.Minute:
		return "Just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	default:
		return t.Format("Jan 2")
	}
}
