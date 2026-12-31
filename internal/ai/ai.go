// Package ai sharpens pictures with neural networks. They run on the processor,
// in a Python process of their own, which gives all its memory back.
package ai

import (
	"bufio"
	"context"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
)

//go:embed files
var files embed.FS

// The network for faces is too large to ship. This is the official GFPGAN 1.4
// in the format the runtime here reads.
const (
	faceURL  = "https://github.com/facefusion/facefusion-assets/releases/download/models-3.0.0/gfpgan_1.4.onnx"
	faceSum  = "accc4757b26bdb89b32b4d3500d4f79c9dff97c1dd7c7104bf9dcb95e3311385"
	faceSize = 340299087
)

type Service struct {
	Dir      string // writable, persistent
	Packages string // where onnxruntime is installed
}

// Available reports whether the runtime was shipped.
func (s *Service) Available() bool {
	_, err := os.Stat(filepath.Join(s.Packages, "onnxruntime"))
	return err == nil
}

func (s *Service) facePath() string { return filepath.Join(s.Dir, "gfpgan-1.4.onnx") }

// HasFaces reports whether the network for faces is already here.
func (s *Service) HasFaces() bool {
	st, err := os.Stat(s.facePath())
	return err == nil && st.Size() == faceSize
}

func (s *Service) unpack() error {
	es, err := files.ReadDir("files")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(s.Dir, 0o755); err != nil {
		return err
	}
	for _, e := range es {
		b, err := files.ReadFile("files/" + e.Name())
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(s.Dir, e.Name()), b, 0o644); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) loadFaces(ctx context.Context, progress func(float64)) (err error) {
	var fs syscall.Statfs_t
	if syscall.Statfs(s.Dir, &fs) == nil && int64(fs.Bavail)*int64(fs.Bsize) < 2*faceSize {
		return errors.New("Zu wenig freier Speicherplatz für das Gesichter-Modell (340 MB)")
	}
	defer func() {
		if err != nil && ctx.Err() == nil {
			log.Printf("ai: %v", err)
			err = errors.New("Das Gesichter-Modell konnte nicht geladen werden. Versuche es später noch einmal oder schalte „Gesichter“ aus.")
		}
	}()
	ctx, cancel := context.WithTimeout(ctx, 30*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", faceURL, nil)
	if err != nil {
		return err
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return fmt.Errorf("face model: %s", res.Status)
	}
	f, err := os.CreateTemp(s.Dir, ".load-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	sum := sha256.New()
	var n int64
	body := io.TeeReader(io.LimitReader(res.Body, faceSize+1), io.MultiWriter(sum, f))
	for buf := make([]byte, 1<<20); ; {
		k, err := body.Read(buf)
		n += int64(k)
		progress(float64(n) / faceSize)
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
	}
	if got := hex.EncodeToString(sum.Sum(nil)); got != faceSum {
		return fmt.Errorf("face model: wrong checksum %s", got)
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), s.facePath())
}

// Enhance writes a sharper, up to four times larger JPEG of src to dst and
// returns how many faces it found. step is told what is going on.
func (s *Service) Enhance(ctx context.Context, src, dst string, faces bool, step func(what string, done float64)) (int, error) {
	if !s.Available() {
		return 0, errors.New("Die KI ist in dieser Installation nicht enthalten")
	}
	if err := s.unpack(); err != nil {
		return 0, err
	}
	threads := max(1, runtime.GOMAXPROCS(0)-1) // leaves room for the app
	args := []string{filepath.Join(s.Dir, "enhance.py"), src, dst, strconv.Itoa(threads), s.Dir}
	if faces {
		if !s.HasFaces() {
			if err := s.loadFaces(ctx, func(p float64) { step("load", p) }); err != nil {
				return 0, err
			}
		}
		args = append(args, s.facePath())
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Minute)
	defer cancel()
	step("work", 0)
	c := exec.CommandContext(ctx, "python3", args...)
	c.Dir = s.Dir
	c.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + s.Dir, "PYTHONPATH=" + s.Packages, "PYTHONDONTWRITEBYTECODE=1", "LANG=C.UTF-8"}
	var problem strings.Builder
	c.Stderr = &problem
	out, err := c.StdoutPipe()
	if err != nil {
		return 0, err
	}
	if err := c.Start(); err != nil {
		return 0, err
	}
	found := 0
	for sc := bufio.NewScanner(out); sc.Scan(); {
		if n, ok := strings.CutPrefix(sc.Text(), "faces "); ok {
			found, _ = strconv.Atoi(n)
		} else if p, err := strconv.ParseFloat(sc.Text(), 64); err == nil {
			step("work", p)
		}
	}
	if err := c.Wait(); err != nil {
		if ctx.Err() != nil {
			return 0, ctx.Err()
		}
		log.Printf("ai: %v: %s", err, problem.String())
		if st, ok := c.ProcessState.Sys().(syscall.WaitStatus); ok && st.Signaled() && st.Signal() == syscall.SIGKILL {
			return 0, errors.New("Der Arbeitsspeicher des Servers reicht nicht aus. Ohne „Gesichter“ braucht die KI deutlich weniger.")
		}
		return 0, errors.New("Die KI konnte dieses Bild nicht verarbeiten")
	}
	return found, nil
}
