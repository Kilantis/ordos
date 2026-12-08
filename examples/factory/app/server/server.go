// Package server serves the JSON API and the web interface.
//
// People sign in with POST /api/login, which sets a session cookie; every
// application API route needs that session, except health, logout and the
// demonstration accounts and reset endpoints.
package server

import (
	"encoding/json"
	"errors"
	"io/fs"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"rooms/store"
)

// Server holds the dependencies of the handlers.
type Server struct {
	Store   *store.Store
	Web     fs.FS
	Now     func() time.Time
	Version string
}

// Handler returns the routes.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/health", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]string{"status": "ok", "version": s.Version})
	})
	mux.HandleFunc("POST /api/login", s.login)
	mux.HandleFunc("POST /api/logout", s.logout)
	mux.HandleFunc("GET /api/me", s.signedIn(s.me))
	mux.HandleFunc("GET /api/rooms", s.signedIn(s.rooms))
	mux.HandleFunc("POST /api/rooms", s.signedIn(facilities(s.saveRoom)))
	mux.HandleFunc("PUT /api/rooms/{id}", s.signedIn(facilities(s.saveRoom)))
	mux.HandleFunc("GET /api/schedule", s.signedIn(s.schedule))
	mux.HandleFunc("GET /api/bookings", s.signedIn(s.bookings))
	mux.HandleFunc("POST /api/bookings", s.signedIn(s.book))
	mux.HandleFunc("POST /api/bookings/{id}/cancel", s.signedIn(s.cancel))
	mux.HandleFunc("POST /api/demo/reset", s.reset)
	mux.HandleFunc("GET /api/demo/accounts", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]any{"accounts": store.SeedUsers, "password": store.DemoPassword})
	})
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) { problem(w, 404, "not_found", "Unknown API route.") })
	mux.Handle("/", spa(s.Web))
	return mux
}

const sessionCookie = "rooms_session"

type handler func(http.ResponseWriter, *http.Request, store.User)

// signedIn passes the session's user to h, or answers 401 without a session.
func (s *Server) signedIn(h handler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c, err := r.Cookie(sessionCookie)
		if err != nil {
			problem(w, 401, "unauthenticated", "Sign in to continue.")
			return
		}
		u, err := s.Store.Session(r.Context(), c.Value, s.Now())
		if errors.Is(err, store.ErrNotFound) {
			problem(w, 401, "unauthenticated", "Your session has expired: sign in again.")
			return
		}
		if err != nil {
			internal(w, err)
			return
		}
		h(w, r, u)
	}
}

// facilities lets only the facilities role through.
func facilities(h handler) handler {
	return func(w http.ResponseWriter, r *http.Request, u store.User) {
		if u.Role != store.RoleFacilities {
			problem(w, 403, "forbidden", "Only facilities can manage rooms.")
			return
		}
		h(w, r, u)
	}
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	var b struct {
		Login    string `json:"login"`
		Password string `json:"password"`
	}
	if !decode(w, r, &b) {
		return
	}
	u, token, err := s.Store.SignIn(r.Context(), strings.ToLower(strings.TrimSpace(b.Login)), b.Password, s.Now())
	if errors.Is(err, store.ErrBadCredentials) {
		problem(w, 401, "bad_credentials", "Wrong login or password.")
		return
	}
	if err != nil {
		internal(w, err)
		return
	}
	setSession(w, r, token, int(store.SessionLifetime.Seconds()))
	writeJSON(w, 200, u)
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(sessionCookie); err == nil {
		if err := s.Store.SignOut(r.Context(), c.Value); err != nil {
			internal(w, err)
			return
		}
	}
	setSession(w, r, "", -1)
	w.WriteHeader(204)
}

// setSession sets the session cookie, or deletes it when maxAge < 0.
func setSession(w http.ResponseWriter, r *http.Request, token string, maxAge int) {
	http.SetCookie(w, &http.Cookie{
		Name: sessionCookie, Value: token, Path: "/", MaxAge: maxAge, HttpOnly: true, SameSite: http.SameSiteLaxMode,
		Secure: r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https",
	})
}

func (s *Server) me(w http.ResponseWriter, r *http.Request, u store.User) { writeJSON(w, 200, u) }

func (s *Server) rooms(w http.ResponseWriter, r *http.Request, u store.User) {
	out, err := s.Store.Rooms(r.Context())
	reply(w, 200, out, err)
}

func (s *Server) saveRoom(w http.ResponseWriter, r *http.Request, u store.User) {
	var room store.Room
	if !decode(w, r, &room) {
		return
	}
	room.ID = 0
	status := 201
	if r.Method == http.MethodPut {
		id, ok := pathID(w, r, "Unknown room.")
		if !ok {
			return
		}
		room.ID, status = id, 200
	}
	out, err := s.Store.SaveRoom(r.Context(), room)
	if errors.Is(err, store.ErrNotFound) {
		problem(w, 404, "not_found", "Unknown room.")
		return
	}
	reply(w, status, out, err)
}

// date reads the date query parameter, today by default.
func (s *Server) date(w http.ResponseWriter, r *http.Request, name string) (string, bool) {
	d := r.URL.Query().Get(name)
	if d == "" {
		return s.Now().Format(store.DateLayout), true
	}
	if _, err := time.Parse(store.DateLayout, d); err != nil {
		writeJSON(w, 422, &store.RuleError{Code: store.CodeInvalid, Field: name, Message: "The date must be a YYYY-MM-DD date."})
		return "", false
	}
	return d, true
}

func (s *Server) schedule(w http.ResponseWriter, r *http.Request, u store.User) {
	date, ok := s.date(w, r, "date")
	if !ok {
		return
	}
	rooms, err := s.Store.Schedule(r.Context(), date)
	out := map[string]any{"date": date, "opensAt": store.Clock(store.OpensAt), "closesAt": store.Clock(store.ClosesAt),
		"step": store.Step, "rooms": rooms}
	reply(w, 200, out, err)
}

// bookings lists the signed-in person's bookings from ?from= (today by
// default); facilities get everyone's with ?all=true.
func (s *Server) bookings(w http.ResponseWriter, r *http.Request, u store.User) {
	from, ok := s.date(w, r, "from")
	if !ok {
		return
	}
	login := u.Login
	if r.URL.Query().Get("all") == "true" {
		if u.Role != store.RoleFacilities {
			problem(w, 403, "forbidden", "Only facilities see everyone's bookings.")
			return
		}
		login = ""
	}
	out, err := s.Store.Bookings(r.Context(), login, from)
	reply(w, 200, out, err)
}

func (s *Server) book(w http.ResponseWriter, r *http.Request, u store.User) {
	var req store.BookingRequest
	if !decode(w, r, &req) {
		return
	}
	b, err := s.Store.Book(r.Context(), req, u, s.Now())
	if errors.Is(err, store.ErrNotFound) {
		writeJSON(w, 422, &store.RuleError{Code: store.CodeInvalid, Field: "roomId", Message: "Unknown room."})
		return
	}
	reply(w, 201, b, err)
}

func (s *Server) cancel(w http.ResponseWriter, r *http.Request, u store.User) {
	id, ok := pathID(w, r, "Unknown booking.")
	if !ok {
		return
	}
	b, err := s.Store.Cancel(r.Context(), id, u, s.Now())
	if errors.Is(err, store.ErrNotFound) {
		problem(w, 404, "not_found", "Unknown booking.")
		return
	}
	reply(w, 200, b, err)
}

func (s *Server) reset(w http.ResponseWriter, r *http.Request) {
	if err := s.Store.Reset(r.Context(), s.Now()); err != nil {
		internal(w, err)
		return
	}
	w.WriteHeader(204)
}

func pathID(w http.ResponseWriter, r *http.Request, unknown string) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		problem(w, 404, "not_found", unknown)
	}
	return id, err == nil
}

func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		problem(w, 400, "invalid_json", "The body is not valid JSON.")
		return false
	}
	return true
}

// ruleStatus is the HTTP status of a broken rule.
var ruleStatus = map[string]int{store.CodeOverlap: 409, store.CodeCancelled: 409, store.CodeForbidden: 403}

// reply writes v with status, or the error: a broken rule as 422 (or its
// ruleStatus) with {error, field, message}, anything else as 500.
func reply(w http.ResponseWriter, status int, v any, err error) {
	if rerr, ok := errors.AsType[*store.RuleError](err); ok {
		code, found := ruleStatus[rerr.Code]
		if !found {
			code = 422
		}
		writeJSON(w, code, rerr)
		return
	}
	if err != nil {
		internal(w, err)
		return
	}
	writeJSON(w, status, v)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func problem(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, map[string]string{"error": code, "message": message})
}

func internal(w http.ResponseWriter, err error) {
	log.Printf("internal error: %v", err)
	problem(w, 500, "internal", "Internal error.")
}

// spa serves the built interface, and index.html for client-side routes.
func spa(web fs.FS) http.Handler {
	files := http.FileServerFS(web)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(r.URL.Path, "/")
		if name != "" {
			if _, err := fs.Stat(web, name); err == nil {
				if strings.HasPrefix(name, "assets/") {
					w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
				}
				files.ServeHTTP(w, r)
				return
			}
		}
		w.Header().Set("Cache-Control", "no-cache")
		http.ServeFileFS(w, r, web, "index.html")
	})
}
