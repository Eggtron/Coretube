// Package server is the HTTP API and serves the embedded web app.
package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io/fs"
	"log"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/eggtron/coretube/internal/engine"
	"github.com/eggtron/coretube/internal/platform"
	"github.com/eggtron/coretube/internal/storage"
	"github.com/eggtron/coretube/internal/store"
	"github.com/eggtron/coretube/internal/worker"
)

type Server struct {
	St        *store.Store
	Fs        *storage.Storage
	Pl        *platform.Service
	Eng       *engine.Manager
	Wk        *worker.Worker
	Web       fs.FS
	PublicURL string
	Version   string
	Ctx       context.Context // ends when the app stops

	setupToken string
	tickets    *tickets
	limits     *limiter
}

type apiError struct {
	Status int
	Msg    string
}

func (e *apiError) Error() string { return e.Msg }

func bad(msg string) error { return &apiError{http.StatusBadRequest, msg} }

var errNotFound = &apiError{http.StatusNotFound, "Nicht gefunden"}

type ok struct {
	OK bool `json:"ok"`
}

type User struct {
	ID        int64
	Name      string
	IsAdmin   bool
	SessionID int64
}

type handler func(w http.ResponseWriter, r *http.Request, u *User) (any, error)

// api wraps a handler: authentication, JSON output and errors.
func (s *Server) api(level int, h handler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var u *User
		if level > public {
			var err error
			if u, err = s.session(r); err != nil {
				reply(w, nil, err)
				return
			}
			if u == nil {
				reply(w, nil, &apiError{http.StatusUnauthorized, "Bitte anmelden"})
				return
			}
			if level == admin && !u.IsAdmin {
				reply(w, nil, &apiError{http.StatusForbidden, "Nur für Admins"})
				return
			}
		}
		r.Body = http.MaxBytesReader(w, r.Body, 4<<20)
		v, err := h(w, r, u)
		reply(w, v, err)
	}
}

const (
	public = iota
	member
	admin
)

// raw marks responses the handler has already written.
type raw struct{}

func reply(w http.ResponseWriter, v any, err error) {
	if _, done := v.(raw); done && err == nil {
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	if err != nil {
		var a *apiError
		if errors.Is(err, sql.ErrNoRows) {
			a = errNotFound
		} else if !errors.As(err, &a) {
			log.Printf("api: %v", err)
			a = &apiError{http.StatusInternalServerError, "Interner Fehler"}
		}
		w.WriteHeader(a.Status)
		json.NewEncoder(w).Encode(map[string]string{"error": a.Msg})
		return
	}
	if v == nil {
		v = ok{true}
	}
	json.NewEncoder(w).Encode(v)
}

func body[T any](r *http.Request) (v T, err error) {
	if err = json.NewDecoder(r.Body).Decode(&v); err != nil {
		err = bad("Ungültige Anfrage")
	}
	return
}

func pathID(r *http.Request) int64 {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	return id
}

func (s *Server) Handler() (http.Handler, error) {
	s.tickets, s.limits = newTickets(), newLimiter()
	if err := s.prepareSetup(); err != nil {
		return nil, err
	}
	m := http.NewServeMux()
	on := func(p string, level int, h handler) { m.HandleFunc(p, s.api(level, h)) }

	on("GET /api/state", public, s.getState)
	on("POST /api/setup", public, s.setup)
	on("POST /api/login", public, s.login)
	on("POST /api/login/totp", public, s.loginTOTP)
	on("POST /api/login/passkey/begin", public, s.passkeyLoginBegin)
	on("POST /api/login/passkey/finish", public, s.passkeyLoginFinish)
	on("POST /api/logout", member, s.logout)

	on("GET /api/account", member, s.account)
	on("POST /api/account/password", member, s.changePassword)
	on("POST /api/account/totp/begin", member, s.totpBegin)
	on("POST /api/account/totp/enable", member, s.totpEnable)
	on("POST /api/account/totp/disable", member, s.totpDisable)
	on("POST /api/account/passkeys/begin", member, s.passkeyBegin)
	on("POST /api/account/passkeys/finish", member, s.passkeyFinish)
	on("DELETE /api/account/passkeys/{id}", member, s.passkeyDelete)
	on("DELETE /api/account/sessions/{id}", member, s.sessionDelete)

	on("GET /api/media", member, s.listMedia)
	on("POST /api/media/actions", member, s.mediaActions)
	on("GET /api/media/{id}/albums", member, s.mediaAlbums)
	on("PUT /api/media/{id}/look", member, s.putLook)
	on("POST /api/media/{id}/snapshots", member, s.addSnapshot)
	on("GET /api/ai", member, s.aiInfo)
	on("POST /api/stills", member, s.addStill)
	on("GET /api/stills/{id}", member, s.getStill)
	on("GET /api/stills/{id}/image", member, s.stillImage)
	on("DELETE /api/stills/{id}", member, s.dropStill)
	on("GET /api/media/{id}/enhance", member, s.enhancing)
	on("POST /api/media/{id}/enhance", member, s.enhance)
	on("DELETE /api/media/{id}/enhance", member, s.dropEnhanced)
	on("GET /api/files/{id}", member, s.serveFile)
	on("GET /api/files/{id}/frames", member, s.frames)
	on("GET /api/thumbs/{id}", member, s.serveThumb)
	on("GET /api/avatars/{id}", member, s.serveAvatar)
	on("GET /api/creators", member, s.listCreators)
	on("GET /api/albums", member, s.listAlbums)
	on("POST /api/albums", member, s.saveAlbum)
	on("PUT /api/albums/{id}", member, s.saveAlbum)
	on("DELETE /api/albums/{id}", member, s.deleteAlbum)

	on("POST /api/resolve", member, s.resolve)
	on("GET /api/status", member, s.status)
	on("GET /api/jobs/stats", member, s.jobStats)
	on("GET /api/jobs", member, s.listJobs)
	on("POST /api/jobs", member, s.addJob)
	on("DELETE /api/jobs/{id}", member, s.deleteJob)
	on("POST /api/jobs/{id}/retry", member, s.retryJob)
	on("POST /api/jobs/clear", member, s.clearJobs)
	on("GET /api/subscriptions", member, s.listSubs)
	on("POST /api/subscriptions", member, s.addSub)
	on("POST /api/subscriptions/check", member, s.checkSubs)
	on("DELETE /api/subscriptions/{id}/held", member, s.dropHeld)
	on("POST /api/subscriptions/{id}/sync", member, s.syncSub)
	on("POST /api/subscriptions/{id}/media", member, s.addToSub)
	on("POST /api/uploads", member, s.newUpload)
	on("PUT /api/uploads/{id}", member, s.putUpload)
	on("DELETE /api/uploads/{id}", member, s.dropUpload)
	on("PUT /api/subscriptions/{id}", member, s.updateSub)
	on("DELETE /api/subscriptions/{id}", member, s.deleteSub)

	on("GET /api/admin/system", admin, s.system)
	on("GET /api/admin/settings", admin, s.getSettings)
	on("PUT /api/admin/settings", admin, s.putSettings)
	on("GET /api/admin/s3", admin, s.getS3)
	on("PUT /api/admin/s3", admin, s.putS3)
	on("POST /api/admin/s3/test", admin, s.testS3)
	on("POST /api/admin/storage/move", admin, s.moveStorage)
	on("GET /api/admin/engines", admin, s.getEngines)
	on("POST /api/admin/engines/{name}", admin, s.updateEngine)
	on("GET /api/admin/platforms", admin, s.getPlatforms)
	on("PUT /api/admin/platforms/{name}", admin, s.putPlatform)
	on("PUT /api/admin/platforms/{name}/cookies", admin, s.putCookies)
	on("POST /api/admin/platforms/{name}/test", admin, s.testPlatform)
	on("GET /api/admin/users", admin, s.listUsers)
	on("POST /api/admin/users", admin, s.addUser)
	on("PUT /api/admin/users/{id}", admin, s.updateUser)
	on("DELETE /api/admin/users/{id}", admin, s.deleteUser)

	m.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) { reply(w, nil, errNotFound) })
	m.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		if err := s.St.PingContext(r.Context()); err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		w.Write([]byte("ok"))
	})
	m.HandleFunc("/", s.serveWeb)
	return http.NewCrossOriginProtection().Handler(s.headers(m)), nil
}

func (s *Server) headers(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Media may come straight from the S3 bucket, whose host is configurable.
		src := "https:"
		if strings.HasPrefix(s.Fs.Config().Endpoint, "http:") {
			src += " http:"
		}
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob: "+src+
			"; media-src 'self' blob: "+src+"; object-src 'none'; base-uri 'none'; frame-ancestors 'none'; form-action 'self'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		next.ServeHTTP(w, r)
	})
}

func (s *Server) serveWeb(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimPrefix(r.URL.Path, "/")
	if st, err := fs.Stat(s.Web, name); name == "" || err != nil || st.IsDir() {
		if strings.HasPrefix(name, "assets/") {
			http.NotFound(w, r)
			return
		}
		name = "index.html"
	}
	if strings.HasPrefix(name, "assets/") {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	} else {
		w.Header().Set("Cache-Control", "no-cache")
	}
	if name == "index.html" {
		b, err := fs.ReadFile(s.Web, name)
		if err != nil {
			http.Error(w, "Web-App fehlt, bitte web/ bauen", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write(b)
		return
	}
	http.ServeFileFS(w, r, s.Web, name)
}

func isHTTPS(r *http.Request) bool {
	return r.TLS != nil || strings.HasPrefix(strings.ToLower(r.Header.Get("X-Forwarded-Proto")), "https")
}

// clientIP trusts the last X-Forwarded-For entry, which the proxy in front adds.
func clientIP(r *http.Request) string {
	if x := r.Header.Get("X-Forwarded-For"); x != "" {
		p := strings.Split(x, ",")
		return strings.TrimSpace(p[len(p)-1])
	}
	h, _, _ := net.SplitHostPort(r.RemoteAddr)
	return h
}

// Serve listens until ctx ends.
func Serve(ctx context.Context, addr string, h http.Handler) error {
	srv := &http.Server{Addr: addr, Handler: h, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 2 * time.Minute}
	errc := make(chan error, 1)
	go func() { errc <- srv.ListenAndServe() }()
	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	c, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	srv.Shutdown(c)
	return nil
}
