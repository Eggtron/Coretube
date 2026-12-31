package server

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"syscall"

	"github.com/eggtron/coretube/internal/engine"
	"github.com/eggtron/coretube/internal/platform"
	"github.com/eggtron/coretube/internal/storage"
	"github.com/eggtron/coretube/internal/store"
)

func (s *Server) system(w http.ResponseWriter, r *http.Request, u *User) (any, error) {
	type use struct {
		Files int   `json:"files"`
		Size  int64 `json:"size"`
	}
	usage := map[string]use{storage.Local: {}, storage.S3: {}}
	rows, err := s.St.Query("SELECT storage,count(*),sum(size) FROM media_files GROUP BY storage")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var k string
		var x use
		if err := rows.Scan(&k, &x.Files, &x.Size); err != nil {
			return nil, err
		}
		usage[k] = x
	}
	var fs syscall.Statfs_t
	syscall.Statfs(s.Wk.DataDir, &fs)
	return map[string]any{"version": s.Version, "usage": usage, "move": s.Wk.MoveState(),
		"disk_free": uint64(fs.Bavail) * uint64(fs.Bsize), "disk_total": fs.Blocks * uint64(fs.Bsize)}, rows.Err()
}

func (s *Server) getSettings(w http.ResponseWriter, r *http.Request, u *User) (any, error) {
	return s.St.General(), nil
}

func (s *Server) putSettings(w http.ResponseWriter, r *http.Request, u *User) (any, error) {
	in, err := body[store.General](r)
	if err != nil {
		return nil, err
	}
	if in.Concurrency < 1 || in.Concurrency > 8 {
		return nil, bad("Gleichzeitige Downloads: 1 bis 8")
	}
	if in.DefaultInterval < 5 || in.DefaultInterval > 43200 {
		return nil, bad("Das Intervall muss zwischen 5 Minuten und 30 Tagen liegen")
	}
	if in.EngineChannel != "stable" && in.EngineChannel != "nightly" {
		return nil, bad("Unbekannter Kanal")
	}
	return nil, s.St.SetSetting("general", in)
}

// --- S3 ---

func (s *Server) getS3(w http.ResponseWriter, r *http.Request, u *User) (any, error) {
	c := s.Fs.Config()
	has := c.SecretKey != ""
	c.SecretKey = ""
	return struct {
		storage.S3Config
		HasSecret bool `json:"has_secret"`
	}{c, has}, nil
}

func (s *Server) s3Input(r *http.Request) (c storage.S3Config, err error) {
	if c, err = body[storage.S3Config](r); err != nil {
		return
	}
	old := s.Fs.Config()
	kept := strings.TrimSpace(c.SecretKey) == ""
	if kept {
		c.SecretKey = old.SecretKey
	}
	if err = c.Clean(); err != nil {
		return c, bad(err.Error())
	}
	// The stored key is only ever sent to the server it was entered for.
	if kept && c.Endpoint != old.Endpoint {
		return c, bad("Für einen neuen Endpoint bitte den Secret Key erneut eingeben")
	}
	return c, nil
}

func (s *Server) testS3(w http.ResponseWriter, r *http.Request, u *User) (any, error) {
	c, err := s.s3Input(r)
	if err != nil {
		return nil, err
	}
	return storage.Test(r.Context(), c), nil
}

func (s *Server) putS3(w http.ResponseWriter, r *http.Request, u *User) (any, error) {
	c, err := s.s3Input(r)
	if err != nil {
		return nil, err
	}
	if s.Wk.MoveState().Running {
		return nil, bad("Während einer Übertragung kann S3 nicht geändert werden")
	}
	if old := s.Fs.Config(); old.Bucket != "" && !old.Same(c) {
		var n int
		if err := s.St.QueryRow("SELECT count(*) FROM media_files WHERE storage='s3'").Scan(&n); err != nil {
			return nil, err
		}
		if n > 0 {
			return nil, bad("Im bisherigen Bucket liegen noch Dateien. Bitte erst auf den Server zurückholen, dann den Bucket wechseln.")
		}
	}
	if c.Enabled {
		for _, st := range storage.Test(r.Context(), c) {
			if !st.OK {
				return nil, bad("S3 wurde nicht aktiviert – " + st.Name + ": " + st.Error)
			}
		}
	}
	return nil, s.Fs.SetConfig(c)
}

func (s *Server) moveStorage(w http.ResponseWriter, r *http.Request, u *User) (any, error) {
	in, err := body[struct{ To string }](r)
	if err != nil {
		return nil, err
	}
	if in.To == "stop" {
		s.Wk.StopMove()
		return nil, nil
	}
	if in.To == storage.S3 && s.Fs.Config().Bucket == "" {
		return nil, bad("S3 ist nicht eingerichtet")
	}
	if err := s.Wk.Move(in.To); err != nil {
		return nil, bad(err.Error())
	}
	return nil, nil
}

// --- Engines and platforms ---

func (s *Server) getEngines(w http.ResponseWriter, r *http.Request, u *User) (any, error) {
	out := []engine.Info{}
	for _, n := range engine.Names {
		out = append(out, s.Eng.Info(n))
	}
	return out, nil
}

// updateEngine installs the newest version, or pins the given one.
func (s *Server) updateEngine(w http.ResponseWriter, r *http.Request, u *User) (any, error) {
	in, err := body[struct{ Version string }](r)
	if err != nil {
		return nil, err
	}
	name := r.PathValue("name")
	if !slices.Contains(engine.Names, name) {
		return nil, errNotFound
	}
	if s.Eng.Info(name).Busy {
		return nil, bad("Die Engine wird bereits aktualisiert")
	}
	go s.Eng.Update(s.Ctx, name, strings.TrimSpace(in.Version)) // the outcome shows up in Info
	return nil, nil
}

type platformView struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	HasCookies bool   `json:"has_cookies"`
	platform.Config
	Defaults platform.Config `json:"defaults"`
}

func (s *Server) getPlatforms(w http.ResponseWriter, r *http.Request, u *User) (any, error) {
	out := []platformView{}
	for _, d := range platform.Defaults {
		ck, err := s.Pl.Cookies(d.ID)
		out = append(out, platformView{d.ID, d.Name, ck != "" || err != nil, s.Pl.Config(d.ID), d.Config})
	}
	return out, nil
}

func (s *Server) putPlatform(w http.ResponseWriter, r *http.Request, u *User) (any, error) {
	d := platform.Get(r.PathValue("name"))
	if d == nil {
		return nil, errNotFound
	}
	c, err := body[platform.Config](r)
	if err != nil {
		return nil, err
	}
	for _, l := range [][]string{c.ListEngines, c.DownloadEngines} {
		if len(l) == 0 {
			return nil, bad("Mindestens eine Engine wird gebraucht")
		}
		for i, e := range l {
			if !slices.Contains(engine.Names, e) || slices.Contains(l[:i], e) {
				return nil, bad("Ungültige Engine-Reihenfolge")
			}
		}
	}
	for _, a := range []string{c.YtdlpArgs, c.GalleryArgs} {
		if _, err := platform.SplitArgs(a); err != nil {
			return nil, bad(err.Error())
		}
	}
	if c.Proxy = strings.TrimSpace(c.Proxy); c.Proxy != "" {
		p, err := url.Parse(c.Proxy)
		if err != nil || p.Host == "" || !slices.Contains([]string{"http", "https", "socks4", "socks5", "socks5h"}, p.Scheme) {
			return nil, bad("Proxy im Format http://benutzer:passwort@host:port oder socks5://… angeben")
		}
	}
	if c.Pause < 0 || c.Pause > 3600 || c.Parallel < 1 || c.Parallel > 8 {
		return nil, bad("Pause 0–3600 Sekunden, parallel 1–8")
	}
	c.Proxy = s.St.Seal(c.Proxy)
	return nil, s.St.SetSetting("platform."+d.ID, c)
}

var cookieDomains = map[string][]string{
	platform.YouTube:   {"youtube.com", "google.com"},
	platform.TikTok:    {"tiktok.com"},
	platform.Instagram: {"instagram.com"},
}

// putCookies stores a Netscape cookies.txt, reduced to the platform's domains.
func (s *Server) putCookies(w http.ResponseWriter, r *http.Request, u *User) (any, error) {
	d := platform.Get(r.PathValue("name"))
	if d == nil {
		return nil, errNotFound
	}
	in, err := body[struct{ Cookies string }](r)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(in.Cookies) == "" {
		return map[string]int{"count": 0}, s.St.SetSetting("cookies."+d.ID, "")
	}
	out := []string{"# Netscape HTTP Cookie File"}
	for _, l := range strings.Split(strings.ReplaceAll(in.Cookies, "\r", ""), "\n") {
		f := strings.Split(l, "\t")
		if len(f) != 7 {
			continue
		}
		dom := strings.TrimPrefix(strings.TrimPrefix(f[0], "#HttpOnly_"), ".")
		allow := cookieDomains[d.ID]
		if allow == nil || slices.ContainsFunc(allow, func(a string) bool { return dom == a || strings.HasSuffix(dom, "."+a) }) {
			out = append(out, l)
		}
	}
	if len(out) == 1 {
		return nil, bad("Keine passenden Cookies für " + d.Name + " gefunden. Erwartet wird eine cookies.txt im Netscape-Format.")
	}
	return map[string]int{"count": len(out) - 1}, s.St.SetSetting("cookies."+d.ID, s.St.Seal(strings.Join(out, "\n")+"\n"))
}

func (s *Server) testPlatform(w http.ResponseWriter, r *http.Request, u *User) (any, error) {
	in, err := body[struct{ URL string }](r)
	if err != nil {
		return nil, err
	}
	d := platform.Get(r.PathValue("name"))
	if d == nil {
		return nil, errNotFound
	}
	t, err := resolve(in.URL)
	if err != nil {
		return nil, err
	}
	if t.Platform != d.ID || t.Kind == "item" {
		return nil, bad("Bitte den Link zu einem Profil auf " + d.Name + " angeben")
	}
	tabs := d.DefaultTabs
	if len(tabs) > 1 {
		tabs = tabs[:1]
	}
	l, err := s.Pl.List(r.Context(), t.Platform, t.Kind, t.URL, tabs, 3)
	if err != nil {
		return nil, bad(err.Error())
	}
	entries := []platform.Entry{}
	for _, t := range l.Tabs {
		entries = append(entries, t...)
	}
	return map[string]any{"handle": l.Creator.Handle, "name": l.Creator.Name, "entries": entries}, nil
}

// --- Users ---

func (s *Server) listUsers(w http.ResponseWriter, r *http.Request, u *User) (any, error) {
	type row struct {
		ID       int64  `json:"id"`
		Name     string `json:"name"`
		Admin    bool   `json:"admin"`
		Disabled bool   `json:"disabled"`
		TOTP     bool   `json:"totp"`
		Passkeys int    `json:"passkeys"`
		Count    int    `json:"count"`
		Size     int64  `json:"size"`
	}
	rows, err := s.St.Query(`SELECT id,username,is_admin,disabled,totp_enabled,(SELECT count(*) FROM passkeys WHERE user_id=users.id),
		(SELECT count(*) FROM media WHERE user_id=users.id),(SELECT coalesce(sum(size),0) FROM media WHERE user_id=users.id) FROM users ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []row{}
	for rows.Next() {
		var x row
		if err := rows.Scan(&x.ID, &x.Name, &x.Admin, &x.Disabled, &x.TOTP, &x.Passkeys, &x.Count, &x.Size); err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

func (s *Server) addUser(w http.ResponseWriter, r *http.Request, u *User) (any, error) {
	in, err := body[struct {
		Username, Password string
		Admin              bool
	}](r)
	if err != nil {
		return nil, err
	}
	id, err := s.createUser(in.Username, in.Password, in.Admin)
	return map[string]int64{"id": id}, err
}

func (s *Server) updateUser(w http.ResponseWriter, r *http.Request, u *User) (any, error) {
	in, err := body[struct {
		Admin    *bool  `json:"admin"`
		Disabled *bool  `json:"disabled"`
		Password string `json:"password"`
		Reset2FA bool   `json:"reset_2fa"`
	}](r)
	if err != nil {
		return nil, err
	}
	id := pathID(r)
	if id == u.ID {
		return nil, bad("Das eigene Konto bitte unter „Konto“ verwalten")
	}
	if in.Password != "" {
		if err := validPassword(in.Password); err != nil {
			return nil, err
		}
		in.Password = hashPassword(in.Password)
	}
	err = s.St.Tx(func(tx *sql.Tx) error {
		var err error
		do := func(q string, a ...any) {
			_, e := tx.Exec(q, a...)
			err = errors.Join(err, e)
		}
		if in.Admin != nil {
			do("UPDATE users SET is_admin=? WHERE id=?", *in.Admin, id)
		}
		if in.Disabled != nil {
			do("UPDATE users SET disabled=? WHERE id=?", *in.Disabled, id)
		}
		if in.Password != "" {
			do("UPDATE users SET password_hash=? WHERE id=?", in.Password, id)
		}
		if in.Password != "" || in.Reset2FA || (in.Disabled != nil && *in.Disabled) {
			do("DELETE FROM sessions WHERE user_id=?", id)
		}
		if in.Reset2FA {
			do("DELETE FROM passkeys WHERE user_id=?", id)
		}
		return err
	})
	if err == nil && in.Reset2FA {
		err = s.clearTOTP(id)
	}
	return nil, err
}

func (s *Server) deleteUser(w http.ResponseWriter, r *http.Request, u *User) (any, error) {
	id := pathID(r)
	if id == u.ID {
		return nil, bad("Das eigene Konto kann nicht gelöscht werden")
	}
	// Stop their work first, so nothing new arrives while files are removed.
	if _, err := s.St.Exec("UPDATE users SET disabled=1 WHERE id=?", id); err != nil {
		return nil, err
	}
	jobs, err := s.St.Jobs("user_id=? AND status IN('queued','running')", id)
	if err != nil {
		return nil, err
	}
	for _, j := range jobs {
		if err := s.Wk.Remove(id, j.ID); err != nil {
			return nil, err
		}
	}
	rows, err := s.St.Query("SELECT id FROM media WHERE user_id=?", id)
	if err != nil {
		return nil, err
	}
	var ids []int64
	for rows.Next() {
		var x int64
		if err := rows.Scan(&x); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, x)
	}
	rows.Close()
	if err := s.Wk.DeleteMedia(context.WithoutCancel(r.Context()), id, ids, false); err != nil {
		return nil, err
	}
	_, err = s.St.Exec("DELETE FROM users WHERE id=?", id)
	return nil, err
}
