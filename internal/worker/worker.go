// Package worker runs the download queue, the subscription scheduler and
// storage moves.
package worker

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"math/rand/v2"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/eggtron/coretube/internal/ai"
	"github.com/eggtron/coretube/internal/platform"
	"github.com/eggtron/coretube/internal/storage"
	"github.com/eggtron/coretube/internal/store"
)

const (
	scanFirst   = 60 // entries looked at when a subscription is new
	scanRegular = 30
	maxAttempts = 4
	minFree     = 500 << 20
)

type live struct {
	cancel   context.CancelFunc
	sub      int64 // subscription, or 0
	platform string
	progress float64
	speed    string
	removed  bool
}

type Worker struct {
	St      *store.Store
	Pl      *platform.Service
	Fs      *storage.Storage
	DataDir string

	ctx      context.Context
	wg       sync.WaitGroup
	mu       sync.Mutex
	running  map[int64]*live
	checking map[int64]bool
	notNow   map[string]time.Time // per platform: no new work before
	listLock map[string]*sync.Mutex
	move     MoveState

	importing sync.Mutex

	AI        *ai.Service
	enhMu     sync.Mutex
	enhancing map[int64]*Enhancing
	enhSlot   chan struct{}
	stills    map[int64]*still // guarded by enhMu
	lastStill int64
}

func New(st *store.Store, pl *platform.Service, fs *storage.Storage, ai *ai.Service, dataDir string) *Worker {
	w := &Worker{St: st, Pl: pl, Fs: fs, DataDir: dataDir,
		running: map[int64]*live{}, checking: map[int64]bool{}, notNow: map[string]time.Time{}, listLock: map[string]*sync.Mutex{},
		AI: ai, enhancing: map[int64]*Enhancing{}, enhSlot: make(chan struct{}, 1),
		stills: map[int64]*still{}, lastStill: time.Now().Unix()}
	for _, d := range platform.Defaults {
		w.listLock[d.ID] = &sync.Mutex{}
	}
	return w
}

func (w *Worker) ThumbPath(id int64) string {
	return filepath.Join(w.DataDir, "thumbs", fmt.Sprintf("%d.jpg", id))
}
func (w *Worker) AvatarPath(id int64) string {
	return filepath.Join(w.DataDir, "avatars", fmt.Sprintf("%d.jpg", id))
}

func (w *Worker) Start(ctx context.Context) error {
	w.ctx = ctx
	for _, d := range []string{"thumbs", "avatars"} {
		if err := os.MkdirAll(filepath.Join(w.DataDir, d), 0o755); err != nil {
			return err
		}
	}
	// Whatever ran when the app stopped starts over.
	if _, err := w.St.Exec("UPDATE jobs SET status='queued' WHERE status='running'"); err != nil {
		return err
	}
	w.loop(time.Second, w.dispatch)
	w.loop(15*time.Second, w.schedule)
	w.loop(6*time.Hour, func() {
		w.St.Exec("DELETE FROM jobs WHERE status='done' AND finished_at<?", store.Now()-14*24*3600)
		w.St.Exec("DELETE FROM sessions WHERE expires_at<?", store.Now())
		w.cleanUploads()
	})
	return nil
}

// Wait blocks until running work has stopped after its context ended.
func (w *Worker) Wait() { w.wg.Wait() }

func (w *Worker) loop(every time.Duration, fn func()) {
	w.wg.Add(1)
	go func() {
		defer w.wg.Done()
		t := time.NewTicker(every)
		defer t.Stop()
		for {
			fn()
			select {
			case <-w.ctx.Done():
				return
			case <-t.C:
			}
		}
	}()
}

func (w *Worker) dispatch() {
	// A few per platform, so a long queue on one never starves the others.
	jobs, err := w.St.Jobs(`id IN (SELECT id FROM (
		SELECT id,row_number() OVER (PARTITION BY platform ORDER BY subscription_id IS NOT NULL,priority DESC,id) n
		FROM jobs WHERE status='queued' AND next_attempt<=?) WHERE n<=10)
		ORDER BY subscription_id IS NOT NULL,priority DESC,id`, store.Now())
	if err != nil {
		log.Printf("queue: %v", err)
		return
	}
	limit := w.St.General().Concurrency
	for _, j := range jobs {
		w.mu.Lock()
		same := 0
		for _, l := range w.running {
			if l.platform == j.Platform {
				same++
			}
		}
		full := len(w.running) >= limit
		blocked := time.Now().Before(w.notNow[j.Platform]) || same >= max(1, w.Pl.Config(j.Platform).Parallel)
		_, dup := w.running[j.ID]
		if full || blocked || dup || w.ctx.Err() != nil {
			w.mu.Unlock()
			if full {
				return
			}
			continue
		}
		ctx, cancel := context.WithTimeout(w.ctx, 3*time.Hour)
		l := &live{cancel: cancel, platform: j.Platform}
		if j.SubscriptionID != nil {
			l.sub = *j.SubscriptionID
		}
		w.running[j.ID] = l
		w.pause(j.Platform, w.Pl.Config(j.Platform).Pause)
		w.mu.Unlock()
		r, err := w.St.Exec("UPDATE jobs SET status='running',attempts=attempts+1,error='' WHERE id=? AND status='queued'", j.ID)
		var n int64
		if err != nil {
			log.Printf("queue: %v", err)
		} else {
			n, _ = r.RowsAffected()
		}
		if n == 0 { // removed or held since it was listed
			cancel()
			w.mu.Lock()
			delete(w.running, j.ID)
			w.mu.Unlock()
			continue
		}
		j.Attempts++
		w.wg.Add(1)
		go func() {
			defer w.wg.Done()
			defer cancel()
			mediaID, err := w.download(ctx, j, l)
			w.finish(j, l, mediaID, err)
		}()
	}
}

// pause delays the next start on a platform by a jittered number of seconds.
// The caller holds w.mu.
func (w *Worker) pause(p string, sec int) {
	d := time.Duration(float64(sec) * (0.7 + 0.6*rand.Float64()) * float64(time.Second))
	if t := time.Now().Add(d); t.After(w.notNow[p]) {
		w.notNow[p] = t
	}
}

// Paused tells until when a platform gets a longer break, because it asked for
// less, or 0. The few seconds between downloads do not count.
func (w *Worker) Paused(p string) int64 {
	w.mu.Lock()
	defer w.mu.Unlock()
	if t := w.notNow[p]; time.Until(t) > 90*time.Second {
		return t.Unix()
	}
	return 0
}

func (w *Worker) finish(j *store.Job, l *live, mediaID int64, err error) {
	w.mu.Lock()
	delete(w.running, j.ID)
	removed := l.removed
	w.pause(j.Platform, w.Pl.Config(j.Platform).Pause)
	w.mu.Unlock()
	if removed && err != nil {
		return
	}
	switch {
	case err == nil:
		_, err = w.St.Exec("UPDATE jobs SET status='done',media_id=?,finished_at=?,error='' WHERE id=?", mediaID, store.Now(), j.ID)
	case w.ctx.Err() != nil:
		// Shutting down: Start puts the job back in the queue.
		return
	default:
		err = platform.Classify(err)
		var f *platform.Failure
		retry := j.Attempts < maxAttempts
		wait := int64(60) << (2 * j.Attempts) // 4, 16, 64 minutes
		if errors.As(err, &f) {
			retry = retry && !f.Permanent()
			if f.Code == "live" {
				retry, wait = j.Attempts < 48, 3600
			}
			if f.Throttled() {
				w.mu.Lock()
				w.pause(j.Platform, 900)
				w.mu.Unlock()
			}
		}
		log.Printf("job %d (%s) failed, retry %t", j.ID, j.URL, retry)
		if retry {
			_, err = w.St.Exec("UPDATE jobs SET status='queued',next_attempt=?,error=? WHERE id=? AND status='running'", store.Now()+wait, err.Error(), j.ID)
		} else {
			_, err = w.St.Exec("UPDATE jobs SET status='failed',finished_at=?,error=? WHERE id=? AND status='running'", store.Now(), err.Error(), j.ID)
		}
	}
	if err != nil {
		log.Printf("job %d: %v", j.ID, err)
	}
}

// Live adds progress to running jobs.
func (w *Worker) Live(jobs []*store.Job) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, j := range jobs {
		if l := w.running[j.ID]; l != nil {
			j.Progress, j.Speed = l.progress, l.speed
		}
	}
}

// Hold stops a subscription: its downloads leave the queue, running ones are
// cancelled. Resume brings them back.
func (w *Worker) Hold(sub int64) error {
	err := w.St.Tx(func(tx *sql.Tx) error {
		_, e1 := tx.Exec("UPDATE subscriptions SET enabled=0 WHERE id=?", sub)
		_, e2 := tx.Exec("UPDATE jobs SET status='held' WHERE subscription_id=? AND status IN('queued','running')", sub)
		return errors.Join(e1, e2)
	})
	if err != nil {
		return err
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, l := range w.running {
		if l.sub == sub {
			l.removed = true
			l.cancel()
		}
	}
	return nil
}

func (w *Worker) Resume(sub int64) error {
	return w.St.Tx(func(tx *sql.Tx) error {
		_, e1 := tx.Exec("UPDATE subscriptions SET enabled=1 WHERE id=?", sub)
		_, e2 := tx.Exec("UPDATE jobs SET status='queued',attempts=0,next_attempt=0,error='' WHERE subscription_id=? AND status='held'", sub)
		return errors.Join(e1, e2)
	})
}

// Remove cancels a job if it runs and deletes it.
func (w *Worker) Remove(userID, id int64) error {
	r, err := w.St.Exec("DELETE FROM jobs WHERE id=? AND user_id=?", id, userID)
	if err != nil {
		return err
	}
	if n, _ := r.RowsAffected(); n > 0 {
		w.mu.Lock()
		if l := w.running[id]; l != nil {
			l.removed = true
			l.cancel()
		}
		w.mu.Unlock()
	}
	return nil
}

func (w *Worker) download(ctx context.Context, j *store.Job, l *live) (int64, error) {
	if !w.space(0) {
		return 0, &platform.Failure{Code: "space", Msg: ErrSpace.Error()}
	}
	if j.Platform == platform.Other {
		if err := platform.CheckPublic(ctx, j.URL); err != nil {
			return 0, &platform.Failure{Code: "gone", Msg: err.Error()}
		}
	}
	dir := filepath.Join(w.Pl.TmpDir, fmt.Sprintf("job-%d", j.ID))
	os.RemoveAll(dir)
	defer os.RemoveAll(dir)
	res, err := w.Pl.Download(ctx, j.Platform, j.URL, j.Options, dir, func(p float64, s string) {
		w.mu.Lock()
		l.progress, l.speed = p, s
		w.mu.Unlock()
	})
	if err != nil {
		return 0, err
	}
	return w.save(ctx, j, res, dir)
}

// save moves a result into the storage and the library. dir is for scratch files.
func (w *Worker) save(ctx context.Context, j *store.Job, res *platform.Result, dir string) (int64, error) {
	thumb := filepath.Join(dir, "thumb.jpg")
	hasThumb := platform.Thumbnail(ctx, res, thumb) == nil

	if res.Creator.Key == "" {
		res.Creator.Key = "unbekannt"
	}
	folder := res.Creator.Handle
	if folder == "" {
		folder = res.Creator.Key
	}
	kind, size, dur := "audio", int64(0), 0.0
	var lead *platform.File
	pics := 0
	for i := range res.Files {
		f := &res.Files[i]
		size += f.Size
		dur = max(dur, f.Duration)
		if f.Kind == "audio" {
			continue
		}
		pics++
		if lead == nil {
			lead, kind = f, f.Kind
		}
	}
	if pics > 1 {
		kind = "gallery"
	}
	if lead == nil {
		lead = &platform.File{}
	}

	// Store the files first; the rows follow in one transaction.
	type stored struct {
		platform.File
		target, key string
	}
	var files []stored
	undo := func() {
		for _, f := range files {
			w.Fs.Delete(context.WithoutCancel(ctx), f.target, f.key)
		}
	}
	for i, f := range res.Files {
		key := path.Join(fmt.Sprint(j.UserID), j.Platform, platform.Safe(folder),
			fmt.Sprintf("%s-%d-%d%s", platform.Safe(res.ExtID), j.ID, i, strings.ToLower(filepath.Ext(f.Path))))
		target := w.Fs.Target()
		k, err := w.Fs.Put(ctx, target, key, f.Path, f.Mime)
		if err != nil && target == storage.S3 && ctx.Err() == nil {
			log.Printf("job %d: S3 upload failed, keeping the file locally: %v", j.ID, err)
			target = storage.Local
			k, err = w.Fs.Put(ctx, target, key, f.Path, f.Mime)
		}
		if err != nil {
			undo()
			return 0, fmt.Errorf("Speichern fehlgeschlagen: %w", err)
		}
		files = append(files, stored{f, target, k})
	}
	published := res.PublishedAt
	if published == 0 {
		published = store.Now()
	}
	var parent, snapAt any
	if res.Parent != 0 {
		parent, snapAt = res.Parent, res.SnapAt
	}
	var id int64
	var old []stored
	err := w.St.Tx(func(tx *sql.Tx) error {
		old = nil
		creator, err := store.UpsertCreator(tx, j.UserID, j.Platform, res.Creator)
		if err != nil {
			return err
		}
		fresh := func(table string) (n int64, err error) { // never used before
			err = tx.QueryRow("UPDATE last_ids SET id=id+1 WHERE name=? RETURNING id", table).Scan(&n)
			return
		}
		if id, err = fresh("media"); err != nil {
			return err
		}
		err = tx.QueryRow(`INSERT INTO media(id,user_id,creator_id,subscription_id,platform,ext_id,mode,kind,title,description,source_url,
			duration,width,height,size,has_thumb,published_at,downloaded_at,parent_id,snap_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
			ON CONFLICT(user_id,platform,ext_id,mode) DO UPDATE SET kind=excluded.kind,title=excluded.title,description=excluded.description,
			duration=excluded.duration,width=excluded.width,height=excluded.height,size=excluded.size,has_thumb=excluded.has_thumb,
			subscription_id=coalesce(subscription_id,excluded.subscription_id)
			RETURNING id`, id, j.UserID, creator, j.SubscriptionID, j.Platform, res.ExtID, j.Mode, kind, res.Title, res.Description, res.URL,
			dur, lead.Width, lead.Height, size, hasThumb, published, store.Now(), parent, snapAt).Scan(&id)
		if err != nil {
			return err
		}
		rows, err := tx.Query("SELECT storage,key FROM media_files WHERE media_id=?", id)
		if err != nil {
			return err
		}
		for rows.Next() {
			var o stored
			if err := rows.Scan(&o.target, &o.key); err != nil {
				rows.Close()
				return err
			}
			old = append(old, o)
		}
		rows.Close()
		if _, err := tx.Exec("DELETE FROM media_files WHERE media_id=?", id); err != nil {
			return err
		}
		for i, f := range files {
			fid, err := fresh("media_files")
			if err != nil {
				return err
			}
			if _, err := tx.Exec("INSERT INTO media_files(id,media_id,idx,kind,storage,key,mime,size,width,height) VALUES(?,?,?,?,?,?,?,?,?,?)",
				fid, id, i, f.Kind, f.target, f.key, f.Mime, f.Size, f.Width, f.Height); err != nil {
				return err
			}
		}
		// Loaded again on purpose, so it is wanted after all.
		if _, err := tx.Exec("DELETE FROM deleted WHERE user_id=? AND platform=? AND ext_id=?", j.UserID, j.Platform, res.ExtID); err != nil {
			return err
		}
		_, err = tx.Exec("UPDATE jobs SET title=? WHERE id=?", res.Title, j.ID)
		return err
	})
	if err != nil {
		undo()
		return 0, err
	}
	for _, o := range old {
		w.Fs.Delete(context.WithoutCancel(ctx), o.target, o.key)
	}
	if hasThumb {
		if err := os.Rename(thumb, w.ThumbPath(id)); err != nil {
			log.Printf("thumb %d: %v", id, err)
		}
	}
	return id, nil
}

// DeleteMedia removes items including their files. With remember set,
// subscriptions will not load them again.
func (w *Worker) DeleteMedia(ctx context.Context, userID int64, ids []int64, remember bool) error {
	for _, id := range ids {
		rows, err := w.St.Query("SELECT f.storage,f.key FROM media_files f JOIN media m ON m.id=f.media_id WHERE m.id=? AND m.user_id=?", id, userID)
		if err != nil {
			return err
		}
		var files [][2]string
		for rows.Next() {
			var f [2]string
			if err := rows.Scan(&f[0], &f[1]); err != nil {
				rows.Close()
				return err
			}
			files = append(files, f)
		}
		rows.Close()
		for _, f := range files {
			if err := w.Fs.Delete(ctx, f[0], f[1]); err != nil {
				return fmt.Errorf("Datei konnte nicht gelöscht werden: %w", err)
			}
		}
		if remember {
			if _, err := w.St.Exec("INSERT OR IGNORE INTO deleted SELECT user_id,platform,ext_id FROM media WHERE id=? AND user_id=? AND snap_at IS NULL", id, userID); err != nil {
				return err
			}
		}
		r, err := w.St.Exec("DELETE FROM media WHERE id=? AND user_id=?", id, userID)
		if err != nil {
			return err
		}
		if n, _ := r.RowsAffected(); n > 0 {
			os.Remove(w.ThumbPath(id))
		}
	}
	return nil
}

func (w *Worker) schedule() {
	subs, err := w.St.Subscriptions("s.enabled=1 AND s.next_check<=? AND s.user_id IN (SELECT id FROM users WHERE disabled=0) ORDER BY s.next_check", store.Now())
	if err != nil {
		log.Printf("scheduler: %v", err)
		return
	}
	for _, s := range subs {
		w.mu.Lock()
		wait := time.Now().Before(w.notNow[s.Platform].Add(-time.Minute)) // rate limited, not merely pacing
		w.mu.Unlock()
		if !wait {
			w.Check(s.ID)
		}
	}
}

func (w *Worker) Checking(id int64) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.checking[id]
}

// Check looks for new posts of a subscription in the background.
func (w *Worker) Check(id int64) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.checking[id] || w.ctx.Err() != nil {
		return
	}
	w.checking[id] = true
	w.wg.Add(1)
	go func() {
		defer w.wg.Done()
		defer func() {
			w.mu.Lock()
			delete(w.checking, id)
			w.mu.Unlock()
		}()
		if err := w.check(id); err != nil {
			log.Printf("subscription %d: %v", id, err)
		}
	}()
}

func (w *Worker) check(id int64) error {
	subs, err := w.St.Subscriptions("s.id=?", id)
	if err != nil || len(subs) == 0 {
		return err
	}
	platformID := subs[0].Platform
	lock := w.listLock[platformID]
	lock.Lock() // one profile per platform at a time
	defer lock.Unlock()
	if w.ctx.Err() != nil {
		return nil
	}
	// It may have been edited or deleted while waiting.
	if subs, err = w.St.Subscriptions("s.id=?", id); err != nil || len(subs) == 0 {
		return err
	}
	s := subs[0]
	limit := scanRegular
	if !s.Initialized {
		limit = max(scanFirst, s.Backfill)
		if s.Backfill == store.BackfillAll {
			limit = 0
		}
	}
	list := &platform.Listing{}
	if limit == 0 {
		// Reading a whole profile takes minutes, so start with the newest posts.
		if list, err = w.Pl.List(w.ctx, s.Platform, s.Kind, s.URL, s.Tabs, scanRegular); err == nil {
			if _, err = w.enqueue(s, list, true); err != nil {
				return err
			}
			w.refreshCreator(s, list)
		}
	}
	if err == nil {
		list, err = w.Pl.List(w.ctx, s.Platform, s.Kind, s.URL, s.Tabs, limit)
	}
	if w.ctx.Err() != nil {
		return nil
	}
	if err != nil {
		var f *platform.Failure
		if errors.As(err, &f) && f.Throttled() {
			w.mu.Lock()
			w.pause(s.Platform, 900)
			w.mu.Unlock()
		}
		// Back off on repeated failures, at most a day.
		next := min(int64(s.IntervalMin)*60<<min(s.FailCount, 6), max(24*3600, int64(s.IntervalMin)*60))
		_, e := w.St.Exec("UPDATE subscriptions SET last_checked=?,next_check=?,last_error=?,fail_count=fail_count+1 WHERE id=?",
			store.Now(), store.Now()+next, err.Error(), id)
		return errors.Join(err, e)
	}
	added, err := w.enqueue(s, list, false)
	if err != nil {
		return err
	}
	if added > 0 {
		log.Printf("subscription %d (%s): %d new", s.ID, s.Name, added)
	}
	w.refreshCreator(s, list)
	return nil
}

// enqueue queues what is new. A partial list leaves the first check open.
func (w *Worker) enqueue(s *store.Subscription, list *platform.Listing, partial bool) (added int, err error) {
	var title *regexp.Regexp
	if s.TitleRegex != "" {
		if title, err = regexp.Compile(s.TitleRegex); err != nil {
			return 0, err
		}
	}
	err = w.St.Tx(func(tx *sql.Tx) error {
		added = 0
		status := "queued"
		var on bool
		if err := tx.QueryRow("SELECT enabled FROM subscriptions WHERE id=?", s.ID).Scan(&on); err != nil {
			return err
		}
		if !on { // stopped while its posts were being listed
			status = "held"
		}
		for _, tab := range list.Tabs {
			for n, e := range tab {
				if e.Upcoming {
					continue // becomes a normal new entry once it is over
				}
				r, err := tx.Exec("INSERT OR IGNORE INTO seen(subscription_id,ext_id) VALUES(?,?)", s.ID, e.ID)
				if err != nil {
					return err
				}
				if c, _ := r.RowsAffected(); c == 0 {
					continue
				}
				if !s.Initialized && s.Backfill != store.BackfillAll && n >= s.Backfill {
					continue
				}
				// Old posts slide into view when newer ones are deleted or pinned.
				if s.Initialized && e.PublishedAt > 0 && e.PublishedAt < s.CreatedAt-3*24*3600 {
					continue
				}
				if (s.SkipMembers && e.Members) || (title != nil && !title.MatchString(e.Title)) {
					continue
				}
				r, err = tx.Exec(`INSERT INTO jobs(user_id,subscription_id,platform,url,title,mode,quality,codec,audio_format,created_at,priority,status)
					SELECT ?1,?2,?3,?4,?5,?6,?7,?8,?9,?10,?12,?13
					WHERE NOT EXISTS(SELECT 1 FROM media WHERE user_id=?1 AND platform=?3 AND ext_id=?11 AND mode=?6)
					  AND NOT EXISTS(SELECT 1 FROM deleted WHERE user_id=?1 AND platform=?3 AND ext_id=?11)
					  AND NOT EXISTS(SELECT 1 FROM jobs WHERE user_id=?1 AND url=?4 AND mode=?6 AND status IN('queued','running'))`,
					s.UserID, s.ID, s.Platform, e.URL, e.Title, s.Mode, s.Quality, s.Codec, s.AudioFormat, store.Now(), e.ID, s.Initialized, status)
				if err != nil {
					return err
				}
				c, _ := r.RowsAffected()
				added += int(c)
			}
		}
		if partial {
			return nil
		}
		// A little jitter keeps subscriptions from checking in lockstep.
		next := int64(float64(s.IntervalMin*60) * (0.95 + 0.1*rand.Float64()))
		_, err := tx.Exec("UPDATE subscriptions SET initialized=1,last_checked=?,next_check=?,last_error='',fail_count=0 WHERE id=?",
			store.Now(), store.Now()+next, s.ID)
		return err
	})
	return
}

// refreshCreator links the subscription to its creator and renews the avatar weekly.
func (w *Worker) refreshCreator(s *store.Subscription, l *platform.Listing) {
	if !s.Initialized {
		// Until now it carried the handle from the link.
		name := l.Title
		if s.Kind == "profile" {
			name = l.Creator.Name
		}
		if name != "" {
			w.St.Exec("UPDATE subscriptions SET name=? WHERE id=? AND name=? AND (name='Playlist' OR url LIKE '%/'||name OR url LIKE '%@'||name OR url LIKE '%/'||name||'/')", name, s.ID, s.Name)
		}
	}
	if s.Kind != "profile" || l.Creator.Key == "" {
		return
	}
	l.Creator.URL = s.URL
	id, err := store.UpsertCreator(w.St, s.UserID, s.Platform, l.Creator)
	if err != nil {
		log.Printf("creator: %v", err)
		return
	}
	w.St.Exec("UPDATE subscriptions SET creator_id=? WHERE id=?", id, s.ID)
	var at int64
	w.St.QueryRow("SELECT avatar_at FROM creators WHERE id=?", id).Scan(&at)
	if store.Now()-at < 7*24*3600 {
		return
	}
	tmp := filepath.Join(w.Pl.TmpDir, fmt.Sprintf("avatar-%d", id))
	defer os.Remove(tmp)
	if l.AvatarURL != "" {
		err = fetch(w.ctx, l.AvatarURL, tmp)
	} else {
		err = w.Pl.Avatar(w.ctx, s.Platform, l.Creator.Handle, tmp)
	}
	if err == nil {
		err = platform.Thumbnail(w.ctx, &platform.Result{Files: []platform.File{{Path: tmp, Kind: "image"}}}, w.AvatarPath(id))
	}
	if err != nil {
		log.Printf("avatar %s: %v", l.Creator.Handle, err)
		return
	}
	w.St.Exec("UPDATE creators SET avatar_at=? WHERE id=?", store.Now(), id)
}

func fetch(ctx context.Context, url, dst string) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return err
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return errors.New(res.Status)
	}
	f, err := os.Create(dst)
	if err != nil {
		return err
	}
	_, err = f.ReadFrom(http.MaxBytesReader(nil, res.Body, 10<<20))
	return errors.Join(err, f.Close())
}

// MoveState describes a storage move for the admin page.
type MoveState struct {
	Running bool   `json:"running"`
	To      string `json:"to"`
	Done    int    `json:"done"`
	Total   int    `json:"total"`
	Failed  int    `json:"failed"`
	Error   string `json:"error"`
	cancel  context.CancelFunc
}

func (w *Worker) MoveState() MoveState {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.move
}

func (w *Worker) StopMove() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.move.cancel != nil {
		w.move.cancel()
	}
}

// Move copies all files to the target storage, then removes the originals.
func (w *Worker) Move(to string) error {
	if to != storage.Local && to != storage.S3 {
		return errors.New("unbekannter Speicher")
	}
	var total int
	if err := w.St.QueryRow("SELECT count(*) FROM media_files WHERE storage<>?", to).Scan(&total); err != nil {
		return err
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.move.Running {
		return errors.New("Es läuft bereits eine Übertragung")
	}
	ctx, cancel := context.WithCancel(w.ctx)
	w.move = MoveState{Running: true, To: to, Total: total, cancel: cancel}
	w.wg.Add(1)
	go func() {
		defer w.wg.Done()
		defer cancel()
		var last int64
		for ctx.Err() == nil {
			var id int64
			var from, key, mime string
			err := w.St.QueryRow("SELECT id,storage,key,mime FROM media_files WHERE storage<>? AND id>? ORDER BY id LIMIT 1", to, last).Scan(&id, &from, &key, &mime)
			if err != nil {
				break
			}
			last = id
			err = w.moveFile(ctx, id, from, to, key, mime)
			if ctx.Err() != nil {
				break
			}
			w.mu.Lock()
			if err != nil {
				w.move.Failed++
				w.move.Error = err.Error()
			} else {
				w.move.Done++
			}
			w.mu.Unlock()
		}
		w.mu.Lock()
		w.move.Running = false
		w.mu.Unlock()
	}()
	return nil
}

func (w *Worker) moveFile(ctx context.Context, id int64, from, to, key, mime string) error {
	tmp := filepath.Join(w.Pl.TmpDir, fmt.Sprintf("move-%d", id))
	defer os.Remove(tmp)
	if err := w.Fs.Fetch(ctx, from, key, tmp); err != nil {
		return err
	}
	logical := key
	if from == storage.S3 {
		logical = strings.TrimPrefix(strings.TrimPrefix(key, w.Fs.Config().Prefix), "/")
	}
	k, err := w.Fs.Put(ctx, to, logical, tmp, mime)
	if err != nil {
		return err
	}
	r, err := w.St.Exec("UPDATE media_files SET storage=?,key=? WHERE id=? AND storage=? AND key=?", to, k, id, from, key)
	if err != nil {
		w.Fs.Delete(context.WithoutCancel(ctx), to, k)
		return err
	}
	if n, _ := r.RowsAffected(); n == 0 { // deleted or replaced meanwhile
		return w.Fs.Delete(context.WithoutCancel(ctx), to, k)
	}
	return w.Fs.Delete(context.WithoutCancel(ctx), from, key)
}
