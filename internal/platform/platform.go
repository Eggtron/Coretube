// Package platform knows how each site is recognised, listed and downloaded.
//
// To react to a platform change, look here first:
//   - Defaults: engine order, arguments and pacing (also editable in the app),
//   - Resolve: URL patterns,
//   - listYtdlp / listGallery and metaYtdlp / metaGallery: field mapping.
package platform

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/eggtron/coretube/internal/engine"
	"github.com/eggtron/coretube/internal/store"
)

const (
	YouTube   = "youtube"
	TikTok    = "tiktok"
	Instagram = "instagram"
	Other     = "other"
)

// Config is the per-platform tuning. Defaults live in code; the admin can
// override all of it at runtime.
type Config struct {
	ListEngines     []string `json:"list_engines"`     // tried in order for profiles
	DownloadEngines []string `json:"download_engines"` // tried in order for items
	YtdlpArgs       string   `json:"ytdlp_args"`
	GalleryArgs     string   `json:"gallery_args"`
	Proxy           string   `json:"proxy"` // sealed at rest
	Pause           int      `json:"pause"` // seconds between downloads
	Parallel        int      `json:"parallel"`
}

type Tab struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type Def struct {
	ID          string
	Name        string
	Tabs        []Tab
	DefaultTabs []string
	Config      Config
}

var (
	yt = "yt-dlp"
	gd = "gallery-dl"
)

var Defaults = []Def{
	{YouTube, "YouTube", []Tab{{"videos", "Videos"}, {"shorts", "Shorts"}, {"streams", "Livestreams"}}, []string{"videos", "shorts"},
		Config{ListEngines: []string{yt}, DownloadEngines: []string{yt}, Pause: 3, Parallel: 2}},
	// yt-dlp only gets the sound of TikTok photo posts; the result check then
	// moves on to gallery-dl, which has the pictures.
	{TikTok, "TikTok", nil, nil,
		Config{ListEngines: []string{yt, gd}, DownloadEngines: []string{yt, gd}, Pause: 3, Parallel: 1}},
	{Instagram, "Instagram", []Tab{{"posts", "Beiträge"}, {"reels", "Reels"}, {"stories", "Stories"}}, []string{"posts", "reels"},
		Config{ListEngines: []string{gd}, DownloadEngines: []string{gd, yt}, Pause: 10, Parallel: 1}},
	{Other, "Andere Seiten", nil, nil,
		Config{ListEngines: []string{yt}, DownloadEngines: []string{yt, gd}, Pause: 1, Parallel: 2}},
}

func Get(id string) *Def {
	for i := range Defaults {
		if Defaults[i].ID == id {
			return &Defaults[i]
		}
	}
	return nil
}

func (d *Def) ValidTabs(tabs []string) error {
	for _, t := range tabs {
		if !slices.ContainsFunc(d.Tabs, func(x Tab) bool { return x.ID == t }) {
			return fmt.Errorf("unbekannter Bereich: %s", t)
		}
	}
	return nil
}

type Service struct {
	Engines *engine.Manager
	St      *store.Store
	TmpDir  string
}

func (s *Service) Config(id string) Config {
	c := Get(id).Config
	s.St.GetSetting("platform."+id, &c)
	c.Proxy, _ = s.St.Unseal(c.Proxy)
	return c
}

// blocked engine options would run commands, load code or move output files.
var blocked = []string{"--exec", "--exec-after", "--exec-before-download", "--netrc-cmd", "--config-locations", "--config",
	"--config-json", "--config-yaml", "--config-toml", "--plugin-dirs", "--downloader", "--external-downloader", "--ffmpeg-location",
	"--output", "--paths", "--directory", "--destination", "--batch-file", "--input-file", "--load-info-json", "--enable-file-urls",
	"--cookies", "--print-to-file", "--Print-to-file", "--postprocessor", "--js-runtimes", "--use-postprocessor", "--update", "--update-to",
	"--download-archive", "--cache-dir", "--alias"}

// SplitArgs splits extra arguments like a shell would (quotes only) and
// refuses options that could break out of the download directory.
func SplitArgs(s string) ([]string, error) {
	var out []string
	var cur strings.Builder
	var quote rune
	started := false
	for _, r := range s {
		switch {
		case quote != 0:
			if r == quote {
				quote = 0
			} else {
				cur.WriteRune(r)
			}
		case r == '"' || r == '\'':
			quote, started = r, true
		case r == ' ' || r == '\n' || r == '\t' || r == '\r':
			if started {
				out = append(out, cur.String())
				cur.Reset()
				started = false
			}
		default:
			cur.WriteRune(r)
			started = true
		}
	}
	if quote != 0 {
		return nil, errors.New("Anführungszeichen nicht geschlossen")
	}
	if started {
		out = append(out, cur.String())
	}
	for _, a := range out {
		if a == "--" {
			return nil, errors.New("„--“ ist nicht erlaubt")
		}
		name, _, _ := strings.Cut(a, "=")
		if len(name) > 1 && name[0] == '-' && name[1] != '-' && strings.ContainsAny(name[1:2], "oPaDdciIXU") {
			// -o is fine for gallery-dl (KEY=VALUE) but an output path for yt-dlp;
			// ask for the long form there.
			return nil, fmt.Errorf("Kurzoption %s bitte ausgeschrieben angeben", name)
		}
		if strings.HasPrefix(name, "--") {
			for _, b := range blocked {
				// Both engines accept unambiguous abbreviations.
				if name == b || (len(name) >= 4 && strings.HasPrefix(b, name) && name != "--extractor-args") {
					return nil, fmt.Errorf("Option %s ist nicht erlaubt", name)
				}
			}
		}
		if low := strings.ToLower(a); strings.Contains(low, "postprocessors") || strings.Contains(low, "base-directory") || strings.Contains(low, "module") {
			return nil, fmt.Errorf("Option %s ist nicht erlaubt", a)
		}
	}
	return out, nil
}

type run struct {
	args    []string
	cleanup func()
}

// common builds the arguments shared by all runs of an engine on a platform.
func (s *Service) common(id, eng string) (*run, error) {
	c := s.Config(id)
	r := &run{cleanup: func() {}}
	extra := c.YtdlpArgs
	if eng == yt {
		r.args = []string{"--ignore-config", "--no-colors", "--no-update", "--socket-timeout", "30", "--retries", "3"}
		if _, err := exec.LookPath("deno"); err != nil {
			if _, err := exec.LookPath("node"); err == nil {
				r.args = append(r.args, "--js-runtimes", "node")
			}
		}
		if id == Other {
			// The generic extractor would fetch any address it is given.
			r.args = append(r.args, "--use-extractors", "all,-generic")
		}
	} else {
		// A 429 has to surface as an error at once: the queue does the waiting.
		r.args = []string{"--config-ignore", "--no-colors", "-R", "2", "--http-timeout", "30", "--sleep-429", "0",
			"-o", "extractor.instagram.videos=merged", "-o", "extractor.instagram.split=true", "-o", "extractor.tiktok.videos=true"}
		extra = c.GalleryArgs
	}
	if c.Proxy != "" {
		r.args = append(r.args, "--proxy", c.Proxy)
	}
	ex, err := SplitArgs(extra)
	if err != nil {
		return nil, err
	}
	r.args = append(r.args, ex...)
	if ck, err := s.Cookies(id); err != nil {
		return nil, err
	} else if ck != "" {
		// Engines write the jar back, so each run gets its own copy.
		f, err := os.CreateTemp(s.TmpDir, "cookies-*.txt")
		if err != nil {
			return nil, err
		}
		_, err = f.WriteString(ck)
		if err = errors.Join(err, f.Close()); err != nil {
			os.Remove(f.Name())
			return nil, err
		}
		r.cleanup = func() { os.Remove(f.Name()) }
		r.args = append(r.args, "--cookies", f.Name())
	}
	return r, nil
}

func (s *Service) Cookies(id string) (string, error) {
	var sealed string
	if err := s.St.GetSetting("cookies."+id, &sealed); err != nil {
		return "", err
	}
	return s.St.Unseal(sealed)
}

// Target is a recognised URL.
type Target struct {
	Platform string `json:"platform"`
	Kind     string `json:"kind"` // profile | playlist | item
	URL      string `json:"url"`
	Handle   string `json:"handle"`
	ExtID    string `json:"ext_id"`
}

var (
	urlRe    = regexp.MustCompile(`https?://[^\s<>"]+`)
	handleRe = regexp.MustCompile(`^[\w.\-]+$`)
	idRe     = regexp.MustCompile(`^[\w\-]+$`)
	errURL   = errors.New("Dieser Link wird nicht unterstützt")
)

// Resolve finds the first link in the text (share sheets add prose around it)
// and works out what it points to.
func Resolve(text string) (*Target, error) {
	text = strings.TrimSpace(text)
	raw := urlRe.FindString(text)
	if raw == "" {
		if strings.Contains(text, ".") && !strings.ContainsAny(text, " \n") {
			raw = "https://" + text
		} else {
			return nil, errors.New("Kein Link gefunden")
		}
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil {
		return nil, errURL
	}
	host := strings.TrimPrefix(strings.TrimPrefix(strings.ToLower(u.Hostname()), "www."), "m.")
	seg := strings.Split(strings.Trim(u.Path, "/"), "/")
	at := func(i int) string {
		if i < len(seg) {
			return seg[i]
		}
		return ""
	}
	switch host {
	case "youtube.com", "music.youtube.com", "youtu.be":
		id := ""
		switch {
		case host == "youtu.be":
			id = at(0)
		case at(0) == "watch":
			id = u.Query().Get("v")
		case at(0) == "shorts" || at(0) == "live" || at(0) == "embed":
			id = at(1)
		case at(0) == "playlist" && idRe.MatchString(u.Query().Get("list")):
			l := u.Query().Get("list")
			return &Target{YouTube, "playlist", "https://www.youtube.com/playlist?list=" + l, "", l}, nil
		case strings.HasPrefix(at(0), "@") && len(at(0)) > 1:
			return &Target{YouTube, "profile", "https://www.youtube.com/" + url.PathEscape(at(0)), at(0), ""}, nil
		case (at(0) == "channel" || at(0) == "c" || at(0) == "user") && at(1) != "":
			return &Target{YouTube, "profile", "https://www.youtube.com/" + at(0) + "/" + url.PathEscape(at(1)), at(1), ""}, nil
		}
		if !idRe.MatchString(id) {
			return nil, errURL
		}
		return &Target{YouTube, "item", "https://www.youtube.com/watch?v=" + id, "", id}, nil
	case "tiktok.com", "vm.tiktok.com", "vt.tiktok.com":
		if host != "tiktok.com" || at(0) == "t" {
			if !idRe.MatchString(seg[len(seg)-1]) {
				return nil, errURL
			}
			return &Target{TikTok, "item", "https://" + u.Hostname() + "/" + strings.Join(seg, "/") + "/", "", ""}, nil
		}
		h, ok := strings.CutPrefix(at(0), "@")
		if !ok || !(h == "" || handleRe.MatchString(h)) {
			return nil, errURL
		}
		if (at(1) == "video" || at(1) == "photo") && idRe.MatchString(at(2)) {
			return &Target{TikTok, "item", "https://www.tiktok.com/@" + h + "/video/" + at(2), h, at(2)}, nil
		}
		if h == "" || at(1) != "" {
			return nil, errURL
		}
		return &Target{TikTok, "profile", "https://www.tiktok.com/@" + h, h, ""}, nil
	case "instagram.com":
		const base = "https://www.instagram.com/"
		p := seg
		if len(p) >= 3 && (p[1] == "p" || p[1] == "reel") {
			p = p[1:]
		}
		switch p[0] {
		case "p", "reel", "reels", "tv":
			if len(p) < 2 || !idRe.MatchString(p[1]) {
				return nil, errURL
			}
			return &Target{Instagram, "item", base + "p/" + p[1] + "/", "", p[1]}, nil
		case "share":
			return &Target{Instagram, "item", base + strings.Join(p, "/") + "/", "", ""}, nil
		case "stories":
			if len(p) == 3 && handleRe.MatchString(p[1]) && idRe.MatchString(p[2]) {
				id := "story_" + p[2]
				return &Target{Instagram, "item", base + "stories/" + p[1] + "/" + p[2] + "/", p[1], id}, nil
			}
			return nil, errURL
		case "", "explore", "accounts", "direct", "about", "s":
			return nil, errURL
		}
		if !handleRe.MatchString(p[0]) {
			return nil, errURL
		}
		return &Target{Instagram, "profile", base + p[0] + "/", p[0], ""}, nil
	}
	if !strings.Contains(host, ".") {
		return nil, errURL
	}
	u.Fragment = ""
	return &Target{Other, "item", u.String(), "", ""}, nil
}

// CheckPublic refuses hosts that resolve into private networks, so the
// downloader cannot be pointed at neighbouring services.
func CheckPublic(ctx context.Context, raw string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return errURL
	}
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", u.Hostname())
	if err != nil {
		return errors.New("Adresse nicht gefunden: " + u.Hostname())
	}
	for _, ip := range ips {
		ip = ip.Unmap()
		if !ip.IsGlobalUnicast() || ip.IsPrivate() || netip.MustParsePrefix("100.64.0.0/10").Contains(ip) {
			return errors.New("Interne Adressen sind nicht erlaubt")
		}
	}
	return nil
}

// Failure is an engine error translated for the UI.
type Failure struct {
	Code string // login | ratelimit | bot | gone | live | network | space | unknown
	Msg  string
	Log  string
}

func (f *Failure) Error() string {
	if f.Log == "" || f.Log == f.Msg {
		return f.Msg
	}
	return f.Msg + "\n" + f.Log
}

// Throttled failures get worse with every further request.
func (f *Failure) Throttled() bool { return f.Code == "ratelimit" || f.Code == "bot" }

// Permanent failures are not worth an automatic retry.
func (f *Failure) Permanent() bool { return f.Code == "gone" }

var classes = []struct{ code, msg, re string }{
	{"bot", "YouTube verlangt eine Bot-Prüfung. Cookies oder einen Proxy unter Einstellungen → Plattformen hinterlegen.", `not a bot|captcha`},
	{"live", "Livestream oder Premiere, noch nicht verfügbar.", `premieres in|live event will begin|is_live|does not pass filter`},
	{"ratelimit", "Die Plattform drosselt gerade (zu viele Anfragen).", `429|too many requests|rate.?limit|ip address is blocked`},
	{"login", "Anmeldung nötig. Aktuelle Cookies unter Einstellungen → Plattformen hinterlegen.", `login|log in|sign in|401 unauthorized|cookies|authrequired|authorizationerror|members-only|join this channel|challenge`},
	{"gone", "Der Inhalt ist nicht (mehr) verfügbar oder privat.", `private|video unavailable|has been removed|not available|404|notfound|does not exist|unsupported url|no suitable extractor`},
	{"network", "Netzwerkfehler beim Zugriff auf die Plattform.", `timed out|timeout|connection|resolve|proxy|zeitüberschreitung`},
}

func Classify(err error) error {
	var f *Failure
	if err == nil || errors.As(err, &f) || errors.Is(err, context.Canceled) {
		return err
	}
	low := strings.ToLower(err.Error())
	for _, c := range classes {
		if regexp.MustCompile(c.re).MatchString(low) {
			return &Failure{c.code, c.msg, err.Error()}
		}
	}
	return &Failure{"unknown", "Die Engine meldet einen Fehler. Ein Engine-Update könnte helfen.", err.Error()}
}

// classify adds what is known about the platform to Classify.
func (s *Service) classify(id string, err error) error {
	err = Classify(err)
	var f *Failure
	if errors.As(err, &f) && id == Instagram && (f.Code == "unknown" || f.Code == "ratelimit") {
		// Without a login Instagram answers with all sorts of errors.
		if ck, e := s.Cookies(id); e == nil && ck == "" {
			return &Failure{"login", "Instagram braucht eine Anmeldung. Cookies unter Einstellungen → Plattformen hinterlegen.", f.Log}
		}
	}
	return err
}

// Safe turns a string into a path segment.
func Safe(s string) string {
	s = regexp.MustCompile(`[^\w.\-]+`).ReplaceAllString(s, "_")
	s = strings.Trim(s, "._")
	if len(s) > 80 {
		s = s[:80]
	}
	if s == "" {
		return "unbekannt"
	}
	return s
}

func workdir(base, pattern string) (string, error) {
	if err := os.MkdirAll(base, 0o755); err != nil {
		return "", err
	}
	d, err := os.MkdirTemp(base, pattern)
	if err != nil {
		return "", err
	}
	return filepath.Abs(d)
}
