package calendar

import (
	"sync"
	"time"

	"famframe/internal/crypto"
)

// PendingOAuth holds an authenticated Google/Outlook token briefly while the user picks which calendars to sync.
type PendingOAuth struct {
	Token           string
	HouseholdID     string
	Provider        string // "google" | "outlook"
	AccountEmail    string
	AccessTokenEnc  []byte
	RefreshTokenEnc []byte
	TokenExpiry     time.Time
	Calendars       []RemoteCalendar
	ExpiresAt       time.Time
}

type CalendarSelection struct {
	ExternalCalendarID string
	Name               string
	MemberID           *string
	Color              string
	ReadOnly           bool
}

type pendingStore struct {
	mu    sync.Mutex
	items map[string]*PendingOAuth
}

func newPendingStore() *pendingStore {
	return &pendingStore{items: make(map[string]*PendingOAuth)}
}

func (p *pendingStore) Put(item *PendingOAuth) (string, error) {
	tok, err := crypto.RandomToken(24)
	if err != nil {
		return "", err
	}
	item.Token = tok
	item.ExpiresAt = time.Now().Add(15 * time.Minute)

	p.mu.Lock()
	defer p.mu.Unlock()
	now := time.Now()
	for k, v := range p.items {
		if now.After(v.ExpiresAt) {
			delete(p.items, k)
		}
	}
	p.items[tok] = item
	return tok, nil
}

func (p *pendingStore) Get(token, householdID string) *PendingOAuth {
	p.mu.Lock()
	defer p.mu.Unlock()
	item, ok := p.items[token]
	if !ok || item.HouseholdID != householdID || time.Now().After(item.ExpiresAt) {
		delete(p.items, token)
		return nil
	}
	return item
}

func (p *pendingStore) Delete(token string) {
	p.mu.Lock()
	delete(p.items, token)
	p.mu.Unlock()
}
