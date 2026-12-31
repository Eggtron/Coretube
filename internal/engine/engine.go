// Package engine installs, activates and runs the download engines (yt-dlp and
// gallery-dl). Engines are plain Python package directories, one per version, so
// they can be updated and rolled back while the app keeps running.
package engine

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/eggtron/coretube/internal/store"
)

type spec struct {
	Module string // python -m <module>
	Pip    string // requirement without version
	Pypi   string
}

var specs = map[string]spec{
	"yt-dlp":     {"yt_dlp", "yt-dlp[default,curl-cffi]", "yt-dlp"},
	"gallery-dl": {"gallery_dl", "gallery-dl", "gallery-dl"},
}

// Names lists the engines in display order.
var Names = []string{"yt-dlp", "gallery-dl"}

type Manager struct {
	Root    string // writable, persistent
	Bundled string // shipped with the image
	Cache   string // HOME of the engines
	st      *store.Store

	mu      sync.Mutex
	paths   map[string]string // resolved active directories
	install sync.Mutex
	busy    map[string]bool
	lastErr map[string]string
	bundled map[string]string
}

type state struct {
	Active string `json:"active"`
	Pinned bool   `json:"pinned"`
	Latest string `json:"latest"`
}

type Info struct {
	Name     string   `json:"name"`
	Active   string   `json:"active"`
	Bundled  string   `json:"bundled"`
	Pinned   bool     `json:"pinned"`
	Latest   string   `json:"latest"`
	Versions []string `json:"versions"`
	Busy     bool     `json:"busy"`
	Error    string   `json:"error"`
}

func New(root, bundled, cache string, st *store.Store) *Manager {
	m := &Manager{Root: root, Bundled: bundled, Cache: cache, st: st,
		paths: map[string]string{}, busy: map[string]bool{}, lastErr: map[string]string{}, bundled: map[string]string{}}
	for _, n := range Names {
		m.bundled[n] = distVersion(filepath.Join(bundled, n), specs[n].Module)
	}
	return m
}

// distVersion reads the version from the package's dist-info directory name.
func distVersion(dir, module string) string {
	g, _ := filepath.Glob(filepath.Join(dir, module+"-*.dist-info"))
	if len(g) == 0 {
		return ""
	}
	return strings.TrimSuffix(strings.TrimPrefix(filepath.Base(g[0]), module+"-"), ".dist-info")
}

func (m *Manager) state(name string) (s state) {
	m.st.GetSetting("engine."+name, &s)
	return
}

func (m *Manager) installed(name string) []string {
	var out []string
	es, _ := os.ReadDir(filepath.Join(m.Root, name))
	for _, e := range es {
		if e.IsDir() && versionRe.MatchString(e.Name()) {
			out = append(out, e.Name())
		}
	}
	slices.SortFunc(out, func(a, b string) int { return Compare(b, a) })
	return out
}

// resolve picks the active version: the pinned one, else the newer of the
// activated and the bundled one (so a new image is never held back).
func (m *Manager) resolve(name string) (version, dir string) {
	s, b := m.state(name), m.bundled[name]
	if s.Active != "" && s.Active != b && (s.Pinned || Compare(s.Active, b) > 0) {
		d := filepath.Join(m.Root, name, s.Active)
		if _, err := os.Stat(filepath.Join(d, specs[name].Module)); err == nil {
			return s.Active, d
		}
	}
	return b, filepath.Join(m.Bundled, name)
}

func (m *Manager) path(name string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if p := m.paths[name]; p != "" {
		return p
	}
	_, p := m.resolve(name)
	m.paths[name] = p
	return p
}

func (m *Manager) Info(name string) Info {
	s := m.state(name)
	v, _ := m.resolve(name)
	i := Info{Name: name, Active: v, Bundled: m.bundled[name], Pinned: s.Pinned, Latest: s.Latest, Versions: m.installed(name)}
	if i.Bundled != "" && !slices.Contains(i.Versions, i.Bundled) {
		i.Versions = append(i.Versions, i.Bundled)
		slices.SortFunc(i.Versions, func(a, b string) int { return Compare(b, a) })
	}
	m.mu.Lock()
	i.Busy, i.Error = m.busy[name], m.lastErr[name]
	m.mu.Unlock()
	return i
}

var versionRe = regexp.MustCompile(`^\d[0-9A-Za-z.]*$`)

// Compare orders dotted versions; non-numeric parts count as zero.
func Compare(a, b string) int {
	x, y := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < max(len(x), len(y)); i++ {
		var p, q int
		if i < len(x) {
			p, _ = strconv.Atoi(x[i])
		}
		if i < len(y) {
			q, _ = strconv.Atoi(y[i])
		}
		if p != q {
			return p - q
		}
	}
	return 0
}

func latest(ctx context.Context, pkg, channel string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", "https://pypi.org/pypi/"+pkg+"/json", nil)
	if err != nil {
		return "", err
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return "", fmt.Errorf("PyPI: %s", res.Status)
	}
	var d struct {
		Info     struct{ Version string }
		Releases map[string][]struct{ Yanked bool }
	}
	if err := json.NewDecoder(res.Body).Decode(&d); err != nil {
		return "", err
	}
	v := d.Info.Version
	if channel == "nightly" {
		for r, files := range d.Releases {
			if versionRe.MatchString(r) && len(files) > 0 && !files[0].Yanked && Compare(r, v) > 0 {
				v = r
			}
		}
	}
	return v, nil
}

// Update installs the given version, or the newest of the channel if version is
// empty, checks that it starts, and activates it.
func (m *Manager) Update(ctx context.Context, name, version string) (err error) {
	sp, ok := specs[name]
	if !ok {
		return errors.New("unbekannte Engine")
	}
	m.install.Lock()
	defer m.install.Unlock()
	m.setBusy(name, true, nil)
	defer func() { m.setBusy(name, false, err) }()
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()

	s := m.state(name)
	s.Pinned = version != ""
	if version == "" {
		if version, err = latest(ctx, sp.Pypi, m.st.General().EngineChannel); err != nil {
			return err
		}
		s.Latest = version
	}
	if !versionRe.MatchString(version) {
		return errors.New("ungültige Version")
	}
	dir := filepath.Join(m.Root, name, version)
	if _, e := os.Stat(dir); e != nil && version != m.bundled[name] {
		if err = os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
			return err
		}
		tmp, e := os.MkdirTemp(m.Root, ".install-")
		if e != nil {
			return e
		}
		defer os.RemoveAll(tmp)
		c := exec.CommandContext(ctx, "python3", "-m", "pip", "install", "--quiet", "--no-cache-dir", "--no-input",
			"--disable-pip-version-check", "--root-user-action=ignore", "--target", tmp, sp.Pip+"=="+version)
		c.Env = append(m.baseEnv(), "TMPDIR="+m.Cache)
		if out, e := c.CombinedOutput(); e != nil {
			return fmt.Errorf("pip: %s", tail(string(out), 600))
		}
		c = exec.CommandContext(ctx, "python3", "-m", sp.Module, "--version")
		c.Env = append(m.baseEnv(), "PYTHONPATH="+tmp)
		if out, e := c.CombinedOutput(); e != nil {
			return fmt.Errorf("neue Version startet nicht: %s", tail(string(out), 600))
		}
		os.Chmod(tmp, 0o755)
		if err = os.Rename(tmp, dir); err != nil {
			return err
		}
	}
	s.Active = version
	if err = m.st.SetSetting("engine."+name, s); err != nil {
		return err
	}
	m.mu.Lock()
	delete(m.paths, name)
	m.mu.Unlock()
	log.Printf("engine %s: active version %s", name, version)
	kept := 0
	for _, v := range m.installed(name) {
		if v == version {
			continue
		}
		if kept++; kept > 2 {
			os.RemoveAll(filepath.Join(m.Root, name, v))
		}
	}
	return nil
}

func (m *Manager) setBusy(name string, b bool, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.busy[name] = b
	m.lastErr[name] = ""
	if err != nil {
		m.lastErr[name] = err.Error()
	}
}

// AutoUpdate checks for new versions once a day until ctx ends.
func (m *Manager) AutoUpdate(ctx context.Context) {
	for {
		var last int64
		m.st.GetSetting("engine.last_auto", &last)
		if m.st.General().EngineAutoUpdate && store.Now()-last > 24*3600 {
			m.st.SetSetting("engine.last_auto", store.Now())
			for _, n := range Names {
				if m.state(n).Pinned {
					continue
				}
				if err := m.Update(ctx, n, ""); err != nil {
					log.Printf("engine %s: auto update failed: %v", n, err)
				}
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(10 * time.Minute):
		}
	}
}

// baseEnv passes on only what the engines need, never the app's own secrets.
func (m *Manager) baseEnv() []string {
	env := []string{"HOME=" + m.Cache, "PYTHONUNBUFFERED=1", "PYTHONDONTWRITEBYTECODE=1", "LANG=C.UTF-8"}
	for _, k := range []string{"PATH", "HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY", "http_proxy", "https_proxy", "no_proxy",
		"SSL_CERT_FILE", "REQUESTS_CA_BUNDLE", "CURL_CA_BUNDLE", "PIP_INDEX_URL", "PIP_CERT", "TZ"} {
		if v, ok := os.LookupEnv(k); ok {
			env = append(env, k+"="+v)
		}
	}
	return env
}

// Error is a failed engine run together with the interesting part of its log.
type Error struct{ Log string }

func (e *Error) Error() string { return e.Log }

// Run executes an engine in dir and returns stdout. onLine, if set, receives
// stdout line by line instead.
func (m *Manager) Run(ctx context.Context, name, dir string, onLine func(string), args ...string) ([]byte, error) {
	active := []string{m.path(name)}
	for _, n := range Names {
		if n != name {
			active = append(active, m.path(n))
		}
	}
	c := exec.CommandContext(ctx, "python3", append([]string{"-m", specs[name].Module}, args...)...)
	c.Dir = dir
	c.Env = append(m.baseEnv(), "PYTHONPATH="+strings.Join(active, ":"))
	// Own process group, so ffmpeg children die with the engine.
	c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	c.Cancel = func() error { return syscall.Kill(-c.Process.Pid, syscall.SIGKILL) }
	c.WaitDelay = 5 * time.Second
	var out bytes.Buffer
	errs := &tailWriter{max: 8 << 10}
	c.Stderr = errs
	var err error
	if onLine == nil {
		c.Stdout = &out
		err = c.Run()
	} else {
		pr, pw := io.Pipe()
		c.Stdout = pw
		done := make(chan struct{})
		go func() {
			defer close(done)
			sc := bufio.NewScanner(pr)
			sc.Buffer(nil, 1<<20)
			for sc.Scan() {
				onLine(sc.Text())
			}
			io.Copy(io.Discard, pr)
		}()
		err = c.Run()
		pw.Close()
		<-done
	}
	if ctx.Err() != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return out.Bytes(), &Error{"Zeitüberschreitung"}
		}
		return out.Bytes(), ctx.Err()
	}
	if err != nil {
		return out.Bytes(), &Error{errorLines(errs.String(), err)}
	}
	return out.Bytes(), nil
}

// errorLines keeps the error lines of an engine log, or its tail if none.
func errorLines(s string, err error) string {
	var keep []string
	for _, l := range strings.Split(s, "\n") {
		if strings.HasPrefix(l, "ERROR:") || strings.Contains(l, "][error]") || strings.Contains(l, "429") {
			keep = append(keep, strings.TrimSpace(l))
		}
	}
	if len(keep) > 0 {
		return tail(strings.Join(keep, "\n"), 1500)
	}
	if t := strings.TrimSpace(tail(s, 600)); t != "" {
		return t
	}
	return err.Error()
}

func tail(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) > n {
		s = strings.ToValidUTF8(s[len(s)-n:], "")
	}
	return s
}

type tailWriter struct {
	buf []byte
	max int
}

func (t *tailWriter) Write(p []byte) (int, error) {
	t.buf = append(t.buf, p...)
	if len(t.buf) > 2*t.max {
		t.buf = append([]byte(nil), t.buf[len(t.buf)-t.max:]...)
	}
	return len(p), nil
}

func (t *tailWriter) String() string { return string(t.buf) }
