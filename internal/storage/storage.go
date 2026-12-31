// Package storage keeps media files on the local disk or in an S3 bucket.
package storage

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"

	"github.com/eggtron/coretube/internal/store"
)

const (
	Local = "local"
	S3    = "s3"
)

type S3Config struct {
	Enabled   bool   `json:"enabled"` // new downloads go to S3
	Endpoint  string `json:"endpoint"`
	Region    string `json:"region"`
	Bucket    string `json:"bucket"`
	Prefix    string `json:"prefix"`
	AccessKey string `json:"access_key"`
	SecretKey string `json:"secret_key,omitempty"` // sealed at rest
	PathStyle bool   `json:"path_style"`
	Direct    bool   `json:"direct"` // browsers load from S3 by presigned URL
}

type Storage struct {
	root string
	st   *store.Store
	mu   sync.RWMutex
	cfg  S3Config
	cl   *minio.Client
}

func New(root string, st *store.Store) (*Storage, error) {
	s := &Storage{root: root, st: st, cfg: S3Config{Direct: true}}
	if err := os.MkdirAll(root, 0o755); err != nil {
		return nil, err
	}
	if err := st.GetSetting("s3", &s.cfg); err != nil {
		return nil, err
	}
	var err error
	if s.cfg.SecretKey, err = st.Unseal(s.cfg.SecretKey); err != nil {
		return nil, fmt.Errorf("S3-Zugang: %w", err)
	}
	if s.cfg.Bucket != "" {
		s.cl, err = client(s.cfg)
	}
	return s, err
}

func (s *Storage) Config() S3Config {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.cfg
}

// Clean normalizes user input.
func (c *S3Config) Clean() error {
	c.Endpoint, c.Region, c.Bucket = strings.TrimSpace(c.Endpoint), strings.TrimSpace(c.Region), strings.TrimSpace(c.Bucket)
	c.AccessKey, c.SecretKey = strings.TrimSpace(c.AccessKey), strings.TrimSpace(c.SecretKey)
	c.Prefix = strings.Trim(path.Clean("/"+strings.TrimSpace(c.Prefix)), "/")
	if c.Endpoint == "" || c.Bucket == "" || c.AccessKey == "" || c.SecretKey == "" {
		return errors.New("Endpoint, Bucket, Access Key und Secret Key werden benötigt")
	}
	if !strings.Contains(c.Endpoint, "://") {
		c.Endpoint = "https://" + c.Endpoint
	}
	u, err := url.Parse(c.Endpoint)
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return errors.New("Endpoint ist keine gültige Adresse")
	}
	// Hetzner shows bucket URLs like https://<bucket>.fsn1.your-objectstorage.com.
	u.Host = strings.TrimPrefix(u.Host, c.Bucket+".")
	c.Endpoint = u.Scheme + "://" + u.Host
	if c.Region == "" {
		if r, ok := strings.CutSuffix(u.Host, ".your-objectstorage.com"); ok {
			c.Region = r
		}
	}
	return nil
}

// Same reports whether both configs point at the same bucket.
func (c S3Config) Same(o S3Config) bool { return c.Endpoint == o.Endpoint && c.Bucket == o.Bucket }

func client(c S3Config) (*minio.Client, error) {
	u, err := url.Parse(c.Endpoint)
	if err != nil {
		return nil, err
	}
	look := minio.BucketLookupDNS
	if c.PathStyle {
		look = minio.BucketLookupPath
	}
	return minio.New(u.Host, &minio.Options{
		Creds:  credentials.NewStaticV4(c.AccessKey, c.SecretKey, ""),
		Secure: u.Scheme == "https", Region: c.Region, BucketLookup: look,
	})
}

func (s *Storage) SetConfig(c S3Config) error {
	cl, err := client(c)
	if err != nil {
		return err
	}
	sealed := c
	sealed.SecretKey = s.st.Seal(c.SecretKey)
	if err := s.st.SetSetting("s3", sealed); err != nil {
		return err
	}
	s.mu.Lock()
	s.cfg, s.cl = c, cl
	s.mu.Unlock()
	return nil
}

type Step struct {
	Name  string `json:"name"`
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
	MS    int64  `json:"ms"`
}

// Test writes, reads, streams and deletes a small object, step by step.
func Test(ctx context.Context, c S3Config) []Step {
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	var steps []Step
	run := func(name string, fn func() error) bool {
		t := time.Now()
		err := fn()
		st := Step{Name: name, OK: err == nil, MS: time.Since(t).Milliseconds()}
		if err != nil {
			st.Error = err.Error()
		}
		steps = append(steps, st)
		return err == nil
	}
	cl, err := client(c)
	if err != nil {
		return []Step{{Name: "Konfiguration", Error: err.Error()}}
	}
	if !run("Bucket erreichbar", func() error {
		ok, err := cl.BucketExists(ctx, c.Bucket)
		if err == nil && !ok {
			err = errors.New("Bucket existiert nicht oder gehört zu einer anderen Region")
		}
		return err
	}) {
		return steps
	}
	id := make([]byte, 8)
	rand.Read(id)
	key := path.Join(c.Prefix, ".coretube-test-"+hex.EncodeToString(id))
	data := []byte("coretube connection test")
	if !run("Schreiben", func() error {
		_, err := cl.PutObject(ctx, c.Bucket, key, bytes.NewReader(data), int64(len(data)), minio.PutObjectOptions{ContentType: "text/plain"})
		return err
	}) {
		return steps
	}
	run("Lesen", func() error {
		o, err := cl.GetObject(ctx, c.Bucket, key, minio.GetObjectOptions{})
		if err != nil {
			return err
		}
		defer o.Close()
		b, err := io.ReadAll(o)
		if err == nil && !bytes.Equal(b, data) {
			err = errors.New("Inhalt stimmt nicht überein")
		}
		return err
	})
	run("Direktlink mit Teilabruf (Streaming)", func() error {
		u, err := cl.PresignedGetObject(ctx, c.Bucket, key, time.Minute, nil)
		if err != nil {
			return err
		}
		req, _ := http.NewRequestWithContext(ctx, "GET", u.String(), nil)
		req.Header.Set("Range", "bytes=0-7")
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			return err
		}
		res.Body.Close()
		if res.StatusCode != http.StatusPartialContent {
			return fmt.Errorf("Antwort %s statt 206", res.Status)
		}
		return nil
	})
	run("Löschen", func() error { return cl.RemoveObject(ctx, c.Bucket, key, minio.RemoveObjectOptions{}) })
	return steps
}

func (s *Storage) s3() (*minio.Client, S3Config, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.cl == nil {
		return nil, s.cfg, errors.New("S3 ist nicht eingerichtet")
	}
	return s.cl, s.cfg, nil
}

// Target is the backend for new files.
func (s *Storage) Target() string {
	if c := s.Config(); c.Enabled {
		return S3
	}
	return Local
}

func (s *Storage) path(key string) (string, error) {
	if !filepath.IsLocal(key) {
		return "", errors.New("invalid storage key")
	}
	return filepath.Join(s.root, filepath.FromSlash(key)), nil
}

// Put stores the file src and returns the key it can be found under. A local
// Put moves src, so it is gone afterwards.
func (s *Storage) Put(ctx context.Context, target, key, src, mime string) (string, error) {
	if target == S3 {
		cl, cfg, err := s.s3()
		if err != nil {
			return "", err
		}
		key = path.Join(cfg.Prefix, key)
		_, err = cl.FPutObject(ctx, cfg.Bucket, key, src, minio.PutObjectOptions{ContentType: mime})
		return key, err
	}
	dst, err := s.path(key)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return "", err
	}
	return key, os.Rename(src, dst)
}

func (s *Storage) Delete(ctx context.Context, target, key string) error {
	if target == S3 {
		cl, cfg, err := s.s3()
		if err != nil {
			return err
		}
		return cl.RemoveObject(ctx, cfg.Bucket, key, minio.RemoveObjectOptions{})
	}
	p, err := s.path(key)
	if err != nil {
		return err
	}
	if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	os.Remove(filepath.Dir(p)) // only succeeds when empty
	return nil
}

// Serve answers a request for a stored file, with range support. A non-empty
// download name makes it an attachment. With proxy set the file never comes
// from the bucket's own address, whose pictures a page may show but not read.
func (s *Storage) Serve(w http.ResponseWriter, r *http.Request, target, key, mime, download string, proxy bool) {
	disp := ""
	if download != "" {
		disp = "attachment; filename*=UTF-8''" + url.PathEscape(download)
	}
	if target == S3 {
		cl, cfg, err := s.s3()
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		if cfg.Direct && !proxy {
			q := url.Values{"response-content-type": {mime}}
			if disp != "" {
				q.Set("response-content-disposition", disp)
			}
			u, err := cl.PresignedGetObject(r.Context(), cfg.Bucket, key, 6*time.Hour, q)
			if err != nil {
				http.Error(w, "S3: "+err.Error(), http.StatusBadGateway)
				return
			}
			w.Header().Set("Cache-Control", "private, max-age=3600")
			http.Redirect(w, r, u.String(), http.StatusFound)
			return
		}
		o, err := cl.GetObject(r.Context(), cfg.Bucket, key, minio.GetObjectOptions{})
		if err != nil {
			http.Error(w, "S3: "+err.Error(), http.StatusBadGateway)
			return
		}
		defer o.Close()
		info, err := o.Stat()
		if err != nil {
			http.Error(w, "S3: "+err.Error(), http.StatusBadGateway)
			return
		}
		serve(w, r, mime, disp, info.LastModified, o)
		return
	}
	p, err := s.path(key)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	f, err := os.Open(p)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		http.NotFound(w, r)
		return
	}
	serve(w, r, mime, disp, info.ModTime(), f)
}

func serve(w http.ResponseWriter, r *http.Request, mime, disp string, mod time.Time, c io.ReadSeeker) {
	h := w.Header()
	h.Set("Content-Type", mime)
	h.Set("Cache-Control", "private, max-age=31536000, immutable")
	if disp != "" {
		h.Set("Content-Disposition", disp)
	}
	http.ServeContent(w, r, "", mod, c)
}

// Source returns a path or a short-lived URL that ffprobe can read.
func (s *Storage) Source(ctx context.Context, target, key string) (string, error) {
	if target != S3 {
		return s.path(key)
	}
	cl, cfg, err := s.s3()
	if err != nil {
		return "", err
	}
	u, err := cl.PresignedGetObject(ctx, cfg.Bucket, key, 10*time.Minute, nil)
	if err != nil {
		return "", err
	}
	return u.String(), nil
}

// Fetch copies a stored file to dst on the local disk.
func (s *Storage) Fetch(ctx context.Context, target, key, dst string) error {
	if target == S3 {
		cl, cfg, err := s.s3()
		if err != nil {
			return err
		}
		return cl.FGetObject(ctx, cfg.Bucket, key, dst, minio.GetObjectOptions{})
	}
	p, err := s.path(key)
	if err != nil {
		return err
	}
	in, err := os.Open(p)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}
