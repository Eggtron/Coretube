package platform

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/eggtron/coretube/internal/store"
)

type Entry struct {
	ID          string `json:"id"`
	URL         string `json:"url"`
	Title       string `json:"title"`
	PublishedAt int64  `json:"published_at"`
	Members     bool   `json:"-"`
	Upcoming    bool   `json:"-"` // live or scheduled: look again later
}

type Listing struct {
	Creator   store.Creator
	Title     string    // of the list itself, e.g. a playlist
	AvatarURL string    `json:"avatar_url"`
	Tabs      [][]Entry `json:"-"` // newest first, one list per tab
}

var absentTab = regexp.MustCompile(`does not have an? .*tab|has no videos`)

// List fetches the newest entries of a profile or playlist, per tab. It fails
// if any existing tab fails (limit 0 reads everything), so a caller never mistakes a gap for "nothing new".
func (s *Service) List(ctx context.Context, platform, kind, url string, tabs []string, limit int) (*Listing, error) {
	timeout := 4 * time.Minute
	if limit == 0 {
		timeout = 45 * time.Minute
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	urls := []string{url}
	if kind == "profile" && len(Get(platform).Tabs) > 0 {
		urls = nil
		for _, t := range tabs {
			switch {
			case platform == Instagram && t == "stories":
				h := strings.Trim(strings.TrimPrefix(url, "https://www.instagram.com/"), "/")
				urls = append(urls, "https://www.instagram.com/stories/"+h+"/")
			default:
				urls = append(urls, strings.TrimSuffix(url, "/")+"/"+t)
			}
		}
	}
	var first error
	for _, eng := range s.Config(platform).ListEngines {
		res := &Listing{}
		var err error
		for _, u := range urls {
			var part *Listing
			if eng == gd {
				part, err = s.listGallery(ctx, platform, u, limit)
			} else {
				part, err = s.listYtdlp(ctx, platform, u, limit)
			}
			if err != nil {
				if absentTab.MatchString(err.Error()) && len(urls) > 1 {
					err = nil
					continue
				}
				break
			}
			if res.Creator.Key == "" {
				res.Creator, res.Title, res.AvatarURL = part.Creator, part.Title, part.AvatarURL
			}
			res.Tabs = append(res.Tabs, part.Tabs...)
		}
		if err == nil {
			return res, nil
		}
		if first == nil {
			first = err
		}
		if ctx.Err() != nil {
			break
		}
	}
	if first == nil {
		first = errors.New("keine Engine eingerichtet")
	}
	return nil, s.classify(platform, first)
}

type ytInfo struct {
	ID           string  `json:"id"`
	Type         string  `json:"_type"`
	Title        string  `json:"title"`
	Description  string  `json:"description"`
	URL          string  `json:"url"`
	WebpageURL   string  `json:"webpage_url"`
	Channel      string  `json:"channel"`
	ChannelID    string  `json:"channel_id"`
	ChannelURL   string  `json:"channel_url"`
	Uploader     string  `json:"uploader"`
	UploaderID   string  `json:"uploader_id"`
	UploaderURL  string  `json:"uploader_url"`
	Timestamp    float64 `json:"timestamp"`
	UploadDate   string  `json:"upload_date"`
	LiveStatus   string  `json:"live_status"`
	Availability string  `json:"availability"`
	ExtractorKey string  `json:"extractor_key"`
	Thumbnails   []struct {
		ID  string `json:"id"`
		URL string `json:"url"`
	} `json:"thumbnails"`
	Entries []*ytInfo `json:"entries"`
}

// creator maps yt-dlp's per-site use of channel/uploader to handle and name.
func (i *ytInfo) creator(platform string) store.Creator {
	var key, handle, name, url string
	switch platform {
	case YouTube:
		// The handle is not always reported, the channel id is.
		key, handle, name, url = i.ChannelID, i.UploaderID, i.Channel, i.UploaderURL
		if url == "" {
			url = i.ChannelURL
		}
	case TikTok:
		handle, name, url = i.Uploader, i.Channel, i.UploaderURL
	case Instagram:
		handle, name = i.Channel, i.Uploader
		if handle != "" {
			url = "https://www.instagram.com/" + handle + "/"
		}
	default:
		handle, name, url = i.UploaderID, i.Uploader, i.UploaderURL
		if handle == "" {
			handle = i.Uploader
		}
		if handle == "" {
			handle, name = i.ChannelID, i.Channel
		}
	}
	if key == "" {
		key = handle
	}
	return store.Creator{Key: key, Handle: handle, Name: name, URL: url}
}

func (i *ytInfo) published() int64 {
	if i.Timestamp > 0 {
		return int64(i.Timestamp)
	}
	if t, err := time.Parse("20060102", i.UploadDate); err == nil {
		return t.Unix()
	}
	return 0
}

func (s *Service) listYtdlp(ctx context.Context, platform, url string, limit int) (*Listing, error) {
	r, err := s.common(platform, yt)
	if err != nil {
		return nil, err
	}
	defer r.cleanup()
	args := append(r.args, "--flat-playlist", "-J",
		"--compat-options", "no-youtube-unavailable-videos", "--extractor-args", "youtubetab:approximate_date")
	if limit > 0 {
		args = append(args, "--playlist-end", fmt.Sprint(limit))
	}
	args = append(args, "--", url)
	out, err := s.Engines.Run(ctx, yt, s.TmpDir, nil, args...)
	if err != nil {
		return nil, err
	}
	return parseYtdlp(platform, out)
}

func parseYtdlp(platform string, out []byte) (*Listing, error) {
	var d ytInfo
	if err := json.Unmarshal(out, &d); err != nil {
		return nil, errors.New("Antwort der Engine nicht lesbar")
	}
	if d.Type != "playlist" {
		return nil, errors.New("Unter dieser Adresse gibt es keine Liste")
	}
	l := &Listing{Title: d.Title}
	src := &d
	if platform == TikTok && len(d.Entries) > 0 && d.Entries[0] != nil {
		src = d.Entries[0]
	}
	l.Creator = src.creator(platform)
	for _, t := range d.Thumbnails {
		if t.ID == "avatar_uncropped" || (strings.Contains(t.URL, "=s900-c") && l.AvatarURL == "") {
			l.AvatarURL = strings.TrimSuffix(t.URL, "=s0")
			if l.AvatarURL != t.URL {
				l.AvatarURL += "=s240"
			}
		}
	}
	tab := []Entry{}
	for _, e := range d.Entries {
		if e == nil || e.ID == "" || e.URL == "" {
			continue
		}
		u := e.URL
		if t, err := Resolve(u); err == nil && t.Platform == platform {
			u = t.URL
		}
		title := e.Title
		if platform != YouTube && e.Description != "" {
			title = e.Description
		}
		tab = append(tab, Entry{ID: e.ID, URL: u, Title: Short(title), PublishedAt: e.published(),
			Members: e.Availability == "subscriber_only", Upcoming: e.LiveStatus == "is_live" || e.LiveStatus == "is_upcoming" || e.LiveStatus == "post_live"})
	}
	l.Tabs = [][]Entry{tab}
	return l, nil
}

func (s *Service) listGallery(ctx context.Context, platform, url string, limit int) (*Listing, error) {
	r, err := s.common(platform, gd)
	if err != nil {
		return nil, err
	}
	defer r.cleanup()
	args := r.args
	if platform == TikTok {
		url += "/posts"
	}
	if limit > 0 {
		args = append(args, "-o", fmt.Sprintf("extractor.tiktok.tiktok-range=1-%d", limit),
			"-o", fmt.Sprintf("extractor.instagram.max-posts=%d", limit), "--post-range", fmt.Sprintf("1-%d", limit))
	}
	args = append(args, "-j", "--", url)
	out, err := s.Engines.Run(ctx, gd, s.TmpDir, nil, args...)
	if err != nil {
		return nil, err
	}
	return parseGallery(platform, out)
}

// parseGallery reads gallery-dl's message list: [2, meta] opens a post,
// [3, url, meta] is one of its files.
func parseGallery(platform string, out []byte) (*Listing, error) {
	var msgs [][]json.RawMessage
	if err := json.Unmarshal(out, &msgs); err != nil {
		return nil, errors.New("Antwort der Engine nicht lesbar")
	}
	l := &Listing{}
	tab, have := []Entry{}, map[string]bool{}
	for _, m := range msgs {
		var kind int
		if len(m) < 2 || json.Unmarshal(m[0], &kind) != nil {
			continue
		}
		if kind < 0 { // [-1, {"error": …, "message": …}]
			return nil, errors.New(strings.TrimSpace(string(m[1])))
		}
		if kind != 2 && kind != 3 {
			continue
		}
		var meta map[string]any
		if json.Unmarshal(m[len(m)-1], &meta) != nil {
			continue
		}
		p := galleryPost(platform, meta)
		if p.ExtID == "" || p.URL == "" || have[p.ExtID] {
			continue
		}
		have[p.ExtID] = true
		if l.Creator.Key == "" {
			l.Creator = p.Creator
		}
		tab = append(tab, Entry{ID: p.ExtID, URL: p.URL, Title: p.Title, PublishedAt: p.PublishedAt})
	}
	l.Tabs = [][]Entry{tab}
	return l, nil
}

// Avatar downloads the profile picture into dst using gallery-dl.
func (s *Service) Avatar(ctx context.Context, platform, handle, dst string) error {
	var url string
	switch platform {
	case TikTok:
		url = "https://www.tiktok.com/@" + handle + "/avatar"
	case Instagram:
		url = "https://www.instagram.com/" + handle + "/avatar/"
	default:
		return errors.New("no avatar source")
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	r, err := s.common(platform, gd)
	if err != nil {
		return err
	}
	defer r.cleanup()
	dir, err := workdir(s.TmpDir, "avatar-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	if _, err := s.Engines.Run(ctx, gd, dir, nil, append(r.args, "-D", dir, "--", url)...); err != nil {
		return err
	}
	files, _ := filepath.Glob(filepath.Join(dir, "*"))
	if len(files) == 0 {
		return errors.New("no avatar")
	}
	return os.Rename(files[0], dst)
}
