// Package store owns the SQLite database, app settings and secret encryption.
package store

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

type Store struct {
	*sql.DB
	aead cipher.AEAD
}

func Now() int64 { return time.Now().Unix() }

// Open opens the database in dataDir and applies pending migrations. An empty
// secret means: use (or create) the key file next to the database.
func Open(dataDir, secret string) (*Store, error) {
	key, err := loadKey(dataDir, secret)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	dsn := "file:" + filepath.Join(dataDir, "coretube.db") +
		"?_pragma=busy_timeout(10000)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)&_pragma=foreign_keys(1)&_txlock=immediate"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(8)
	s := &Store{DB: db, aead: aead}
	if err := s.migrate(); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) migrate() error {
	var v int
	if err := s.QueryRow("PRAGMA user_version").Scan(&v); err != nil {
		return err
	}
	if v > len(migrations) {
		return fmt.Errorf("database schema %d is newer than this app version (%d)", v, len(migrations))
	}
	for ; v < len(migrations); v++ {
		err := s.Tx(func(tx *sql.Tx) error {
			if _, err := tx.Exec(migrations[v]); err != nil {
				return err
			}
			_, err := tx.Exec(fmt.Sprintf("PRAGMA user_version=%d", v+1))
			return err
		})
		if err != nil {
			return fmt.Errorf("migration %d: %w", v+1, err)
		}
	}
	return nil
}

func (s *Store) Tx(fn func(*sql.Tx) error) error {
	tx, err := s.BeginTx(context.Background(), nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}

func loadKey(dataDir, secret string) ([]byte, error) {
	if secret != "" {
		k := sha256.Sum256([]byte(secret))
		return k[:], nil
	}
	path := filepath.Join(dataDir, "secret.key")
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		b = make([]byte, 32)
		rand.Read(b)
		return b, os.WriteFile(path, b, 0o600)
	}
	if err == nil && len(b) != 32 {
		err = fmt.Errorf("%s is damaged", path)
	}
	return b, err
}

// Seal encrypts a secret for storage. Empty stays empty.
func (s *Store) Seal(plain string) string {
	if plain == "" {
		return ""
	}
	nonce := make([]byte, s.aead.NonceSize())
	rand.Read(nonce)
	return base64.StdEncoding.EncodeToString(s.aead.Seal(nonce, nonce, []byte(plain), nil))
}

func (s *Store) Unseal(sealed string) (string, error) {
	if sealed == "" {
		return "", nil
	}
	b, err := base64.StdEncoding.DecodeString(sealed)
	n := s.aead.NonceSize()
	if err != nil || len(b) < n {
		return "", errors.New("damaged secret")
	}
	p, err := s.aead.Open(nil, b[:n], b[n:], nil)
	if err != nil {
		return "", errors.New("secret cannot be decrypted (was CORETUBE_SECRET changed?)")
	}
	return string(p), nil
}

// GetSetting decodes the JSON setting into v and leaves v alone if it is unset.
func (s *Store) GetSetting(key string, v any) error {
	var raw string
	err := s.QueryRow("SELECT value FROM settings WHERE key=?", key).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return json.Unmarshal([]byte(raw), v)
}

func (s *Store) SetSetting(key string, v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = s.Exec("INSERT INTO settings(key,value) VALUES(?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value", key, string(raw))
	return err
}

// General holds the admin-editable app settings.
type General struct {
	Concurrency      int    `json:"concurrency"`
	DefaultInterval  int    `json:"default_interval"`
	EngineAutoUpdate bool   `json:"engine_auto_update"`
	EngineChannel    string `json:"engine_channel"` // stable | nightly
}

func (s *Store) General() General {
	g := General{Concurrency: 2, DefaultInterval: 60, EngineAutoUpdate: true, EngineChannel: "stable"}
	s.GetSetting("general", &g)
	return g
}

// Options say how an item is downloaded; jobs and subscriptions share them.
type Options struct {
	Mode        string `json:"mode"`         // video | mute | audio
	Quality     string `json:"quality"`      // max | 2160 | 1440 | 1080 | 720 | 480
	Codec       string `json:"codec"`        // compat (H.264) | best
	AudioFormat string `json:"audio_format"` // mp3 | m4a | best
}

func oneOf(v *string, def string, allowed ...string) error {
	if *v == "" {
		*v = def
		return nil
	}
	for _, a := range allowed {
		if *v == a {
			return nil
		}
	}
	return fmt.Errorf("ungültiger Wert: %s", *v)
}

func (o *Options) Normalize() error {
	return errors.Join(
		oneOf(&o.Mode, "video", "video", "mute", "audio"),
		oneOf(&o.Quality, "1080", "max", "2160", "1440", "1080", "720", "480"),
		oneOf(&o.Codec, "compat", "compat", "best"),
		oneOf(&o.AudioFormat, "mp3", "mp3", "m4a", "best"),
	)
}

// BackfillAll as a subscription's Backfill loads everything there is.
const BackfillAll = -1

type Subscription struct {
	ID          int64    `json:"id"`
	UserID      int64    `json:"-"`
	CreatorID   *int64   `json:"creator_id"`
	Platform    string   `json:"platform"`
	Kind        string   `json:"kind"`
	URL         string   `json:"url"`
	Name        string   `json:"name"`
	Enabled     bool     `json:"enabled"`
	IntervalMin int      `json:"interval_min"`
	Tabs        []string `json:"tabs"`
	Options
	TitleRegex  string `json:"title_regex"`
	SkipMembers bool   `json:"skip_members"`
	Backfill    int    `json:"backfill"`
	Initialized bool   `json:"initialized"`
	CreatedAt   int64  `json:"created_at"`
	LastChecked int64  `json:"last_checked"`
	NextCheck   int64  `json:"next_check"`
	LastError   string `json:"last_error"`
	FailCount   int    `json:"fail_count"`
	// Filled by listings only.
	MediaCount int  `json:"media_count"`
	HasAvatar  bool `json:"has_avatar"`
	Held       int  `json:"held"` // downloads waiting for it to go on
	Checking   bool `json:"checking"`
}

const subCols = `s.id,s.user_id,s.creator_id,s.platform,s.kind,s.url,s.name,s.enabled,s.interval_min,s.tabs,
 s.mode,s.quality,s.codec,s.audio_format,s.title_regex,s.skip_members,s.backfill,s.initialized,s.created_at,
 s.last_checked,s.next_check,s.last_error,s.fail_count,
 (SELECT count(*) FROM media m WHERE m.subscription_id=s.id AND m.snap_at IS NULL),
 coalesce((SELECT avatar_at>0 FROM creators c WHERE c.id=s.creator_id),0),
 (SELECT count(*) FROM jobs j WHERE j.subscription_id=s.id AND j.status='held')`

// Subscriptions returns the rows matching a trusted WHERE clause over alias s.
func (s *Store) Subscriptions(where string, args ...any) ([]*Subscription, error) {
	rows, err := s.Query("SELECT "+subCols+" FROM subscriptions s WHERE "+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*Subscription{}
	for rows.Next() {
		var x Subscription
		var tabs string
		if err := rows.Scan(&x.ID, &x.UserID, &x.CreatorID, &x.Platform, &x.Kind, &x.URL, &x.Name, &x.Enabled, &x.IntervalMin, &tabs,
			&x.Mode, &x.Quality, &x.Codec, &x.AudioFormat, &x.TitleRegex, &x.SkipMembers, &x.Backfill, &x.Initialized, &x.CreatedAt,
			&x.LastChecked, &x.NextCheck, &x.LastError, &x.FailCount, &x.MediaCount, &x.HasAvatar, &x.Held); err != nil {
			return nil, err
		}
		x.Tabs = SplitList(tabs)
		out = append(out, &x)
	}
	return out, rows.Err()
}

func SplitList(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool { return r == ',' })
}

type Job struct {
	ID             int64  `json:"id"`
	UserID         int64  `json:"-"`
	SubscriptionID *int64 `json:"subscription_id"`
	Platform       string `json:"platform"`
	URL            string `json:"url"`
	Title          string `json:"title"`
	Options
	Status      string `json:"status"` // queued | running | done | failed | held
	Attempts    int    `json:"attempts"`
	NextAttempt int64  `json:"next_attempt"`
	Error       string `json:"error"`
	MediaID     *int64 `json:"media_id"`
	CreatedAt   int64  `json:"created_at"`
	FinishedAt  int64  `json:"finished_at"`
	// Live state, filled from the worker.
	Progress float64 `json:"progress"`
	Speed    string  `json:"speed"`
}

func (s *Store) Jobs(where string, args ...any) ([]*Job, error) {
	rows, err := s.Query(`SELECT id,user_id,subscription_id,platform,url,title,mode,quality,codec,audio_format,status,
		attempts,next_attempt,error,media_id,created_at,finished_at FROM jobs WHERE `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*Job{}
	for rows.Next() {
		var j Job
		if err := rows.Scan(&j.ID, &j.UserID, &j.SubscriptionID, &j.Platform, &j.URL, &j.Title, &j.Mode, &j.Quality, &j.Codec, &j.AudioFormat,
			&j.Status, &j.Attempts, &j.NextAttempt, &j.Error, &j.MediaID, &j.CreatedAt, &j.FinishedAt); err != nil {
			return nil, err
		}
		out = append(out, &j)
	}
	return out, rows.Err()
}

// AddJob queues a download unless the same one is already waiting or running.
func (s *Store) AddJob(j *Job) (id int64, added bool, err error) {
	err = s.Tx(func(tx *sql.Tx) error {
		e := tx.QueryRow("SELECT id FROM jobs WHERE user_id=? AND url=? AND mode=? AND status IN('queued','running')", j.UserID, j.URL, j.Mode).Scan(&id)
		if !errors.Is(e, sql.ErrNoRows) {
			return e
		}
		added = true
		return tx.QueryRow(`INSERT INTO jobs(user_id,subscription_id,platform,url,title,mode,quality,codec,audio_format,created_at)
			VALUES(?,?,?,?,?,?,?,?,?,?) RETURNING id`, j.UserID, j.SubscriptionID, j.Platform, j.URL, j.Title,
			j.Mode, j.Quality, j.Codec, j.AudioFormat, Now()).Scan(&id)
	})
	return
}

// Creator identifies who published something. Key is stable, the rest is for display.
type Creator struct{ Key, Handle, Name, URL string }

// UpsertCreator finds or creates a creator. Empty values never replace known ones.
func UpsertCreator(q interface {
	QueryRow(string, ...any) *sql.Row
}, userID int64, platform string, c Creator) (int64, error) {
	if c.Key == "" {
		c.Key = c.Handle
	}
	var id int64
	err := q.QueryRow(`INSERT INTO creators(user_id,platform,key,handle,name,url)
		VALUES(?1,?2,?3,coalesce(nullif(?4,''),?3),coalesce(nullif(?5,''),nullif(?4,''),?3),?6)
		ON CONFLICT(user_id,platform,key) DO UPDATE SET
		  handle=coalesce(nullif(?4,''),handle), name=coalesce(nullif(?5,''),name), url=coalesce(nullif(?6,''),url)
		RETURNING id`, userID, platform, c.Key, c.Handle, c.Name, c.URL).Scan(&id)
	return id, err
}
