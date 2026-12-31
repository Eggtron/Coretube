package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/eggtron/coretube/internal/ai"
	"github.com/eggtron/coretube/internal/platform"
	"github.com/eggtron/coretube/internal/worker"
)

// Reading every packet of a long video is not worth the wait.
const maxListed = 30 * 60

var probing = make(chan struct{}, 2)

// frames lists when each picture of a video file is shown.
func (s *Server) frames(w http.ResponseWriter, r *http.Request, u *User) (any, error) {
	var target, key string
	var dur float64
	if err := s.St.QueryRow("SELECT f.storage,f.key,m.duration FROM media_files f JOIN media m ON m.id=f.media_id WHERE f.id=? AND f.kind='video' AND m.user_id=?",
		pathID(r), u.ID).Scan(&target, &key, &dur); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(r.Context(), time.Minute)
	defer cancel()
	select {
	case probing <- struct{}{}:
		defer func() { <-probing }()
	case <-ctx.Done():
		return nil, bad("Der Server ist gerade ausgelastet")
	}
	src, err := s.Fs.Source(ctx, target, key)
	if err != nil {
		return nil, err
	}
	t, err := platform.Frames(ctx, src, dur <= maxListed)
	if err != nil {
		return nil, bad(err.Error())
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "private, max-age=604800")
	json.NewEncoder(w).Encode(t)
	return raw{}, nil
}

// putLook stores how bright a video is shown.
func (s *Server) putLook(w http.ResponseWriter, r *http.Request, u *User) (any, error) {
	in, err := body[struct{ Brightness, Contrast, Sharpness, Clarity float64 }](r)
	if err != nil {
		return nil, err
	}
	if !(in.Brightness >= 0.2 && in.Brightness <= 5 && in.Contrast >= 0.2 && in.Contrast <= 3 &&
		in.Sharpness >= 0 && in.Sharpness <= 1 && in.Clarity >= 0 && in.Clarity <= 1) {
		return nil, bad("Ungültige Werte")
	}
	res, err := s.St.Exec("UPDATE media SET brightness=?,contrast=?,sharpness=?,clarity=? WHERE id=? AND user_id=?",
		in.Brightness, in.Contrast, in.Sharpness, in.Clarity, pathID(r), u.ID)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, errNotFound
	}
	return nil, nil
}

// addSnapshot files an uploaded picture under the video it was taken from.
func (s *Server) addSnapshot(w http.ResponseWriter, r *http.Request, u *User) (any, error) {
	in, err := body[struct {
		Upload worker.Upload
		Better *worker.Upload // the same picture from the AI
		At     float64
	}](r)
	if err != nil {
		return nil, err
	}
	if !(in.At >= 0 && in.At < 1e6) {
		return nil, bad("Ungültige Anfrage")
	}
	if in.Better != nil {
		if err := s.Wk.CheckStill(u.ID, *in.Better); err != nil {
			return nil, bad(worker.ErrUpload.Error())
		}
	}
	id, err := s.Wk.Snapshot(s.Ctx, u.ID, pathID(r), in.Upload, in.At)
	if err == nil && in.Better != nil {
		err = s.Wk.KeepStill(s.Ctx, u.ID, id, *in.Better)
	}
	return map[string]int64{"id": id}, uploadError(err)
}

func (s *Server) aiInfo(w http.ResponseWriter, r *http.Request, u *User) (any, error) {
	return map[string]any{"available": s.Wk.AI.Available(), "missing": s.Wk.AI.Missing()}, nil
}

// addStill asks the AI for a sharper version of a frame that is not saved.
func (s *Server) addStill(w http.ResponseWriter, r *http.Request, u *User) (any, error) {
	in, err := body[struct {
		Upload worker.Upload
		ai.Options
	}](r)
	if err != nil {
		return nil, err
	}
	if !in.Options.Valid() {
		return nil, bad("Ungültige Anfrage")
	}
	id, err := s.Wk.Still(u.ID, in.Upload, in.Options)
	return map[string]int64{"id": id}, uploadError(err)
}

func (s *Server) getStill(w http.ResponseWriter, r *http.Request, u *User) (any, error) {
	st, _, err := s.Wk.StillState(u.ID, pathID(r))
	return st, err
}

func (s *Server) stillImage(w http.ResponseWriter, r *http.Request, u *User) (any, error) {
	_, pic, err := s.Wk.StillState(u.ID, pathID(r))
	if err != nil {
		return nil, err
	}
	if pic == nil {
		return nil, errNotFound
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Cache-Control", "no-store")
	w.Write(pic)
	return raw{}, nil
}

func (s *Server) dropStill(w http.ResponseWriter, r *http.Request, u *User) (any, error) {
	s.Wk.DropStill(u.ID, pathID(r))
	return nil, nil
}

// enhance asks the AI for a sharper version of a snapshot.
func (s *Server) enhance(w http.ResponseWriter, r *http.Request, u *User) (any, error) {
	in, err := body[ai.Options](r)
	if err != nil {
		return nil, err
	}
	if !in.Valid() {
		return nil, bad("Ungültige Anfrage")
	}
	return nil, s.Wk.Enhance(u.ID, pathID(r), in)
}

func (s *Server) dropEnhanced(w http.ResponseWriter, r *http.Request, u *User) (any, error) {
	return nil, s.Wk.DropEnhanced(r.Context(), u.ID, pathID(r))
}

func (s *Server) enhancing(w http.ResponseWriter, r *http.Request, u *User) (any, error) {
	id := pathID(r)
	var one int
	if err := s.St.QueryRow("SELECT 1 FROM media WHERE id=? AND user_id=? AND snap_at IS NOT NULL", id, u.ID).Scan(&one); err != nil {
		return nil, err
	}
	// First the state, then the file: once it says done, the file is there.
	st := s.Wk.Enhancing(id)
	if st == nil {
		st = &worker.Enhancing{}
	}
	f := &file{}
	err := s.St.QueryRow("SELECT id,kind,mime,size,width,height,ai FROM media_files WHERE media_id=? AND ai=1", id).
		Scan(&f.ID, &f.Kind, &f.Mime, &f.Size, &f.Width, &f.Height, &f.AI)
	if errors.Is(err, sql.ErrNoRows) {
		f, err = nil, nil
	}
	return struct {
		Available bool             `json:"available"`
		Missing   map[string]int64 `json:"missing"`
		File      *file            `json:"file"`
		*worker.Enhancing
	}{s.Wk.AI.Available(), s.Wk.AI.Missing(), f, st}, err
}
