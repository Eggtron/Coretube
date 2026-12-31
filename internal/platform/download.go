package platform

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/eggtron/coretube/internal/store"
)

type File struct {
	Path          string
	Kind          string // video | image | audio
	Mime          string
	Width, Height int
	Duration      float64
	Size          int64
}

type Result struct {
	ExtID       string
	Title       string
	Description string
	URL         string
	Creator     store.Creator
	PublishedAt int64
	Files       []File
	Thumb       string // optional picture supplied by the platform
	Parent      int64  // the video a snapshot was taken from, or 0
	SnapAt      float64
}

type Progress func(percent float64, speed string)

// Download runs the platform's engines in order until one returns what was
// asked for. Everything is written below dir.
func (s *Service) Download(ctx context.Context, platform, url string, o store.Options, dir string, progress Progress) (*Result, error) {
	var errs []error
	for n, eng := range s.Config(platform).DownloadEngines {
		sub := filepath.Join(dir, strconv.Itoa(n))
		if err := os.MkdirAll(sub, 0o755); err != nil {
			return nil, err
		}
		var res *Result
		var err error
		if eng == gd {
			res, err = s.downloadGallery(ctx, platform, url, o, sub, progress)
		} else {
			res, err = s.downloadYtdlp(ctx, platform, url, o, sub, progress)
		}
		if err == nil {
			err = check(res, o)
		}
		if err == nil {
			err = convert(ctx, res, o, sub)
		}
		if err == nil {
			return res, nil
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		os.RemoveAll(sub)
		log.Printf("%s: %s failed: %v", url, eng, err)
		errs = append(errs, fmt.Errorf("%s: %w", eng, err))
	}
	if len(errs) == 0 {
		return nil, errors.New("keine Engine eingerichtet")
	}
	// The preferred engine's error decides, unless it merely had no result.
	for _, e := range errs {
		if !errors.Is(e, errEmpty) {
			if f, ok := s.classify(platform, e).(*Failure); ok {
				f.Log = errors.Join(errs...).Error()
				return nil, f
			}
			return nil, e
		}
	}
	return nil, &Failure{"unknown", "Keine Engine hat passende Dateien geliefert.", errors.Join(errs...).Error()}
}

var errEmpty = errors.New("keine passenden Dateien erhalten")

// check catches engines that "succeed" with the wrong thing, such as only the
// soundtrack of a photo post.
func check(r *Result, o store.Options) error {
	if o.Mode == "audio" {
		if slices.ContainsFunc(r.Files, func(f File) bool { return f.Kind != "image" }) {
			return nil
		}
	} else if slices.ContainsFunc(r.Files, func(f File) bool { return f.Kind != "audio" }) {
		return nil
	}
	return errEmpty
}

func (s *Service) downloadYtdlp(ctx context.Context, platform, url string, o store.Options, dir string, progress Progress) (*Result, error) {
	r, err := s.common(platform, yt)
	if err != nil {
		return nil, err
	}
	defer r.cleanup()
	args := append(r.args, "--no-playlist", "--newline", "--write-info-json", "--write-thumbnail", "--convert-thumbnails", "jpg",
		"--no-mtime", "--concurrent-fragments", "4", "--match-filters", "!is_live & live_status!=?is_upcoming",
		"--progress-template", "download:@%(progress._percent_str)s|%(progress._speed_str)s",
		"-o", "%(playlist_index&{:03d}_|)s%(id).80s.%(ext)s", "-o", "infojson:info_%(id).80s")
	args = append(args, formatArgs(o)...)
	_, err = s.Engines.Run(ctx, yt, dir, func(l string) {
		if p, ok := strings.CutPrefix(l, "@"); ok && progress != nil {
			pct, speed, _ := strings.Cut(p, "|")
			v, _ := strconv.ParseFloat(strings.TrimSuffix(strings.TrimSpace(pct), "%"), 64)
			progress(v, strings.TrimSpace(speed))
		}
	}, append(args, "--", url)...)
	if err != nil {
		return nil, err
	}
	res := &Result{URL: url}
	var infos []*ytInfo
	names, _ := filepath.Glob(filepath.Join(dir, "*.info.json"))
	for _, p := range names {
		var i ytInfo
		if b, err := os.ReadFile(p); err == nil && json.Unmarshal(b, &i) == nil {
			infos = append(infos, &i)
		}
		os.Remove(p)
	}
	if len(infos) == 0 {
		return nil, &Failure{"live", "Livestream oder Premiere, noch nicht verfügbar.", ""}
	}
	// Multi-part posts have one info per part plus one for the playlist.
	i := infos[0]
	for _, x := range infos {
		if x.Type == "playlist" {
			i = x
		} else if i.Type != "playlist" && i.Uploader == "" {
			i = x
		}
	}
	res.ExtID, res.Title, res.Description, res.PublishedAt = i.ID, i.Title, i.Description, i.published()
	res.Creator = i.creator(platform)
	if res.Creator.Key == "" || res.PublishedAt == 0 {
		for _, x := range infos {
			if res.Creator.Key == "" {
				res.Creator = x.creator(platform)
			}
			res.PublishedAt = max(res.PublishedAt, x.published())
		}
	}
	if platform == Other && i.ExtractorKey != "" {
		res.ExtID = strings.ToLower(i.ExtractorKey) + ":" + i.ID
	}
	if platform != YouTube && res.Description != "" {
		res.Title = Short(res.Description)
	}
	if err := collect(ctx, dir, res); err != nil {
		return nil, err
	}
	// Next to a video or track a picture is only its cover.
	if slices.ContainsFunc(res.Files, func(f File) bool { return f.Kind != "image" }) {
		res.Files = slices.DeleteFunc(res.Files, func(f File) bool {
			if f.Kind == "image" && res.Thumb == "" {
				res.Thumb = f.Path
			}
			return f.Kind == "image"
		})
	} else {
		res.Files = nil
	}
	return res, nil
}

func formatArgs(o store.Options) []string {
	if o.Mode == "audio" {
		a := []string{"-f", "ba/b", "-x", "--embed-metadata"}
		if o.AudioFormat != "best" {
			a = append(a, "--audio-format", o.AudioFormat, "--audio-quality", "0")
		}
		return a
	}
	f := "bv*+ba/b"
	if o.Mode == "mute" {
		f = "bv*/b"
	}
	var sort []string
	if o.Codec == "compat" {
		sort = append(sort, "vcodec:h264")
	}
	if o.Quality != "max" {
		sort = append(sort, "res:"+o.Quality)
	}
	if o.Codec == "compat" {
		sort = append(sort, "acodec:aac")
	}
	a := []string{"-f", f, "--merge-output-format", "mp4", "--remux-video", "webm>mp4/mkv>mp4/mov>mp4"}
	if len(sort) > 0 {
		a = append(a, "-S", strings.Join(sort, ","))
	}
	return a
}

func (s *Service) downloadGallery(ctx context.Context, platform, url string, o store.Options, dir string, progress Progress) (*Result, error) {
	r, err := s.common(platform, gd)
	if err != nil {
		return nil, err
	}
	defer r.cleanup()
	args := append(r.args, "-D", dir, "--write-metadata", "--no-mtime", "-f", "{num:>03}.{extension}", "--", url)
	if progress != nil {
		progress(0, "")
	}
	if _, err := s.Engines.Run(ctx, gd, dir, func(string) {}, args...); err != nil {
		return nil, err
	}
	res := &Result{URL: url}
	metas, _ := filepath.Glob(filepath.Join(dir, "*.json"))
	for _, p := range metas {
		b, err := os.ReadFile(p)
		os.Remove(p)
		var m map[string]any
		if err != nil || res.ExtID != "" || json.Unmarshal(b, &m) != nil {
			continue
		}
		g := galleryPost(platform, m)
		res.ExtID, res.Title, res.Description, res.PublishedAt = g.ExtID, g.Title, g.Description, g.PublishedAt
		res.Creator = g.Creator
	}
	if res.ExtID == "" {
		return nil, errEmpty
	}
	return res, collect(ctx, dir, res)
}

type post struct {
	ExtID, URL, Title, Description string
	Creator                        store.Creator
	PublishedAt                    int64
}

// galleryPost maps gallery-dl metadata to a post.
func galleryPost(platform string, m map[string]any) (p post) {
	str := func(m map[string]any, keys ...string) string {
		for _, k := range keys {
			switch v := m[k].(type) {
			case string:
				if v != "" {
					return v
				}
			case float64:
				return strconv.FormatFloat(v, 'f', -1, 64)
			}
		}
		return ""
	}
	sub := func(keys ...string) map[string]any {
		for _, k := range keys {
			if v, ok := m[k].(map[string]any); ok {
				return v
			}
		}
		return map[string]any{}
	}
	switch platform {
	case Instagram:
		p.ExtID, p.URL = str(m, "post_shortcode"), str(m, "post_url")
		p.Creator.Handle, p.Creator.Name, p.Description = str(m, "username"), str(m, "fullname"), str(m, "description")
		p.Creator.URL = "https://www.instagram.com/" + p.Creator.Handle + "/"
		if t := str(m, "type"); t == "story" || t == "highlight" || strings.Contains(p.URL, "/stories/") {
			// All stories of a user share one post id; the file is the item.
			id := str(m, "media_id")
			p.ExtID, p.URL = "", ""
			if id != "" && p.Creator.Handle != "" {
				p.ExtID = "story_" + id
				p.URL = "https://www.instagram.com/stories/" + p.Creator.Handle + "/" + id + "/"
				p.Description = "Story"
			}
		} else if p.ExtID != "" {
			p.URL = "https://www.instagram.com/p/" + p.ExtID + "/"
		}
	case TikTok:
		a := sub("author")
		p.ExtID, p.Creator.Handle, p.Creator.Name = str(m, "id"), str(a, "uniqueId"), str(a, "nickname")
		if p.Creator.Handle == "" {
			p.Creator.Handle = str(m, "user")
		}
		p.Description = str(m, "desc", "title")
		p.Creator.URL = "https://www.tiktok.com/@" + p.Creator.Handle
		p.URL = p.Creator.URL + "/video/" + p.ExtID
	default:
		a := sub("author", "user", "owner")
		p.ExtID = str(m, "tweet_id", "post_id", "id", "filename")
		if p.ExtID != "" {
			p.ExtID = str(m, "category") + ":" + p.ExtID
		}
		p.Creator.Handle = str(a, "name", "username", "id")
		p.Creator.Name = str(a, "nick", "display_name", "fullname", "name")
		if p.Creator.Handle == "" {
			p.Creator.Handle = str(m, "username", "user", "author", "uploader", "category")
			p.Creator.Name = p.Creator.Handle
		}
		p.Description = str(m, "content", "description", "title", "caption")
	}
	p.Creator.Key = p.Creator.Handle
	p.Title = Short(p.Description)
	for _, k := range []string{"date", "post_date"} {
		if t, err := time.Parse("2006-01-02 15:04:05", str(m, k)); err == nil {
			p.PublishedAt = t.Unix()
			break
		}
	}
	return p
}

// Short cuts text to a one-line title.
func Short(s string) string {
	s = strings.TrimSpace(s)
	if l, _, ok := strings.Cut(s, "\n"); ok {
		s = strings.TrimSpace(l)
	}
	if r := []rune(s); len(r) > 200 {
		s = string(r[:199]) + "…"
	}
	return s
}

var types = map[string][2]string{
	".mp4": {"video", "video/mp4"}, ".m4v": {"video", "video/mp4"}, ".webm": {"video", "video/webm"}, ".mkv": {"video", "video/x-matroska"},
	".mov": {"video", "video/quicktime"}, ".jpg": {"image", "image/jpeg"}, ".jpeg": {"image", "image/jpeg"}, ".png": {"image", "image/png"},
	".webp": {"image", "image/webp"}, ".avif": {"image", "image/avif"}, ".heic": {"image", "image/heic"}, ".gif": {"image", "image/gif"},
	".mp3": {"audio", "audio/mpeg"}, ".m4a": {"audio", "audio/mp4"}, ".aac": {"audio", "audio/aac"}, ".opus": {"audio", "audio/ogg"},
	".ogg": {"audio", "audio/ogg"}, ".wav": {"audio", "audio/wav"}, ".flac": {"audio", "audio/flac"},
}

// collect probes the media files in dir, in name order.
func collect(ctx context.Context, dir string, res *Result) error {
	es, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, e := range es {
		t, ok := types[strings.ToLower(filepath.Ext(e.Name()))]
		if !ok || e.IsDir() {
			continue
		}
		f := File{Path: filepath.Join(dir, e.Name()), Kind: t[0], Mime: t[1]}
		if err := f.probe(ctx); err != nil {
			return fmt.Errorf("Datei beschädigt (%s): %w", e.Name(), err)
		}
		res.Files = append(res.Files, f)
	}
	return nil
}

func (f *File) probe(ctx context.Context) error {
	st, err := os.Stat(f.Path)
	if err != nil {
		return err
	}
	f.Size = st.Size()
	out, err := exec.CommandContext(ctx, "ffprobe", "-v", "error", "-show_entries",
		"stream=codec_type,width,height:stream_disposition=attached_pic:stream_side_data=rotation:format=duration", "-of", "json", f.Path).Output()
	if err != nil {
		if f.Kind == "image" { // e.g. HEIC, which older ffmpeg builds cannot read
			return nil
		}
		return errors.New("ffprobe kann die Datei nicht lesen")
	}
	var d struct {
		Streams []struct {
			Type        string `json:"codec_type"`
			Width       int
			Height      int
			Disposition struct {
				Pic int `json:"attached_pic"`
			}
			Side []struct {
				Rotation float64
			} `json:"side_data_list"`
		}
		Format struct{ Duration string }
	}
	if err := json.Unmarshal(out, &d); err != nil {
		return err
	}
	video := false
	for _, s := range d.Streams {
		if s.Type == "video" && s.Disposition.Pic == 0 && !video {
			video = true
			f.Width, f.Height = s.Width, s.Height
			for _, r := range s.Side {
				if int(r.Rotation)%180 != 0 {
					f.Width, f.Height = f.Height, f.Width
				}
			}
		}
	}
	if f.Kind == "video" && !video {
		f.Kind, f.Mime = "audio", "audio/mp4"
	}
	if f.Kind != "image" {
		f.Duration, _ = strconv.ParseFloat(d.Format.Duration, 64)
	}
	return nil
}

// convert applies the mode to files the engine could not deliver that way.
func convert(ctx context.Context, res *Result, o store.Options, dir string) error {
	switch o.Mode {
	case "audio":
		res.Files = slices.DeleteFunc(res.Files, func(f File) bool { return f.Kind == "image" })
		for i, f := range res.Files {
			if f.Kind != "video" {
				continue
			}
			out, codec := filepath.Join(dir, fmt.Sprintf("audio%d.m4a", i)), []string{"-c:a", "aac", "-b:a", "192k"}
			if o.AudioFormat == "mp3" {
				out, codec = filepath.Join(dir, fmt.Sprintf("audio%d.mp3", i)), []string{"-c:a", "libmp3lame", "-q:a", "0"}
			}
			if err := ffmpeg(ctx, append(append([]string{"-i", f.Path, "-vn"}, codec...), out)...); err != nil {
				return err
			}
			t := types[filepath.Ext(out)]
			n := File{Path: out, Kind: t[0], Mime: t[1]}
			if err := n.probe(ctx); err != nil {
				return err
			}
			res.Files[i] = n
		}
	case "mute":
		res.Files = slices.DeleteFunc(res.Files, func(f File) bool { return f.Kind == "audio" })
		for i, f := range res.Files {
			if f.Kind != "video" {
				continue
			}
			out := filepath.Join(dir, fmt.Sprintf("mute%d%s", i, filepath.Ext(f.Path)))
			if err := ffmpeg(ctx, "-i", f.Path, "-an", "-c", "copy", "-movflags", "+faststart", out); err != nil {
				return err
			}
			res.Files[i].Path = out
			if err := res.Files[i].probe(ctx); err != nil {
				return err
			}
		}
	}
	return nil
}

func ffmpeg(ctx context.Context, args ...string) error {
	out, err := exec.CommandContext(ctx, "ffmpeg", append([]string{"-nostdin", "-v", "error", "-y"}, args...)...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("ffmpeg: %s", strings.TrimSpace(string(out[:min(len(out), 400)])))
	}
	return nil
}

// Thumbnail writes a small JPEG preview to dst.
func Thumbnail(ctx context.Context, res *Result, dst string) error {
	const scale = "scale='min(540,iw)':-2"
	var first *File
	for i := range res.Files {
		if res.Files[i].Kind != "audio" {
			first = &res.Files[i]
			break
		}
	}
	if res.Thumb != "" {
		t := File{Path: res.Thumb, Kind: "image"}
		t.probe(ctx)
		// YouTube pads the covers of Shorts to landscape; use a frame instead.
		if first == nil || (t.Width > t.Height) == (first.Width > first.Height) {
			if ffmpeg(ctx, "-i", res.Thumb, "-vf", scale, "-frames:v", "1", "-q:v", "4", "-f", "mjpeg", dst) == nil {
				return nil
			}
		}
	}
	if first == nil {
		return errors.New("no picture")
	}
	if first.Kind == "video" {
		at := strconv.FormatFloat(min(1, first.Duration/3), 'f', 2, 64)
		return ffmpeg(ctx, "-ss", at, "-i", first.Path, "-vf", scale, "-frames:v", "1", "-q:v", "4", "-f", "mjpeg", dst)
	}
	return ffmpeg(ctx, "-i", first.Path, "-vf", scale, "-frames:v", "1", "-q:v", "4", "-f", "mjpeg", dst)
}
