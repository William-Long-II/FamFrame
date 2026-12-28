package handlers

import (
	"compress/gzip"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// securityHeadersMiddleware sets hardened HTTP response headers across the entire app.
func (s *Server) securityHeadersMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
		// Allow geolocation on same-origin for Family Map check-ins; block unnecessary sensors.
		h.Set("Permissions-Policy", "camera=(), microphone=(), payment=(), usb=(), geolocation=(self)")
		if s.Cfg != nil && s.Cfg.CookieSecure {
			h.Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
		}
		next.ServeHTTP(w, r)
	})
}

// csrfOriginMiddleware verifies same-origin on state-changing HTTP requests (POST/PUT/PATCH/DELETE),
// complementing SameSite=Lax cookies with defense-in-depth CSRF protection.
// Token-authenticated external webhooks (/api/location/*, /api/bus/*) are exempt.
func (s *Server) csrfOriginMiddleware(next http.Handler) http.Handler {
	var allowedBaseHost string
	if s.Cfg != nil && s.Cfg.BaseURL != "" {
		if u, err := url.Parse(s.Cfg.BaseURL); err == nil {
			allowedBaseHost = strings.ToLower(u.Host)
		}
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions:
			next.ServeHTTP(w, r)
			return
		}

		// Public token-authenticated mobile/automation webhooks accept cross-origin POSTs.
		if strings.HasPrefix(r.URL.Path, "/api/location/") || strings.HasPrefix(r.URL.Path, "/api/bus/") {
			next.ServeHTTP(w, r)
			return
		}

		// Modern browsers send Sec-Fetch-Site reliably on all form/fetch requests.
		if sfs := strings.ToLower(strings.TrimSpace(r.Header.Get("Sec-Fetch-Site"))); sfs != "" {
			if sfs == "cross-site" {
				http.Error(w, "Cross-site request blocked", http.StatusForbidden)
				return
			}
		}

		// Check Origin header whenever present.
		if origin := strings.TrimSpace(r.Header.Get("Origin")); origin != "" && origin != "null" {
			u, err := url.Parse(origin)
			if err != nil {
				http.Error(w, "Invalid origin", http.StatusForbidden)
				return
			}
			originHost := strings.ToLower(u.Host)
			reqHost := strings.ToLower(r.Host)
			if originHost != reqHost && (allowedBaseHost == "" || originHost != allowedBaseHost) {
				http.Error(w, "Cross-origin request blocked", http.StatusForbidden)
				return
			}
		}

		next.ServeHTTP(w, r)
	})
}

// ipRateLimiter is a zero-dependency, memory-bounded per-IP fixed-window rate limiter for auth endpoints.
type ipRateLimiter struct {
	mu      sync.Mutex
	buckets map[string]*rateBucket
	limit   int
	window  time.Duration
	lastGC  time.Time
}

type rateBucket struct {
	count   int
	resetAt time.Time
}

func newIPRateLimiter(limit int, window time.Duration) *ipRateLimiter {
	return &ipRateLimiter{
		buckets: make(map[string]*rateBucket),
		limit:   limit,
		window:  window,
		lastGC:  time.Now(),
	}
}

func (l *ipRateLimiter) allow(ip string) bool {
	now := time.Now()
	l.mu.Lock()
	defer l.mu.Unlock()

	if now.Sub(l.lastGC) > 5*time.Minute || len(l.buckets) > 4096 {
		for k, b := range l.buckets {
			if now.After(b.resetAt) {
				delete(l.buckets, k)
			}
		}
		l.lastGC = now
	}

	b, ok := l.buckets[ip]
	if !ok || now.After(b.resetAt) {
		l.buckets[ip] = &rateBucket{count: 1, resetAt: now.Add(l.window)}
		return true
	}
	if b.count >= l.limit {
		return false
	}
	b.count++
	return true
}

func clientIP(r *http.Request) string {
	if xff := strings.TrimSpace(r.Header.Get("X-Forwarded-For")); xff != "" {
		if first, _, _ := strings.Cut(xff, ","); strings.TrimSpace(first) != "" {
			return strings.TrimSpace(first)
		}
	}
	if xri := strings.TrimSpace(r.Header.Get("X-Real-IP")); xri != "" {
		return xri
	}
	host, _, err := net.SplitHostPort(strings.TrimSpace(r.RemoteAddr))
	if err == nil && host != "" {
		return host
	}
	return r.RemoteAddr
}

func (s *Server) rateLimit(lim *ipRateLimiter, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !lim.allow(clientIP(r)) {
			w.Header().Set("Retry-After", "60")
			http.Error(w, "Too many attempts — please wait a minute and try again.", http.StatusTooManyRequests)
			return
		}
		next(w, r)
	}
}

// gzipMiddleware compresses text/HTML/CSS/JS/JSON/SVG responses for lean bandwidth usage,
// while skipping SSE streams (/events) and already-compressed image files.
var gzipWriterPool = sync.Pool{
	New: func() any {
		w, _ := gzip.NewWriterLevel(io.Discard, gzip.DefaultCompression)
		return w
	},
}

type gzipResponseWriter struct {
	http.ResponseWriter
	gz          *gzip.Writer
	wroteHeader bool
	useGzip     bool
}

func (g *gzipResponseWriter) WriteHeader(code int) {
	if g.wroteHeader {
		return
	}
	g.wroteHeader = true
	ct := strings.ToLower(g.Header().Get("Content-Type"))
	if code != http.StatusNoContent && code != http.StatusNotModified && isCompressibleContentType(ct) && g.Header().Get("Content-Encoding") == "" {
		g.useGzip = true
		g.Header().Set("Content-Encoding", "gzip")
		g.Header().Add("Vary", "Accept-Encoding")
		g.Header().Del("Content-Length")
	}
	g.ResponseWriter.WriteHeader(code)
}

func (g *gzipResponseWriter) Write(b []byte) (int, error) {
	if !g.wroteHeader {
		if g.Header().Get("Content-Type") == "" {
			g.Header().Set("Content-Type", http.DetectContentType(b))
		}
		g.WriteHeader(http.StatusOK)
	}
	if g.useGzip {
		if g.gz == nil {
			g.gz = gzipWriterPool.Get().(*gzip.Writer)
			g.gz.Reset(g.ResponseWriter)
		}
		return g.gz.Write(b)
	}
	return g.ResponseWriter.Write(b)
}

func (g *gzipResponseWriter) Flush() {
	if g.gz != nil {
		_ = g.gz.Flush()
	}
	if f, ok := g.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (g *gzipResponseWriter) close() {
	if g.gz != nil {
		_ = g.gz.Close()
		gzipWriterPool.Put(g.gz)
		g.gz = nil
	}
}

func isCompressibleContentType(ct string) bool {
	if ct == "" {
		return false
	}
	return strings.HasPrefix(ct, "text/") ||
		strings.Contains(ct, "application/json") ||
		strings.Contains(ct, "application/javascript") ||
		strings.Contains(ct, "application/manifest+json") ||
		strings.Contains(ct, "image/svg+xml")
}

func gzipMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") ||
			r.URL.Path == "/events" ||
			strings.HasPrefix(r.URL.Path, "/photos/file/") {
			next.ServeHTTP(w, r)
			return
		}
		grw := &gzipResponseWriter{ResponseWriter: w}
		defer grw.close()
		next.ServeHTTP(grw, r)
	})
}
