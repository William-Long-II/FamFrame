package calendar

import "time"

type Connection struct {
	ID                 string
	HouseholdID        string
	MemberID           *string
	MemberName         string
	Provider           string // "google", "outlook", "ics"
	Name               string
	AccountEmail       string
	ExternalCalendarID string
	ICSURL             string
	AccessTokenEnc     []byte
	RefreshTokenEnc    []byte
	TokenExpiry        *time.Time
	SyncCursor         string
	Color              string
	ReadOnly           bool
	Enabled            bool
	LastSyncedAt       *time.Time
	LastError          string
}

type Event struct {
	ID           string
	HouseholdID  string
	ConnectionID *string
	Provider     string // "", "google", "outlook", "ics"
	MemberID     *string
	MemberName   string
	MemberEmoji  string
	ExternalID   string
	ETag         string
	Title        string
	Description  string
	Location     string
	StartAt      time.Time
	EndAt        time.Time
	AllDay       bool
	RRule        string
	Color        string
	ReadOnly     bool
}

type EventInput struct {
	ConnectionID *string
	MemberID     *string
	Title        string
	Description  string
	Location     string
	StartAt      time.Time
	EndAt        time.Time
	AllDay       bool
	RRule        string
	Color        string
}

// RemoteCalendar represents an available calendar inside a connected Google or Outlook account.
type RemoteCalendar struct {
	ID       string
	Name     string
	Primary  bool
	ReadOnly bool
	Color    string
}
