package server

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image/png"
	"log"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"
	"github.com/pquerna/otp/totp"
	"golang.org/x/crypto/argon2"

	"github.com/eggtron/coretube/internal/store"
)

const (
	cookieName  = "coretube_session"
	sessionDays = 60
)

func token(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func hashToken(t string) string {
	h := sha256.Sum256([]byte(t))
	return hex.EncodeToString(h[:])
}

// Argon2id with the OWASP baseline; the semaphore bounds memory under load.
var hashSlots = make(chan struct{}, 3)

func derive(pw string, salt []byte) []byte {
	hashSlots <- struct{}{}
	defer func() { <-hashSlots }()
	return argon2.IDKey([]byte(pw), salt, 2, 19*1024, 1, 32)
}

func hashPassword(pw string) string {
	salt := make([]byte, 16)
	rand.Read(salt)
	return "argon2id$" + base64.RawStdEncoding.EncodeToString(salt) + "$" + base64.RawStdEncoding.EncodeToString(derive(pw, salt))
}

func checkPassword(hash, pw string) bool {
	p := strings.Split(hash, "$")
	if len(p) != 3 {
		derive(pw, make([]byte, 16)) // same effort for unknown users
		return false
	}
	salt, _ := base64.RawStdEncoding.DecodeString(p[1])
	want, _ := base64.RawStdEncoding.DecodeString(p[2])
	return subtle.ConstantTimeCompare(derive(pw, salt), want) == 1
}

var userRe = regexp.MustCompile(`^[\w.\-@]{2,40}$`)

func validPassword(pw string) error {
	if len([]rune(pw)) < 10 || len(pw) > 500 {
		return bad("Das Passwort braucht mindestens 10 Zeichen")
	}
	return nil
}

func (s *Server) createUser(name, pw string, isAdmin bool) (id int64, err error) {
	name = strings.TrimSpace(name)
	if !userRe.MatchString(name) {
		return 0, bad("Benutzername: 2–40 Zeichen, nur Buchstaben, Ziffern und . _ - @")
	}
	if err := validPassword(pw); err != nil {
		return 0, err
	}
	wid := make([]byte, 32)
	rand.Read(wid)
	err = s.St.QueryRow(`INSERT INTO users(username,password_hash,is_admin,webauthn_id,created_at) VALUES(?,?,?,?,?)
		ON CONFLICT DO NOTHING RETURNING id`, name, hashPassword(pw), isAdmin, wid, store.Now()).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		err = bad("Diesen Benutzernamen gibt es schon")
	}
	return
}

func (s *Server) needsSetup() bool {
	var n int
	return s.St.QueryRow("SELECT count(*) FROM users").Scan(&n) == nil && n == 0
}

// prepareSetup creates the first admin from the environment, or prints the
// token that allows whoever reads the log to create it.
func (s *Server) prepareSetup() error {
	if !s.needsSetup() {
		return nil
	}
	if pw := os.Getenv("ADMIN_PASSWORD"); pw != "" {
		name := os.Getenv("ADMIN_USERNAME")
		if name == "" {
			name = "admin"
		}
		if _, err := s.createUser(name, pw, true); err != nil {
			return fmt.Errorf("ADMIN_USERNAME/ADMIN_PASSWORD: %w", err)
		}
		log.Printf("admin %q created from the environment", name)
		return nil
	}
	s.setupToken = token(12)
	log.Printf("==> Ersteinrichtung: Setup-Code %s", s.setupToken)
	return nil
}

func (s *Server) getState(w http.ResponseWriter, r *http.Request, _ *User) (any, error) {
	u, err := s.session(r)
	if err != nil {
		return nil, err
	}
	if u == nil {
		return map[string]any{"setup": s.needsSetup(), "user": nil}, nil
	}
	return map[string]any{"setup": false, "version": s.Version,
		"user":             map[string]any{"id": u.ID, "name": u.Name, "admin": u.IsAdmin},
		"default_interval": s.St.General().DefaultInterval}, nil
}

func (s *Server) setup(w http.ResponseWriter, r *http.Request, _ *User) (any, error) {
	in, err := body[struct{ Code, Username, Password string }](r)
	if err != nil {
		return nil, err
	}
	if !s.limits.allow("setup:"+clientIP(r), 10) {
		return nil, errTooMany
	}
	if !s.needsSetup() || s.setupToken == "" || subtle.ConstantTimeCompare([]byte(strings.TrimSpace(in.Code)), []byte(s.setupToken)) != 1 {
		return nil, &apiError{http.StatusForbidden, "Der Setup-Code stimmt nicht. Er steht im Log des Containers."}
	}
	id, err := s.createUser(in.Username, in.Password, true)
	if err != nil {
		return nil, err
	}
	return nil, s.startSession(w, r, id)
}

func (s *Server) session(r *http.Request) (*User, error) {
	c, err := r.Cookie(cookieName)
	if err != nil {
		return nil, nil
	}
	var u User
	var seen int64
	now := store.Now()
	err = s.St.QueryRow(`SELECT u.id,u.username,u.is_admin,s.id,s.last_seen FROM sessions s JOIN users u ON u.id=s.user_id
		WHERE s.token_hash=? AND s.expires_at>? AND u.disabled=0`, hashToken(c.Value), now).Scan(&u.ID, &u.Name, &u.IsAdmin, &u.SessionID, &seen)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if now-seen > 3600 {
		s.St.Exec("UPDATE sessions SET last_seen=? WHERE id=?", now, u.SessionID)
	}
	return &u, nil
}

func (s *Server) startSession(w http.ResponseWriter, r *http.Request, userID int64) error {
	t := token(32)
	ua := r.UserAgent()
	if len(ua) > 300 {
		ua = ua[:300]
	}
	now := store.Now()
	if _, err := s.St.Exec("INSERT INTO sessions(token_hash,user_id,user_agent,created_at,last_seen,expires_at) VALUES(?,?,?,?,?,?)",
		hashToken(t), userID, ua, now, now, now+sessionDays*24*3600); err != nil {
		return err
	}
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: t, Path: "/", MaxAge: sessionDays * 24 * 3600,
		HttpOnly: true, Secure: isHTTPS(r), SameSite: http.SameSiteLaxMode})
	return nil
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request, u *User) (any, error) {
	http.SetCookie(w, &http.Cookie{Name: cookieName, Path: "/", MaxAge: -1, HttpOnly: true, Secure: isHTTPS(r), SameSite: http.SameSiteLaxMode})
	_, err := s.St.Exec("DELETE FROM sessions WHERE id=?", u.SessionID)
	return nil, err
}

var (
	errLogin   = &apiError{http.StatusUnauthorized, "Benutzername oder Passwort falsch"}
	errTooMany = &apiError{http.StatusTooManyRequests, "Zu viele Versuche. Bitte in 15 Minuten erneut versuchen."}
	errTicket  = &apiError{http.StatusUnauthorized, "Der Vorgang ist abgelaufen, bitte von vorn beginnen"}
)

func (s *Server) login(w http.ResponseWriter, r *http.Request, _ *User) (any, error) {
	in, err := body[struct{ Username, Password string }](r)
	if err != nil {
		return nil, err
	}
	ip := clientIP(r)
	if !s.limits.allow("ip:"+ip, 30) || !s.limits.allow("login:"+ip+":"+strings.ToLower(in.Username), 8) {
		return nil, errTooMany
	}
	var id int64
	var hash string
	var has2FA bool
	err = s.St.QueryRow("SELECT id,password_hash,totp_enabled FROM users WHERE username=? AND disabled=0", strings.TrimSpace(in.Username)).Scan(&id, &hash, &has2FA)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	if !checkPassword(hash, in.Password) {
		return nil, errLogin
	}
	if has2FA {
		return map[string]string{"ticket": s.tickets.put(ticket{kind: "totp", user: id}, 5*time.Minute)}, nil
	}
	s.limits.reset("login:" + ip + ":" + strings.ToLower(in.Username))
	return nil, s.startSession(w, r, id)
}

func (s *Server) loginTOTP(w http.ResponseWriter, r *http.Request, _ *User) (any, error) {
	in, err := body[struct{ Ticket, Code string }](r)
	if err != nil {
		return nil, err
	}
	t, found := s.tickets.get(in.Ticket, "totp")
	if !found {
		return nil, errTicket
	}
	if !s.limits.allow(fmt.Sprint("totp:", t.user), 10) {
		return nil, errTooMany
	}
	valid, err := s.checkSecondFactor(t.user, in.Code)
	if err != nil {
		return nil, err
	}
	if !valid {
		return nil, &apiError{http.StatusUnauthorized, "Der Code stimmt nicht"}
	}
	s.tickets.take(in.Ticket, "totp")
	s.limits.reset(fmt.Sprint("totp:", t.user))
	return nil, s.startSession(w, r, t.user)
}

// totpStep returns the time step a code belongs to, or 0.
func totpStep(secret, code string) int64 {
	now := time.Now()
	for _, d := range []int64{0, -1, 1} {
		t := now.Add(time.Duration(d) * 30 * time.Second)
		if c, err := totp.GenerateCode(secret, t); err == nil && subtle.ConstantTimeCompare([]byte(c), []byte(code)) == 1 {
			return t.Unix() / 30
		}
	}
	return 0
}

func (s *Server) checkSecondFactor(user int64, code string) (bool, error) {
	code = strings.ToLower(strings.NewReplacer(" ", "", "-", "").Replace(code))
	var sealed string
	if err := s.St.QueryRow("SELECT totp_secret FROM users WHERE id=? AND totp_enabled=1", user).Scan(&sealed); err != nil {
		return false, err
	}
	secret, err := s.St.Unseal(sealed)
	if err != nil {
		return false, err
	}
	var res sql.Result
	if step := totpStep(secret, code); step > 0 {
		// Each code works once.
		res, err = s.St.Exec("UPDATE users SET totp_last_step=? WHERE id=? AND totp_last_step<?", step, user, step)
	} else {
		res, err = s.St.Exec("DELETE FROM recovery_codes WHERE user_id=? AND code_hash=?", user, hashToken(code))
	}
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

func (s *Server) account(w http.ResponseWriter, r *http.Request, u *User) (any, error) {
	type sess struct {
		ID        int64  `json:"id"`
		UserAgent string `json:"user_agent"`
		LastSeen  int64  `json:"last_seen"`
		Current   bool   `json:"current"`
	}
	type key struct {
		ID       int64  `json:"id"`
		Name     string `json:"name"`
		Created  int64  `json:"created_at"`
		LastUsed int64  `json:"last_used"`
	}
	out := struct {
		TOTP     bool   `json:"totp"`
		Recovery int    `json:"recovery_codes"`
		Sessions []sess `json:"sessions"`
		Passkeys []key  `json:"passkeys"`
	}{Sessions: []sess{}, Passkeys: []key{}}
	if err := s.St.QueryRow("SELECT totp_enabled,(SELECT count(*) FROM recovery_codes WHERE user_id=users.id) FROM users WHERE id=?", u.ID).Scan(&out.TOTP, &out.Recovery); err != nil {
		return nil, err
	}
	rows, err := s.St.Query("SELECT id,user_agent,last_seen FROM sessions WHERE user_id=? AND expires_at>? ORDER BY last_seen DESC", u.ID, store.Now())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var x sess
		if err := rows.Scan(&x.ID, &x.UserAgent, &x.LastSeen); err != nil {
			return nil, err
		}
		x.Current = x.ID == u.SessionID
		out.Sessions = append(out.Sessions, x)
	}
	keys, err := s.St.Query("SELECT id,name,created_at,last_used FROM passkeys WHERE user_id=? ORDER BY id", u.ID)
	if err != nil {
		return nil, err
	}
	defer keys.Close()
	for keys.Next() {
		var x key
		if err := keys.Scan(&x.ID, &x.Name, &x.Created, &x.LastUsed); err != nil {
			return nil, err
		}
		out.Passkeys = append(out.Passkeys, x)
	}
	return out, nil
}

// confirm re-checks the password before security settings change.
func (s *Server) confirm(u *User, pw string) error {
	k := fmt.Sprint("confirm:", u.ID)
	if !s.limits.allow(k, 10) {
		return errTooMany
	}
	var hash string
	if err := s.St.QueryRow("SELECT password_hash FROM users WHERE id=?", u.ID).Scan(&hash); err != nil {
		return err
	}
	if !checkPassword(hash, pw) {
		return &apiError{http.StatusForbidden, "Das aktuelle Passwort stimmt nicht"}
	}
	s.limits.reset(k)
	return nil
}

func (s *Server) changePassword(w http.ResponseWriter, r *http.Request, u *User) (any, error) {
	in, err := body[struct{ Current, New string }](r)
	if err != nil {
		return nil, err
	}
	if err := s.confirm(u, in.Current); err != nil {
		return nil, err
	}
	if err := validPassword(in.New); err != nil {
		return nil, err
	}
	if _, err := s.St.Exec("UPDATE users SET password_hash=? WHERE id=?", hashPassword(in.New), u.ID); err != nil {
		return nil, err
	}
	_, err = s.St.Exec("DELETE FROM sessions WHERE user_id=? AND id<>?", u.ID, u.SessionID)
	return nil, err
}

func (s *Server) totpBegin(w http.ResponseWriter, r *http.Request, u *User) (any, error) {
	in, err := body[struct{ Password string }](r)
	if err != nil {
		return nil, err
	}
	if err := s.confirm(u, in.Password); err != nil {
		return nil, err
	}
	k, err := totp.Generate(totp.GenerateOpts{Issuer: "Coretube", AccountName: u.Name})
	if err != nil {
		return nil, err
	}
	img, err := k.Image(240, 240)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, err
	}
	res, err := s.St.Exec("UPDATE users SET totp_secret=? WHERE id=? AND totp_enabled=0", s.St.Seal(k.Secret()), u.ID)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, bad("2FA ist bereits aktiv")
	}
	return map[string]string{"secret": k.Secret(), "url": k.URL(), "qr": "data:image/png;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())}, nil
}

func (s *Server) totpEnable(w http.ResponseWriter, r *http.Request, u *User) (any, error) {
	in, err := body[struct{ Code string }](r)
	if err != nil {
		return nil, err
	}
	var sealed string
	if err := s.St.QueryRow("SELECT totp_secret FROM users WHERE id=? AND totp_enabled=0", u.ID).Scan(&sealed); err != nil {
		return nil, err
	}
	secret, err := s.St.Unseal(sealed)
	if err != nil {
		return nil, err
	}
	step := int64(0)
	if secret != "" {
		step = totpStep(secret, strings.ReplaceAll(in.Code, " ", ""))
	}
	if step == 0 {
		return nil, bad("Der Code stimmt nicht")
	}
	codes := make([]string, 8)
	err = s.St.Tx(func(tx *sql.Tx) error {
		if _, err := tx.Exec("UPDATE users SET totp_enabled=1,totp_last_step=? WHERE id=?", step, u.ID); err != nil {
			return err
		}
		if _, err := tx.Exec("DELETE FROM recovery_codes WHERE user_id=?", u.ID); err != nil {
			return err
		}
		for i := range codes {
			b := make([]byte, 6)
			rand.Read(b)
			c := hex.EncodeToString(b)
			codes[i] = c[:4] + "-" + c[4:8] + "-" + c[8:]
			if _, err := tx.Exec("INSERT INTO recovery_codes VALUES(?,?)", u.ID, hashToken(c)); err != nil {
				return err
			}
		}
		return nil
	})
	return map[string]any{"recovery_codes": codes}, err
}

func (s *Server) totpDisable(w http.ResponseWriter, r *http.Request, u *User) (any, error) {
	in, err := body[struct{ Password string }](r)
	if err != nil {
		return nil, err
	}
	if err := s.confirm(u, in.Password); err != nil {
		return nil, err
	}
	return nil, s.clearTOTP(u.ID)
}

func (s *Server) clearTOTP(user int64) error {
	return s.St.Tx(func(tx *sql.Tx) error {
		_, err := tx.Exec("UPDATE users SET totp_enabled=0,totp_secret='',totp_last_step=0 WHERE id=?", user)
		_, err2 := tx.Exec("DELETE FROM recovery_codes WHERE user_id=?", user)
		return errors.Join(err, err2)
	})
}

func (s *Server) sessionDelete(w http.ResponseWriter, r *http.Request, u *User) (any, error) {
	_, err := s.St.Exec("DELETE FROM sessions WHERE id=? AND user_id=?", pathID(r), u.ID)
	return nil, err
}

// --- Passkeys ---

type waUser struct {
	id    int64
	wid   []byte
	name  string
	creds []webauthn.Credential
}

func (u *waUser) WebAuthnID() []byte                         { return u.wid }
func (u *waUser) WebAuthnName() string                       { return u.name }
func (u *waUser) WebAuthnDisplayName() string                { return u.name }
func (u *waUser) WebAuthnCredentials() []webauthn.Credential { return u.creds }

func (s *Server) waUser(where string, arg any) (*waUser, error) {
	u := &waUser{}
	if err := s.St.QueryRow("SELECT id,webauthn_id,username FROM users WHERE disabled=0 AND "+where, arg).Scan(&u.id, &u.wid, &u.name); err != nil {
		return nil, err
	}
	rows, err := s.St.Query("SELECT data FROM passkeys WHERE user_id=?", u.id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var d string
		var c webauthn.Credential
		if err := rows.Scan(&d); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(d), &c); err != nil {
			return nil, err
		}
		u.creds = append(u.creds, c)
	}
	return u, rows.Err()
}

func (s *Server) webauthn(r *http.Request) (*webauthn.WebAuthn, error) {
	origin := s.PublicURL
	if origin == "" {
		origin = "http://" + r.Host
		if isHTTPS(r) {
			origin = "https://" + r.Host
		}
	}
	u, err := url.Parse(origin)
	if err != nil {
		return nil, err
	}
	return webauthn.New(&webauthn.Config{RPDisplayName: "Coretube", RPID: u.Hostname(), RPOrigins: []string{u.Scheme + "://" + u.Host}})
}

func (s *Server) passkeyBegin(w http.ResponseWriter, r *http.Request, u *User) (any, error) {
	in, err := body[struct{ Password string }](r)
	if err != nil {
		return nil, err
	}
	if err := s.confirm(u, in.Password); err != nil {
		return nil, err
	}
	wa, err := s.webauthn(r)
	if err != nil {
		return nil, err
	}
	wu, err := s.waUser("id=?", u.ID)
	if err != nil {
		return nil, err
	}
	opts, sess, err := wa.BeginRegistration(wu,
		webauthn.WithExclusions(webauthn.Credentials(wu.creds).CredentialDescriptors()),
		webauthn.WithAuthenticatorSelection(protocol.AuthenticatorSelection{
			ResidentKey: protocol.ResidentKeyRequirementRequired, UserVerification: protocol.VerificationRequired}))
	if err != nil {
		return nil, err
	}
	return map[string]any{"options": opts.Response, "ticket": s.tickets.put(ticket{kind: "passkey-add", user: u.ID, wa: sess}, 5*time.Minute)}, nil
}

func (s *Server) passkeyFinish(w http.ResponseWriter, r *http.Request, u *User) (any, error) {
	t, found := s.tickets.take(r.URL.Query().Get("ticket"), "passkey-add")
	if !found || t.user != u.ID {
		return nil, errTicket
	}
	wa, err := s.webauthn(r)
	if err != nil {
		return nil, err
	}
	wu, err := s.waUser("id=?", u.ID)
	if err != nil {
		return nil, err
	}
	c, err := wa.FinishRegistration(wu, *t.wa, r)
	if err != nil {
		log.Printf("passkey: %v", err)
		return nil, bad("Der Passkey konnte nicht angelegt werden")
	}
	name := strings.TrimSpace(r.URL.Query().Get("name"))
	if name == "" {
		name = "Passkey"
	}
	d, err := json.Marshal(c)
	if err != nil {
		return nil, err
	}
	_, err = s.St.Exec("INSERT INTO passkeys(user_id,name,cred_id,data,created_at) VALUES(?,?,?,?,?)", u.ID, name, c.ID, string(d), store.Now())
	return nil, err
}

func (s *Server) passkeyDelete(w http.ResponseWriter, r *http.Request, u *User) (any, error) {
	_, err := s.St.Exec("DELETE FROM passkeys WHERE id=? AND user_id=?", pathID(r), u.ID)
	return nil, err
}

func (s *Server) passkeyLoginBegin(w http.ResponseWriter, r *http.Request, _ *User) (any, error) {
	if !s.limits.allow("passkey:"+clientIP(r), 60) {
		return nil, errTooMany
	}
	wa, err := s.webauthn(r)
	if err != nil {
		return nil, err
	}
	opts, sess, err := wa.BeginDiscoverableLogin(webauthn.WithUserVerification(protocol.VerificationRequired))
	if err != nil {
		return nil, err
	}
	return map[string]any{"options": opts.Response, "ticket": s.tickets.put(ticket{kind: "passkey", wa: sess}, 5*time.Minute)}, nil
}

func (s *Server) passkeyLoginFinish(w http.ResponseWriter, r *http.Request, _ *User) (any, error) {
	t, found := s.tickets.take(r.URL.Query().Get("ticket"), "passkey")
	if !found {
		return nil, errTicket
	}
	wa, err := s.webauthn(r)
	if err != nil {
		return nil, err
	}
	var wu *waUser
	c, err := wa.FinishDiscoverableLogin(func(_, handle []byte) (webauthn.User, error) {
		var err error
		wu, err = s.waUser("webauthn_id=?", handle)
		return wu, err
	}, *t.wa, r)
	if err != nil {
		log.Printf("passkey login: %v", err)
		return nil, &apiError{http.StatusUnauthorized, "Der Passkey wurde nicht akzeptiert"}
	}
	d, err := json.Marshal(c)
	if err != nil {
		return nil, err
	}
	if _, err := s.St.Exec("UPDATE passkeys SET data=?,last_used=? WHERE cred_id=? AND user_id=?", string(d), store.Now(), c.ID, wu.id); err != nil {
		return nil, err
	}
	return nil, s.startSession(w, r, wu.id)
}

// --- Short-lived state, lost on restart by design ---

type ticket struct {
	kind    string
	user    int64
	wa      *webauthn.SessionData
	expires time.Time
}

type tickets struct {
	mu sync.Mutex
	m  map[string]ticket
}

func newTickets() *tickets { return &tickets{m: map[string]ticket{}} }

func (t *tickets) put(x ticket, ttl time.Duration) string {
	t.mu.Lock()
	defer t.mu.Unlock()
	for k, v := range t.m {
		if time.Now().After(v.expires) {
			delete(t.m, k)
		}
	}
	id := token(24)
	x.expires = time.Now().Add(ttl)
	t.m[id] = x
	return id
}

func (t *tickets) get(id, kind string) (ticket, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	x, found := t.m[id]
	return x, found && x.kind == kind && time.Now().Before(x.expires)
}

func (t *tickets) take(id, kind string) (ticket, bool) {
	x, found := t.get(id, kind)
	if found {
		t.mu.Lock()
		defer t.mu.Unlock()
		_, found = t.m[id] // may have been taken since
		delete(t.m, id)
	}
	return x, found
}

// limiter counts attempts per key in 15 minute windows.
type limiter struct {
	mu sync.Mutex
	m  map[string]*window
}

type window struct {
	n     int
	until time.Time
}

func newLimiter() *limiter { return &limiter{m: map[string]*window{}} }

func (l *limiter) allow(key string, limit int) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	if len(l.m) > 5000 {
		for k, w := range l.m {
			if now.After(w.until) {
				delete(l.m, k)
			}
		}
	}
	w := l.m[key]
	if w == nil || now.After(w.until) {
		w = &window{until: now.Add(15 * time.Minute)}
		l.m[key] = w
	}
	w.n++
	return w.n <= limit
}

func (l *limiter) reset(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.m, key)
}
