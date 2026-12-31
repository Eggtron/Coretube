package worker

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"image/jpeg"
	"log"
	"os"
	"path"
	"path/filepath"

	"github.com/eggtron/coretube/internal/ai"
	"github.com/eggtron/coretube/internal/storage"
)

// Enhancing is the state of a picture the AI is asked to sharpen. It lives in
// memory: after a restart the picture is simply as it was.
type Enhancing struct {
	State   string     `json:"state"` // wait, load (the network), work, done or failed
	Done    float64    `json:"done"`
	Faces   int        `json:"faces"` // found
	Options ai.Options `json:"options"`
	Error   string     `json:"error"`

	cancel context.CancelFunc
}

// Enhance starts sharpening a user's snapshot. One runs at a time.
func (w *Worker) Enhance(userID, id int64, o ai.Options) error {
	var target, key, platformName, ext string
	err := w.St.QueryRow(`SELECT f.storage,f.key,m.platform,m.ext_id FROM media m JOIN media_files f ON f.media_id=m.id
		WHERE m.id=? AND m.user_id=? AND m.snap_at IS NOT NULL AND f.ai=0`, id, userID).Scan(&target, &key, &platformName, &ext)
	if err != nil {
		return err
	}
	w.enhMu.Lock()
	defer w.enhMu.Unlock()
	if e := w.enhancing[id]; e != nil && e.cancel != nil {
		return nil // already at it
	}
	e := &Enhancing{Options: o}
	w.enhancing[id] = e
	w.sharpen(e, func(ctx context.Context, src string) error {
		err := w.Fs.Fetch(ctx, target, key, src)
		if err != nil {
			log.Printf("ai: media %d: %v", id, err)
			err = errors.New("Das Bild konnte nicht gelesen werden")
		}
		return err
	}, func(ctx context.Context, out string) error {
		return w.saveEnhanced(ctx, userID, id, platformName, ext, out)
	}, func() { delete(w.enhancing, id) })
	return nil
}

// sharpen runs the AI in the background, when it is its turn: load provides
// the picture, keep takes the result, dropped follows a cancellation. The
// caller holds w.enhMu, as dropped does.
func (w *Worker) sharpen(e *Enhancing, load, keep func(ctx context.Context, file string) error, dropped func()) {
	ctx, cancel := context.WithCancel(w.ctx)
	e.State, e.cancel = "wait", cancel
	set := func(fn func()) {
		w.enhMu.Lock()
		fn()
		w.enhMu.Unlock()
	}
	w.wg.Add(1)
	go func() {
		defer w.wg.Done()
		defer cancel()
		found, err := func() (int, error) {
			select {
			case w.enhSlot <- struct{}{}:
				defer func() { <-w.enhSlot }()
			case <-ctx.Done():
				return 0, ctx.Err()
			}
			if !w.space(64 << 20) {
				return 0, ErrSpace
			}
			dir, err := os.MkdirTemp(w.Pl.TmpDir, "ai-")
			if err != nil {
				return 0, err
			}
			defer os.RemoveAll(dir)
			src, dst := filepath.Join(dir, "in"), filepath.Join(dir, "out.jpg")
			if err := load(ctx, src); err != nil {
				return 0, err
			}
			n, err := w.AI.Enhance(ctx, src, dst, e.Options, func(what string, done float64) { set(func() { e.State, e.Done = what, done }) })
			if err != nil {
				return 0, err
			}
			return n, keep(ctx, dst)
		}()
		set(func() {
			e.cancel = nil
			switch {
			case err == nil:
				e.State, e.Done, e.Faces = "done", 1, found
			case ctx.Err() != nil:
				dropped()
			default:
				e.State, e.Error = "failed", err.Error()
			}
		})
	}()
}

func (w *Worker) saveEnhanced(ctx context.Context, userID, id int64, platformName, ext, file string) error {
	st, err := os.Stat(file)
	if err != nil {
		return err
	}
	width, height, err := jpegSize(file)
	if err != nil {
		return err
	}
	var fid int64
	if err := w.St.QueryRow("UPDATE last_ids SET id=id+1 WHERE name='media_files' RETURNING id").Scan(&fid); err != nil {
		return err
	}
	const mime = "image/jpeg"
	name := path.Join(fmt.Sprint(userID), platformName, "ki", fmt.Sprintf("%s-%d.jpg", ext, fid))
	target := w.Fs.Target()
	key, err := w.Fs.Put(ctx, target, name, file, mime)
	if err != nil && target == storage.S3 && ctx.Err() == nil {
		log.Printf("ai: media %d: S3 upload failed, keeping the file locally: %v", id, err)
		target = storage.Local
		key, err = w.Fs.Put(ctx, target, name, file, mime)
	}
	if err != nil {
		return fmt.Errorf("Speichern fehlgeschlagen: %w", err)
	}
	old, err := w.replaceEnhanced(userID, id, func(tx *sql.Tx) error {
		_, err := tx.Exec("INSERT INTO media_files(id,media_id,idx,kind,storage,key,mime,size,width,height,ai) VALUES(?,?,1,'image',?,?,?,?,?,?,1)",
			fid, id, target, key, mime, st.Size(), width, height)
		return err
	})
	if err != nil { // the snapshot may be gone by now
		w.Fs.Delete(context.WithoutCancel(ctx), target, key)
		return err
	}
	w.dropFiles(ctx, old)
	return nil
}

// DropEnhanced stops a running attempt or removes the AI version.
func (w *Worker) DropEnhanced(ctx context.Context, userID, id int64) error {
	var n int
	if err := w.St.QueryRow("SELECT 1 FROM media WHERE id=? AND user_id=?", id, userID).Scan(&n); err != nil {
		return err
	}
	w.enhMu.Lock()
	e := w.enhancing[id]
	if e != nil && e.cancel != nil {
		e.cancel()
		w.enhMu.Unlock()
		return nil
	}
	delete(w.enhancing, id)
	w.enhMu.Unlock()
	old, err := w.replaceEnhanced(userID, id, nil)
	if err == nil {
		w.dropFiles(ctx, old)
	}
	return err
}

func (w *Worker) replaceEnhanced(userID, id int64, insert func(*sql.Tx) error) (old [][2]string, err error) {
	err = w.St.Tx(func(tx *sql.Tx) error {
		old = nil
		rows, err := tx.Query("SELECT f.storage,f.key FROM media_files f JOIN media m ON m.id=f.media_id WHERE m.id=? AND m.user_id=? AND f.ai=1", id, userID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var f [2]string
			if err := rows.Scan(&f[0], &f[1]); err != nil {
				return err
			}
			old = append(old, f)
		}
		if err := rows.Err(); err != nil {
			return err
		}
		if _, err := tx.Exec("DELETE FROM media_files WHERE media_id=? AND ai=1", id); err != nil {
			return err
		}
		if insert != nil {
			if err := insert(tx); err != nil {
				return err
			}
		}
		_, err = tx.Exec("UPDATE media SET size=(SELECT coalesce(sum(size),0) FROM media_files WHERE media_id=?) WHERE id=?", id, id)
		return err
	})
	return
}

func jpegSize(file string) (int, int, error) {
	f, err := os.Open(file)
	if err != nil {
		return 0, 0, err
	}
	defer f.Close()
	c, err := jpeg.DecodeConfig(f)
	return c.Width, c.Height, err
}

func (w *Worker) dropFiles(ctx context.Context, files [][2]string) {
	for _, f := range files {
		if err := w.Fs.Delete(context.WithoutCancel(ctx), f[0], f[1]); err != nil {
			log.Printf("ai: %v", err)
		}
	}
}

// Enhancing returns the state of a user's picture, or nil.
func (w *Worker) Enhancing(id int64) *Enhancing {
	w.enhMu.Lock()
	defer w.enhMu.Unlock()
	if e := w.enhancing[id]; e != nil {
		c := *e
		return &c
	}
	return nil
}
