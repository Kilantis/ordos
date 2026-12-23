package api

import (
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

const maxLoginSources = 4096

type loginCredit struct {
	available float64
	updated   time.Time
}

// Public limits use the TCP peer, never caller-controlled forwarding headers.
// Proxies therefore share one allowance unless they preserve the source address.
type publicLimits struct {
	mu        sync.Mutex
	login     map[string]loginCredit
	downloads map[string]int
	now       func() time.Time
}

func newPublicLimits(now func() time.Time) *publicLimits {
	return &publicLimits{login: make(map[string]loginCredit), downloads: make(map[string]int), now: now}
}

func sourceAddress(address string) string {
	if host, _, err := net.SplitHostPort(address); err == nil {
		return host
	}
	return address
}

func (l *publicLimits) allowLogin(source string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	credit, found := l.login[source]
	if !found {
		if len(l.login) >= maxLoginSources {
			// Entries expire once their full burst has replenished. Do not
			// evict a throttled peer merely because more source IPs arrive.
			for key, entry := range l.login {
				if now.Sub(entry.updated) >= 25*time.Second {
					delete(l.login, key)
				}
			}
			if len(l.login) >= maxLoginSources {
				return false
			}
		}
		credit = loginCredit{available: 5, updated: now}
	}
	credit.available = min(5, credit.available+max(0, now.Sub(credit.updated).Seconds())/5)
	credit.updated = now
	allowed := credit.available >= 1
	if allowed {
		credit.available--
	}
	l.login[source] = credit
	return allowed
}

func (l *publicLimits) beginDownload(source string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.downloads[source] >= 16 {
		return false
	}
	l.downloads[source]++
	return true
}

func (l *publicLimits) endDownload(source string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.downloads[source]--
	if l.downloads[source] == 0 {
		delete(l.downloads, source)
	}
}

func (l *publicLimits) middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		source := sourceAddress(r.RemoteAddr)
		retry := 0
		login := r.Method == http.MethodPost && (r.URL.Path == userRoutes+"/auth/login" || (strings.HasPrefix(r.URL.Path, userRoutes+"/auth/cli/") && r.URL.Path != userRoutes+"/auth/cli/refresh"))
		if (login || r.Method == http.MethodGet && r.URL.Path == userRoutes+"/auth/oidc/start") && !l.allowLogin(source) {
			retry = 5
		}
		if r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, userRoutes+"/workers/") {
			if !l.beginDownload(source) {
				retry = 1
			} else {
				defer l.endDownload(source)
			}
		}
		if retry != 0 {
			if retry == 5 {
				w.Header().Set("Retry-After", "5")
			} else {
				w.Header().Set("Retry-After", "1")
			}
			w.Header().Set("Cache-Control", "no-store")
			writeFailure(w, failureOf(http.StatusTooManyRequests, "too many requests from this source"))
			return
		}
		next.ServeHTTP(w, r)
	})
}
