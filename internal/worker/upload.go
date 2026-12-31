package worker

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/eggtron/coretube/internal/platform"
	"github.com/eggtron/coretube/internal/store"
)

// Files added by hand arrive in chunks, because proxies cut off long requests
// and phones lose their connection. They wait in the temp folder until Import.

var (
	ErrUpload = errors.New("Der Upload ist nicht mehr vorhanden, bitte neu starten")
	ErrSpace  = errors.New("Zu wenig freier Speicherplatz auf dem Server.")
	uploadRe  = regexp.MustCompile(`^[0-9a-f]{32}\.[a-z0-9]{2,5}$`)
)

// space reports whether n more bytes fit on the data volume.
func (w *Worker) space(n int64) bool {
	var fs syscall.Statfs_t
	return syscall.Statfs(w.DataDir, &fs) != nil || int64(fs.Bavail)*int64(fs.Bsize)-n >= minFree
}

func (w *Worker) uploadDir() string { return filepath.Join(w.Pl.TmpDir, "uploads") }

func (w *Worker) uploadPath(userID int64, id string) (string, error) {
	if !uploadRe.MatchString(id) {
		return "", ErrUpload
	}
	return filepath.Join(w.uploadDir(), strconv.FormatInt(userID, 10)+"-"+id), nil
}

// NewUpload reserves a file for a user and returns its id.
func (w *Worker) NewUpload(userID int64, ext string, size int64) (string, error) {
	if !w.space(size) {
		return "", ErrSpace
	}
	b := make([]byte, 16)
	rand.Read(b)
	id := hex.EncodeToString(b) + ext
	p, err := w.uploadPath(userID, id)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(w.uploadDir(), 0o755); err != nil {
		return "", err
	}
	return id, os.WriteFile(p, nil, 0o600)
}

// WriteUpload stores a chunk. Sending the same chunk again is harmless.
func (w *Worker) WriteUpload(userID int64, id string, offset int64, r io.Reader) error {
	p, err := w.uploadPath(userID, id)
	if err != nil {
		return err
	}
	if !w.space(0) {
		return ErrSpace
	}
	f, err := os.OpenFile(p, os.O_WRONLY, 0)
	if err != nil {
		return ErrUpload
	}
	defer f.Close()
	if st, err := f.Stat(); err != nil || offset < 0 || offset > st.Size() {
		return ErrUpload
	}
	if _, err := f.Seek(offset, io.SeekStart); err != nil {
		return err
	}
	if _, err := io.Copy(f, r); err != nil {
		return err
	}
	return f.Close()
}

func (w *Worker) DropUpload(userID int64, id string) {
	if p, err := w.uploadPath(userID, id); err == nil {
		os.Remove(p)
	}
}

func (w *Worker) cleanUploads() {
	es, _ := os.ReadDir(w.uploadDir())
	for _, e := range es {
		if i, err := e.Info(); err == nil && time.Since(i.ModTime()) > 24*time.Hour {
			os.Remove(filepath.Join(w.uploadDir(), e.Name()))
		}
	}
}

type Upload struct {
	ID   string `json:"id"`
	Size int64  `json:"size"`
}

// Import turns finished uploads into one post of the subscription's creator.
// Repeating a call whose answer got lost returns the same post.
func (w *Worker) Import(ctx context.Context, s *store.Subscription, ups []Upload, title string, published int64) (int64, error) {
	w.importing.Lock() // one at a time: ffmpeg is hungry, and see above
	defer w.importing.Unlock()
	ext := "upload_" + strings.SplitN(ups[0].ID, ".", 2)[0]
	var id int64
	if w.St.QueryRow("SELECT id FROM media WHERE user_id=? AND platform=? AND ext_id=?", s.UserID, s.Platform, ext).Scan(&id) == nil {
		return id, nil
	}
	creator, err := w.creatorOf(s)
	if err != nil {
		return 0, err
	}
	res, paths, dir, err := w.take(ctx, s.UserID, ups)
	if err != nil {
		return 0, err
	}
	defer os.RemoveAll(dir)
	res.ExtID, res.Title, res.Description, res.PublishedAt, res.Creator = ext, platform.Short(title), title, published, creator
	id, err = w.save(ctx, &store.Job{UserID: s.UserID, SubscriptionID: &s.ID, Platform: s.Platform, Options: store.Options{Mode: "video"}}, res, dir)
	if err != nil {
		return 0, err
	}
	for _, p := range paths {
		os.Remove(p)
	}
	if s.CreatorID == nil && s.Kind == "profile" {
		_, err = w.St.Exec("UPDATE subscriptions SET creator_id=(SELECT creator_id FROM media WHERE id=?) WHERE id=? AND creator_id IS NULL", id, s.ID)
	}
	return id, err
}

// take checks finished uploads. The caller removes dir and, once the result is
// saved, the paths.
func (w *Worker) take(ctx context.Context, userID int64, ups []Upload) (res *platform.Result, paths []string, dir string, err error) {
	for _, u := range ups {
		p, err := w.uploadPath(userID, u.ID)
		if err != nil {
			return nil, nil, "", err
		}
		if st, err := os.Stat(p); err != nil || st.Size() != u.Size || u.Size == 0 {
			return nil, nil, "", ErrUpload
		}
		paths = append(paths, p)
	}
	if dir, err = os.MkdirTemp(w.Pl.TmpDir, "import-"); err != nil {
		return
	}
	if res, err = platform.Import(ctx, paths, dir); err != nil {
		os.RemoveAll(dir)
		for _, p := range paths {
			os.Remove(p)
		}
		err = &platform.Failure{Code: "file", Msg: err.Error()}
	}
	return
}

// Snapshot files an uploaded picture under the video it was taken from. Like
// Import, it can be repeated.
func (w *Worker) Snapshot(ctx context.Context, userID, video int64, up Upload, at float64) (int64, error) {
	w.importing.Lock()
	defer w.importing.Unlock()
	j := &store.Job{UserID: userID, Options: store.Options{Mode: "video"}}
	var title, url string
	var published int64
	var c store.Creator
	err := w.St.QueryRow(`SELECT m.platform,m.subscription_id,m.title,m.source_url,m.published_at,
		coalesce(c.key,''),coalesce(c.handle,''),coalesce(c.name,''),coalesce(c.url,'')
		FROM media m LEFT JOIN creators c ON c.id=m.creator_id WHERE m.id=? AND m.user_id=? AND m.snap_at IS NULL`, video, userID).
		Scan(&j.Platform, &j.SubscriptionID, &title, &url, &published, &c.Key, &c.Handle, &c.Name, &c.URL)
	if err != nil {
		return 0, err
	}
	ext := "snap_" + strings.SplitN(up.ID, ".", 2)[0]
	var id int64
	if w.St.QueryRow("SELECT id FROM media WHERE user_id=? AND platform=? AND ext_id=?", userID, j.Platform, ext).Scan(&id) == nil {
		return id, nil
	}
	res, paths, dir, err := w.take(ctx, userID, []Upload{up})
	if err != nil {
		return 0, err
	}
	defer os.RemoveAll(dir)
	if res.Files[0].Kind != "image" {
		return 0, &platform.Failure{Code: "file", Msg: "Ein Snapshot muss ein Bild sein"}
	}
	res.ExtID, res.Title, res.URL, res.PublishedAt, res.Creator, res.Parent, res.SnapAt = ext, title, url, published, c, video, at
	id, err = w.save(ctx, j, res, dir)
	if err == nil {
		os.Remove(paths[0])
	}
	return id, err
}

// creatorOf finds whom a subscription's posts belong to, also before its
// first successful check.
func (w *Worker) creatorOf(s *store.Subscription) (c store.Creator, err error) {
	if s.CreatorID != nil {
		err = w.St.QueryRow("SELECT key,handle,name,url FROM creators WHERE id=?", *s.CreatorID).Scan(&c.Key, &c.Handle, &c.Name, &c.URL)
		return
	}
	if s.Kind != "profile" {
		return store.Creator{Key: s.URL, Handle: s.Name, Name: s.Name, URL: s.URL}, nil
	}
	t, err := platform.Resolve(s.URL)
	if err != nil {
		return c, err
	}
	if s.Platform == platform.YouTube && !strings.HasPrefix(t.Handle, "UC") {
		// Its identity is the channel id, which only a check reveals.
		return c, &platform.Failure{Code: "file", Msg: "Dieses Abo wurde noch nicht erfolgreich geprüft. Bitte zuerst prüfen."}
	}
	return store.Creator{Key: t.Handle, Handle: t.Handle, Name: s.Name, URL: s.URL}, nil
}
