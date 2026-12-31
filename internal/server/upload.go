package server

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/eggtron/coretube/internal/platform"
	"github.com/eggtron/coretube/internal/store"
	"github.com/eggtron/coretube/internal/worker"
)

const maxUpload = 20 << 30

// uploadError passes on messages meant for the user.
func uploadError(err error) error {
	var f *platform.Failure
	if errors.Is(err, worker.ErrUpload) || errors.Is(err, worker.ErrSpace) || errors.As(err, &f) {
		return bad(err.Error())
	}
	return err
}

func (s *Server) newUpload(w http.ResponseWriter, r *http.Request, u *User) (any, error) {
	in, err := body[struct {
		Name string
		Size int64
	}](r)
	if err != nil {
		return nil, err
	}
	ext, ok := platform.ImportType(in.Name)
	if !ok {
		return nil, bad("Dieses Format wird nicht unterstützt. Möglich sind MP4, MOV, MKV, WebM, JPEG, PNG, WebP, AVIF und GIF.")
	}
	if in.Size <= 0 || in.Size > maxUpload {
		return nil, bad("Die Datei ist leer oder größer als 20 GB")
	}
	id, err := s.Wk.NewUpload(u.ID, ext, in.Size)
	return map[string]string{"id": id}, uploadError(err)
}

func (s *Server) putUpload(w http.ResponseWriter, r *http.Request, u *User) (any, error) {
	offset, err := strconv.ParseInt(r.URL.Query().Get("offset"), 10, 64)
	if err != nil || offset > maxUpload {
		return nil, bad("Ungültige Anfrage")
	}
	return nil, uploadError(s.Wk.WriteUpload(u.ID, r.PathValue("id"), offset, r.Body))
}

func (s *Server) dropUpload(w http.ResponseWriter, r *http.Request, u *User) (any, error) {
	s.Wk.DropUpload(u.ID, r.PathValue("id"))
	return nil, nil
}

// addToSub makes one post out of the given uploads.
func (s *Server) addToSub(w http.ResponseWriter, r *http.Request, u *User) (any, error) {
	in, err := body[struct {
		Uploads     []worker.Upload
		Title       string
		PublishedAt int64 `json:"published_at"`
	}](r)
	if err != nil {
		return nil, err
	}
	if len(in.Uploads) == 0 || len(in.Uploads) > 100 || len(in.Title) > 5000 {
		return nil, bad("Bitte 1 bis 100 Dateien wählen")
	}
	sub, err := s.userSub(u, pathID(r))
	if err != nil {
		return nil, err
	}
	if in.PublishedAt <= 0 || in.PublishedAt > store.Now() {
		in.PublishedAt = store.Now()
	}
	// Runs to the end even if the phone goes to sleep.
	id, err := s.Wk.Import(s.Ctx, sub, in.Uploads, strings.TrimSpace(in.Title), in.PublishedAt)
	return map[string]int64{"id": id}, uploadError(err)
}
