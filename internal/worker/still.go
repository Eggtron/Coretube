package worker

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"time"

	"github.com/eggtron/coretube/internal/ai"
)

// A still is a frame, or part of one, that the AI sharpens while its video is
// being looked at. It stays in memory until the browser has fetched it.
type still struct {
	Enhancing
	user  int64
	begun time.Time
	pic   []byte
}

const (
	maxStills = 4 // per user
	stillLife = time.Hour
)

// Still starts sharpening an uploaded picture and returns a number to ask for.
func (w *Worker) Still(userID int64, up Upload, o ai.Options) (int64, error) {
	p, err := w.uploadPath(userID, up.ID)
	if err != nil {
		return 0, err
	}
	if st, err := os.Stat(p); err != nil || st.Size() != up.Size || up.Size == 0 {
		return 0, ErrUpload
	}
	w.enhMu.Lock()
	defer w.enhMu.Unlock()
	var mine int
	var oldest int64
	for id, s := range w.stills {
		if time.Since(s.begun) > stillLife {
			w.dropStill(id)
		} else if s.user == userID {
			mine++
			if oldest == 0 || id < oldest {
				oldest = id
			}
		}
	}
	if mine >= maxStills {
		w.dropStill(oldest)
	}
	w.lastStill++
	id := w.lastStill
	s := &still{Enhancing: Enhancing{Options: o}, user: userID, begun: time.Now()}
	w.stills[id] = s
	w.sharpen(&s.Enhancing, func(_ context.Context, src string) error {
		if os.Rename(p, src) != nil {
			return ErrUpload
		}
		return nil
	}, func(_ context.Context, out string) error {
		b, err := os.ReadFile(out)
		w.enhMu.Lock()
		s.pic = b
		w.enhMu.Unlock()
		return err
	}, func() { os.Remove(p) })
	return id, nil
}

// StillState returns how far a still is and, once done, the JPEG.
func (w *Worker) StillState(userID, id int64) (Enhancing, []byte, error) {
	w.enhMu.Lock()
	defer w.enhMu.Unlock()
	s := w.stills[id]
	if s == nil || s.user != userID {
		return Enhancing{}, nil, sql.ErrNoRows
	}
	return s.Enhancing, s.pic, nil
}

// DropStill stops or forgets a still.
func (w *Worker) DropStill(userID, id int64) {
	w.enhMu.Lock()
	defer w.enhMu.Unlock()
	if s := w.stills[id]; s != nil && s.user == userID {
		w.dropStill(id)
	}
}

func (w *Worker) dropStill(id int64) {
	if c := w.stills[id].cancel; c != nil {
		c()
	}
	delete(w.stills, id)
}

// KeepStill files an uploaded AI version beside its snapshot.
func (w *Worker) KeepStill(ctx context.Context, userID, id int64, up Upload) error {
	p, err := w.checkStill(userID, up)
	if err != nil {
		return err
	}
	var platformName, ext string
	if err := w.St.QueryRow("SELECT platform,ext_id FROM media WHERE id=? AND user_id=? AND snap_at IS NOT NULL", id, userID).Scan(&platformName, &ext); err != nil {
		return err
	}
	if err := w.saveEnhanced(ctx, userID, id, platformName, ext, p); err != nil {
		return err
	}
	os.Remove(p)
	return nil
}

// CheckStill tells whether an upload can be kept as an AI version.
func (w *Worker) CheckStill(userID int64, up Upload) error {
	_, err := w.checkStill(userID, up)
	return err
}

func (w *Worker) checkStill(userID int64, up Upload) (string, error) {
	p, err := w.uploadPath(userID, up.ID)
	if err != nil {
		return "", err
	}
	if st, err := os.Stat(p); err != nil || st.Size() != up.Size {
		return "", ErrUpload
	}
	if _, _, err := jpegSize(p); err != nil {
		return "", errors.Join(ErrUpload, err)
	}
	return p, nil
}
