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

// A network that is too large to ship and fetched when it is first needed.
// Each is the author's own, in the format the runtime here reads.
type network struct {
	file, url, sum string
	size           int64
}

var (
	// GFPGAN 1.4
	faceNet = network{"gfpgan-1.4.onnx", "https://github.com/facefusion/facefusion-assets/releases/download/models-3.0.0/gfpgan_1.4.onnx",
		"accc4757b26bdb89b32b4d3500d4f79c9dff97c1dd7c7104bf9dcb95e3311385", 340299087}
	// Real-ESRGAN x4plus (BSD-3-Clause)
	plusNet = network{"x4plus.onnx", "https://huggingface.co/SceneWorks/real-esrgan-onnx/resolve/09f741bac80a246b407da3ee902bf5f3291b602f/real_esrgan_x4.onnx",
		"5c586662929cbc686c1a5c38d9c060dbdb4ea5863a1f7672b8c0761e6b89c033", 67051616}
	// 4x-UltraSharp by Kim2091 (CC BY-NC-SA 4.0)
	ultraNet = network{"ultrasharp.onnx", "https://huggingface.co/Kim2091/UltraSharp/resolve/920fe218c211f831b43cb30327f203e2b59f5dab/ONNX/4x-UltraSharp-fp32-opset17.onnx",
		"c83e0bf4fe1051ec7f2330614aa2edef0ad589d59c718934897a93459b180dd1", 67002795}
)

// Options say how a picture is sharpened.
type Options struct {
	Model string `json:"model"` // fast, natural or strong
	Soft  int    `json:"soft"`  // how soft the picture is, 1 to 3; not for fast
	Faces bool   `json:"faces"`
}

var models = map[string][]network{"fast": nil, "natural": {plusNet, ultraNet}, "strong": {ultraNet, ultraNet}}

// Valid fills in what is missing and reports whether the options make sense.
func (o *Options) Valid() bool {
	if o.Model == "" {
		o.Model = "fast"
	}
	if o.Soft == 0 {
		o.Soft = 2
	}
	_, ok := models[o.Model]
	return ok && o.Soft >= 1 && o.Soft <= 3
}

func (o Options) needs() []network {
	n := models[o.Model]
	if o.Faces {
		n = append(n[:len(n):len(n)], faceNet)
	}
	return n
}

type Service struct {
	Dir      string // writable, persistent
	Packages string // where onnxruntime is installed
}

// Available reports whether the runtime was shipped.
func (s *Service) Available() bool {
	_, err := os.Stat(filepath.Join(s.Packages, "onnxruntime"))
	return err == nil
}

func (s *Service) has(n network) bool {
	st, err := os.Stat(filepath.Join(s.Dir, n.file))
	return err == nil && st.Size() == n.size
}

// Missing returns the size of what is still to be fetched, for each model and
// for faces.
func (s *Service) Missing() map[string]int64 {
	m := map[string]int64{"faces": 0}
	if !s.has(faceNet) {
		m["faces"] = faceNet.size
	}
	for name, nets := range models {
		m[name] = 0
		seen := map[string]bool{}
		for _, n := range nets {
			if !seen[n.file] && !s.has(n) {
				m[name] += n.size
			}
			seen[n.file] = true
		}
	}
	return m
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

func (s *Service) load(ctx context.Context, net network, progress func(float64)) (err error) {
	var fs syscall.Statfs_t
	if syscall.Statfs(s.Dir, &fs) == nil && int64(fs.Bavail)*int64(fs.Bsize) < 2*net.size {
		return fmt.Errorf("Zu wenig freier Speicherplatz für das KI-Modell (%d MB)", net.size/1e6)
	}
	defer func() {
		if err != nil && ctx.Err() == nil {
			log.Printf("ai: %v", err)
			err = errors.New("Das KI-Modell konnte nicht geladen werden. Versuche es später noch einmal oder nimm „Schnell“ ohne Gesichter.")
		}
	}()
	ctx, cancel := context.WithTimeout(ctx, 30*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", net.url, nil)
	if err != nil {
		return err
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return fmt.Errorf("%s: %s", net.file, res.Status)
	}
	f, err := os.CreateTemp(s.Dir, ".load-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	sum := sha256.New()
	var n int64
	body := io.TeeReader(io.LimitReader(res.Body, net.size+1), io.MultiWriter(sum, f))
	for buf := make([]byte, 1<<20); ; {
		k, err := body.Read(buf)
		n += int64(k)
		progress(float64(n) / float64(net.size))
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
	}
	if got := hex.EncodeToString(sum.Sum(nil)); got != net.sum {
		return fmt.Errorf("%s: wrong checksum %s", net.file, got)
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), filepath.Join(s.Dir, net.file))
}

// Enhance writes a sharper, up to four times larger JPEG of src to dst and
// returns how many faces it found. step is told what is going on.
func (s *Service) Enhance(ctx context.Context, src, dst string, o Options, step func(what string, done float64)) (int, error) {
	if !s.Available() {
		return 0, errors.New("Die KI ist in dieser Installation nicht enthalten")
	}
	if err := s.unpack(); err != nil {
		return 0, err
	}
	for _, n := range o.needs() {
		if !s.has(n) {
			if err := s.load(ctx, n, func(p float64) { step("load", p) }); err != nil {
				return 0, err
			}
		}
	}
	threads := max(1, runtime.GOMAXPROCS(0)-1) // leaves room for the app
	steps := []string{"upscale.onnx"}
	if nets := models[o.Model]; nets != nil {
		steps = nil
		for _, n := range nets {
			steps = append(steps, n.file)
		}
	}
	args := []string{filepath.Join(s.Dir, "enhance.py"), src, dst, strconv.Itoa(threads), s.Dir,
		[]string{"0.7", "0.5", "0.35"}[o.Soft-1], strings.Join(steps, ",")}
	if o.Faces {
		args = append(args, filepath.Join(s.Dir, faceNet.file))
	}
	ctx, cancel := context.WithTimeout(ctx, 40*time.Minute)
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
			return 0, errors.New("Der Arbeitsspeicher des Servers reicht nicht aus. Mit „Schnell“ und ohne Gesichter braucht die KI deutlich weniger.")
		}
		return 0, errors.New("Die KI konnte dieses Bild nicht verarbeiten")
	}
	return found, nil
}
