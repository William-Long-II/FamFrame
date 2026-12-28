package version

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Version is injected at build time via -ldflags "-X famframe/internal/version.Version=v1.0.0".
var Version = "dev"

const (
	RepoURL    = "https://github.com/William-Long-II/FamFrame"
	ReleasesAPI = "https://api.github.com/repos/William-Long-II/FamFrame/releases/latest"
	SupportURL = "https://buymeacoffee.com/darkomenzz"
)

type UpdateInfo struct {
	Current         string
	Latest          string
	ReleaseURL      string
	UpdateAvailable bool
	CheckedAt       time.Time
}

type Checker struct {
	mu      sync.Mutex
	cached  UpdateInfo
	expires time.Time
	client  *http.Client
}

func NewChecker() *Checker {
	return &Checker{
		client: &http.Client{Timeout: 2500 * time.Millisecond},
	}
}

func (c *Checker) Get(ctx context.Context, force bool) UpdateInfo {
	c.mu.Lock()
	if !force && time.Now().Before(c.expires) && !c.cached.CheckedAt.IsZero() {
		info := c.cached
		c.mu.Unlock()
		return info
	}
	c.mu.Unlock()

	info := UpdateInfo{
		Current:    Version,
		ReleaseURL: RepoURL + "/releases",
		CheckedAt:  time.Now(),
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, ReleasesAPI, nil)
	if err == nil {
		req.Header.Set("Accept", "application/vnd.github+json")
		req.Header.Set("User-Agent", "FamFrame/"+Version)
		resp, err := c.client.Do(req)
		if err == nil {
			defer resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				var rel struct {
					TagName string `json:"tag_name"`
					HTMLURL string `json:"html_url"`
				}
				if json.NewDecoder(resp.Body).Decode(&rel) == nil && rel.TagName != "" {
					info.Latest = rel.TagName
					if rel.HTMLURL != "" {
						info.ReleaseURL = rel.HTMLURL
					}
					info.UpdateAvailable = IsNewer(Version, rel.TagName)
				}
			}
		}
	}

	c.mu.Lock()
	c.cached = info
	c.expires = time.Now().Add(6 * time.Hour)
	c.mu.Unlock()
	return info
}

// IsNewer reports whether latest represents a higher semantic version than current.
func IsNewer(current, latest string) bool {
	cMaj, cMin, cPat, okC := parseSemver(current)
	lMaj, lMin, lPat, okL := parseSemver(latest)
	if !okC || !okL {
		return false
	}
	if lMaj != cMaj {
		return lMaj > cMaj
	}
	if lMin != cMin {
		return lMin > cMin
	}
	return lPat > cPat
}

func parseSemver(v string) (int, int, int, bool) {
	v = strings.TrimSpace(strings.TrimPrefix(v, "v"))
	if idx := strings.IndexAny(v, "-+"); idx >= 0 {
		v = v[:idx]
	}
	parts := strings.Split(v, ".")
	if len(parts) < 2 || len(parts) > 3 {
		return 0, 0, 0, false
	}
	maj, err1 := strconv.Atoi(parts[0])
	min, err2 := strconv.Atoi(parts[1])
	pat := 0
	var err3 error
	if len(parts) == 3 {
		pat, err3 = strconv.Atoi(parts[2])
	}
	if err1 != nil || err2 != nil || err3 != nil {
		return 0, 0, 0, false
	}
	return maj, min, pat, true
}
