package server

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"github.com/eggtron/coretube/internal/platform"
	"github.com/eggtron/coretube/internal/store"
)

type creatorRef struct {
	ID        int64  `json:"id"`
	Platform  string `json:"platform"`
	Handle    string `json:"handle"`
	Name      string `json:"name"`
	URL       string `json:"url"`
	HasAvatar bool   `json:"has_avatar"`
}

type file struct {
	ID     int64  `json:"id"`
	Kind   string `json:"kind"`
	Mime   string `json:"mime"`
	Size   int64  `json:"size"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
	AI     bool   `json:"ai"`
}

type media struct {
	ID           int64       `json:"id"`
	Platform     string      `json:"platform"`
	Kind         string      `json:"kind"`
	Title        string      `json:"title"`
	Description  string      `json:"description"`
	SourceURL    string      `json:"source_url"`
	Duration     float64     `json:"duration"`
	Width        int         `json:"width"`
	Height       int         `json:"height"`
	Size         int64       `json:"size"`
	HasThumb     bool        `json:"has_thumb"`
	PublishedAt  int64       `json:"published_at"`
	DownloadedAt int64       `json:"downloaded_at"`
	Favorite     bool        `json:"favorite"`
	Creator      *creatorRef `json:"creator"`
	Files        []file      `json:"files"`
	Brightness   float64     `json:"brightness"`
	Contrast     float64     `json:"contrast"`
	Sharpness    float64     `json:"sharpness"`
	Clarity      float64     `json:"clarity"`
	Snapshots    int         `json:"snapshots"` // taken from this video
	SnapAt       *float64    `json:"snap_at"`   // set on snapshots
	Parent       *parentRef  `json:"parent"`
}

type parentRef struct {
	ID       int64  `json:"id"`
	Title    string `json:"title"`
	HasThumb bool   `json:"has_thumb"`
}

func (s *Server) listMedia(w http.ResponseWriter, r *http.Request, u *User) (any, error) {
	q := r.URL.Query()
	where, args := []string{"m.user_id=?"}, []any{u.ID}
	and := func(c string, a ...any) { where = append(where, c); args = append(args, a...) }
	if v := q.Get("creator"); v != "" {
		and("m.creator_id=?", v)
	}
	if v := q.Get("platform"); v != "" {
		and("m.platform=?", v)
	}
	// Snapshots stay out of the feed, unless they are asked for or were put
	// somewhere on purpose.
	snaps := q.Get("kind") == "snapshot"
	if v := q.Get("video"); v != "" {
		and("(m.id=? OR m.parent_id=?)", v, v)
	} else if snaps {
		and("m.snap_at IS NOT NULL")
	} else if q.Get("favorite") == "" && q.Get("album") == "" {
		and("m.snap_at IS NULL")
	}
	switch q.Get("kind") {
	case "video":
		and("m.kind='video'")
	case "image":
		and("m.kind IN('image','gallery')")
	case "audio":
		and("m.kind='audio'")
	}
	if q.Get("favorite") != "" {
		and("m.favorite=1")
	}
	if v := q.Get("album"); v != "" {
		and("m.id IN(SELECT media_id FROM album_items WHERE album_id=?)", v)
	}
	if v := strings.TrimSpace(q.Get("q")); v != "" {
		p := "%" + strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`).Replace(v) + "%"
		and(`(m.title LIKE ? ESCAPE '\' OR m.description LIKE ? ESCAPE '\' OR c.name LIKE ? ESCAPE '\' OR c.handle LIKE ? ESCAPE '\')`, p, p, p, p)
	}
	col, dir, cmp := "m.downloaded_at", "DESC", "<"
	if q.Get("sort") == "published" {
		col = "m.published_at"
	} else if snaps {
		col = "coalesce(m.parent_id,0)" // keeps those of one video together
	}
	if q.Get("dir") == "asc" {
		dir, cmp = "ASC", ">"
	}
	if a, b, found := strings.Cut(q.Get("cursor"), "_"); found {
		at, _ := strconv.ParseInt(a, 10, 64)
		id, _ := strconv.ParseInt(b, 10, 64)
		and(fmt.Sprintf("(%s,m.id)%s(?,?)", col, cmp), at, id)
	}
	const limit = 45
	rows, err := s.St.Query(fmt.Sprintf(`SELECT m.id,m.platform,m.kind,m.title,m.description,m.source_url,m.duration,m.width,m.height,m.size,
		m.has_thumb,m.published_at,m.downloaded_at,m.favorite,c.id,c.platform,c.handle,c.name,c.url,c.avatar_at>0,
		m.brightness,m.contrast,m.sharpness,m.clarity,(SELECT count(*) FROM media x WHERE x.parent_id=m.id),m.snap_at,p.id,p.title,p.has_thumb
		FROM media m LEFT JOIN creators c ON c.id=m.creator_id LEFT JOIN media p ON p.id=m.parent_id WHERE %s ORDER BY %s %s,m.id %s LIMIT %d`,
		strings.Join(where, " AND "), col, dir, dir, limit+1), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items, byID, ids := []*media{}, map[int64]*media{}, []any{}
	for rows.Next() {
		m := &media{Files: []file{}}
		var cid sql.NullInt64
		var cp, ch, cn, cu sql.NullString
		var ca, ph sql.NullBool
		var pid sql.NullInt64
		var pt sql.NullString
		if err := rows.Scan(&m.ID, &m.Platform, &m.Kind, &m.Title, &m.Description, &m.SourceURL, &m.Duration, &m.Width, &m.Height, &m.Size,
			&m.HasThumb, &m.PublishedAt, &m.DownloadedAt, &m.Favorite, &cid, &cp, &ch, &cn, &cu, &ca,
			&m.Brightness, &m.Contrast, &m.Sharpness, &m.Clarity, &m.Snapshots, &m.SnapAt, &pid, &pt, &ph); err != nil {
			return nil, err
		}
		if cid.Valid {
			m.Creator = &creatorRef{cid.Int64, cp.String, ch.String, cn.String, cu.String, ca.Bool}
		}
		if pid.Valid {
			m.Parent = &parentRef{pid.Int64, pt.String, ph.Bool}
		}
		items = append(items, m)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	next := ""
	if len(items) > limit {
		items = items[:limit]
		l := items[limit-1]
		at := l.DownloadedAt
		if q.Get("sort") == "published" {
			at = l.PublishedAt
		} else if snaps {
			at = 0
			if l.Parent != nil {
				at = l.Parent.ID
			}
		}
		next = fmt.Sprintf("%d_%d", at, l.ID)
	}
	for _, m := range items {
		byID[m.ID] = m
		ids = append(ids, m.ID)
	}
	if len(ids) > 0 {
		fr, err := s.St.Query("SELECT media_id,id,kind,mime,size,width,height,ai FROM media_files WHERE media_id IN(?"+strings.Repeat(",?", len(ids)-1)+") ORDER BY media_id,idx", ids...)
		if err != nil {
			return nil, err
		}
		defer fr.Close()
		for fr.Next() {
			var mid int64
			var f file
			if err := fr.Scan(&mid, &f.ID, &f.Kind, &f.Mime, &f.Size, &f.Width, &f.Height, &f.AI); err != nil {
				return nil, err
			}
			byID[mid].Files = append(byID[mid].Files, f)
		}
	}
	return map[string]any{"items": items, "next": next}, nil
}

func (s *Server) mediaActions(w http.ResponseWriter, r *http.Request, u *User) (any, error) {
	in, err := body[struct {
		IDs    []int64 `json:"ids"`
		Action string  `json:"action"`
		Album  int64   `json:"album"`
	}](r)
	if err != nil {
		return nil, err
	}
	if in.Action == "delete" {
		// Keep going if the browser leaves, so no half-deleted selection remains.
		return nil, s.Wk.DeleteMedia(context.WithoutCancel(r.Context()), u.ID, in.IDs, true)
	}
	return nil, s.St.Tx(func(tx *sql.Tx) error {
		if strings.HasPrefix(in.Action, "album_") {
			var n int
			if err := tx.QueryRow("SELECT 1 FROM albums WHERE id=? AND user_id=?", in.Album, u.ID).Scan(&n); err != nil {
				return err
			}
		}
		for _, id := range in.IDs {
			var err error
			switch in.Action {
			case "favorite", "unfavorite":
				_, err = tx.Exec("UPDATE media SET favorite=? WHERE id=? AND user_id=?", in.Action == "favorite", id, u.ID)
			case "album_add":
				_, err = tx.Exec("INSERT OR IGNORE INTO album_items SELECT ?,id,? FROM media WHERE id=? AND user_id=?", in.Album, store.Now(), id, u.ID)
			case "album_remove":
				_, err = tx.Exec("DELETE FROM album_items WHERE album_id=? AND media_id=?", in.Album, id)
			default:
				err = bad("Unbekannte Aktion")
			}
			if err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *Server) mediaAlbums(w http.ResponseWriter, r *http.Request, u *User) (any, error) {
	rows, err := s.St.Query("SELECT i.album_id FROM album_items i JOIN albums a ON a.id=i.album_id WHERE i.media_id=? AND a.user_id=?", pathID(r), u.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ids := []int64{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (s *Server) serveFile(w http.ResponseWriter, r *http.Request, u *User) (any, error) {
	var target, key, mime, title, handle string
	var idx, count int
	err := s.St.QueryRow(`SELECT f.storage,f.key,f.mime,f.idx,m.title,coalesce(c.handle,m.platform),(SELECT count(*) FROM media_files WHERE media_id=m.id)
		FROM media_files f JOIN media m ON m.id=f.media_id LEFT JOIN creators c ON c.id=m.creator_id WHERE f.id=? AND m.user_id=?`,
		pathID(r), u.ID).Scan(&target, &key, &mime, &idx, &title, &handle, &count)
	if err != nil {
		return nil, err
	}
	name := ""
	if r.URL.Query().Has("download") {
		t := []rune(strings.TrimSpace(strings.NewReplacer("/", " ", "\\", " ", ":", " ", "\"", "", "\n", " ", "*", "", "?", "", "<", "", ">", "", "|", " ").Replace(title)))
		if len(t) > 70 {
			t = t[:70]
		}
		name = strings.TrimSpace(strings.TrimPrefix(handle, "@") + " - " + string(t))
		if count > 1 {
			name += fmt.Sprintf(" (%d)", idx+1)
		}
		if i := strings.LastIndex(key, "."); i >= 0 {
			name += key[i:]
		}
	}
	s.Fs.Serve(w, r, target, key, mime, name, r.URL.Query().Has("proxy"))
	return raw{}, nil
}

func (s *Server) serveThumb(w http.ResponseWriter, r *http.Request, u *User) (any, error) {
	var id int64
	if err := s.St.QueryRow("SELECT id FROM media WHERE id=? AND user_id=? AND has_thumb=1", pathID(r), u.ID).Scan(&id); err != nil {
		return nil, err
	}
	w.Header().Set("Cache-Control", "private, max-age=604800")
	http.ServeFile(w, r, s.Wk.ThumbPath(id))
	return raw{}, nil
}

func (s *Server) serveAvatar(w http.ResponseWriter, r *http.Request, u *User) (any, error) {
	var id int64
	if err := s.St.QueryRow("SELECT id FROM creators WHERE id=? AND user_id=? AND avatar_at>0", pathID(r), u.ID).Scan(&id); err != nil {
		return nil, err
	}
	w.Header().Set("Cache-Control", "private, max-age=86400")
	http.ServeFile(w, r, s.Wk.AvatarPath(id))
	return raw{}, nil
}

func (s *Server) listCreators(w http.ResponseWriter, r *http.Request, u *User) (any, error) {
	type row struct {
		creatorRef
		Count          int    `json:"count"`
		Snapshots      int    `json:"snapshots"`
		Latest         int64  `json:"latest"`
		SubscriptionID *int64 `json:"subscription_id"`
	}
	rows, err := s.St.Query(`SELECT c.id,c.platform,c.handle,c.name,c.url,c.avatar_at>0,count(*) FILTER(WHERE m.snap_at IS NULL),count(m.snap_at),coalesce(max(m.downloaded_at) FILTER(WHERE m.snap_at IS NULL),0) latest,
		(SELECT id FROM subscriptions s WHERE s.creator_id=c.id LIMIT 1)
		FROM creators c JOIN media m ON m.creator_id=c.id WHERE c.user_id=? GROUP BY c.id ORDER BY latest DESC`, u.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []row{}
	for rows.Next() {
		var x row
		if err := rows.Scan(&x.ID, &x.Platform, &x.Handle, &x.Name, &x.URL, &x.HasAvatar, &x.Count, &x.Snapshots, &x.Latest, &x.SubscriptionID); err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

func (s *Server) listAlbums(w http.ResponseWriter, r *http.Request, u *User) (any, error) {
	type album struct {
		ID     int64   `json:"id"`
		Name   string  `json:"name"`
		Count  int     `json:"count"`
		Covers []int64 `json:"covers"`
	}
	covers := func(q string, args ...any) ([]int64, error) {
		rows, err := s.St.Query(q, args...)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		ids := []int64{}
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				return nil, err
			}
			ids = append(ids, id)
		}
		return ids, rows.Err()
	}
	rows, err := s.St.Query("SELECT id,name,(SELECT count(*) FROM album_items WHERE album_id=albums.id) FROM albums WHERE user_id=? ORDER BY name COLLATE NOCASE", u.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	albums := []*album{}
	for rows.Next() {
		a := &album{}
		if err := rows.Scan(&a.ID, &a.Name, &a.Count); err != nil {
			return nil, err
		}
		albums = append(albums, a)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for _, a := range albums {
		if a.Covers, err = covers("SELECT m.id FROM album_items i JOIN media m ON m.id=i.media_id WHERE i.album_id=? AND m.has_thumb=1 ORDER BY i.added_at DESC LIMIT 4", a.ID); err != nil {
			return nil, err
		}
	}
	fav := &album{Name: "Favoriten"}
	if err := s.St.QueryRow("SELECT count(*) FROM media WHERE user_id=? AND favorite=1", u.ID).Scan(&fav.Count); err != nil {
		return nil, err
	}
	fav.Covers, err = covers("SELECT id FROM media WHERE user_id=? AND favorite=1 AND has_thumb=1 ORDER BY downloaded_at DESC LIMIT 4", u.ID)
	return map[string]any{"favorites": fav, "albums": albums}, err
}

func (s *Server) saveAlbum(w http.ResponseWriter, r *http.Request, u *User) (any, error) {
	in, err := body[struct{ Name string }](r)
	if err != nil {
		return nil, err
	}
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || len([]rune(in.Name)) > 80 {
		return nil, bad("Bitte einen Namen mit höchstens 80 Zeichen angeben")
	}
	id := pathID(r)
	if id == 0 {
		err = s.St.QueryRow("INSERT INTO albums(user_id,name,created_at) VALUES(?,?,?) RETURNING id", u.ID, in.Name, store.Now()).Scan(&id)
	} else {
		err = s.St.QueryRow("UPDATE albums SET name=? WHERE id=? AND user_id=? RETURNING id", in.Name, id, u.ID).Scan(&id)
	}
	return map[string]any{"id": id, "name": in.Name}, err
}

func (s *Server) deleteAlbum(w http.ResponseWriter, r *http.Request, u *User) (any, error) {
	_, err := s.St.Exec("DELETE FROM albums WHERE id=? AND user_id=?", pathID(r), u.ID)
	return nil, err
}

// --- Links, jobs, subscriptions ---

func resolve(text string) (*platform.Target, error) {
	t, err := platform.Resolve(text)
	if err != nil {
		return nil, bad(err.Error())
	}
	return t, nil
}

func (s *Server) resolve(w http.ResponseWriter, r *http.Request, u *User) (any, error) {
	in, err := body[struct{ Text string }](r)
	if err != nil {
		return nil, err
	}
	t, err := resolve(in.Text)
	if err != nil {
		return nil, err
	}
	d := platform.Get(t.Platform)
	out := struct {
		*platform.Target
		PlatformName string         `json:"platform_name"`
		Tabs         []platform.Tab `json:"tabs"`
		DefaultTabs  []string       `json:"default_tabs"`
		Subscribed   bool           `json:"subscribed"`
		Downloaded   bool           `json:"downloaded"`
	}{Target: t, PlatformName: d.Name, Tabs: []platform.Tab{}, DefaultTabs: []string{}}
	if t.Kind == "profile" && d.Tabs != nil {
		out.Tabs, out.DefaultTabs = d.Tabs, d.DefaultTabs
	}
	err = s.St.QueryRow(`SELECT EXISTS(SELECT 1 FROM subscriptions WHERE user_id=?1 AND url=?2 COLLATE NOCASE),
		EXISTS(SELECT 1 FROM media WHERE user_id=?1 AND platform=?3 AND ext_id=?4 AND ?4<>'')`, u.ID, t.URL, t.Platform, t.ExtID).Scan(&out.Subscribed, &out.Downloaded)
	return out, err
}

func (s *Server) status(w http.ResponseWriter, r *http.Request, u *User) (any, error) {
	var active, failed, subErrors int
	var latest int64
	err := s.St.QueryRow(`SELECT (SELECT count(*) FROM jobs WHERE user_id=?1 AND status IN('queued','running')),
		(SELECT count(*) FROM jobs WHERE user_id=?1 AND status='failed'),
		(SELECT count(*) FROM subscriptions WHERE user_id=?1 AND enabled=1 AND last_error<>''),
		(SELECT coalesce(max(id),0) FROM media WHERE user_id=?1 AND snap_at IS NULL)`, u.ID).Scan(&active, &failed, &subErrors, &latest)
	return map[string]any{"active": active, "failed": failed, "sub_errors": subErrors, "latest": latest}, err
}

func (s *Server) listJobs(w http.ResponseWriter, r *http.Request, u *User) (any, error) {
	jobs, err := s.St.Jobs(`id IN (SELECT id FROM (SELECT id FROM jobs WHERE user_id=?1 AND status IN('running','queued') ORDER BY status DESC,subscription_id IS NOT NULL,priority DESC,id LIMIT 200)
		UNION SELECT id FROM (SELECT id FROM jobs WHERE user_id=?1 AND status='failed' ORDER BY finished_at DESC LIMIT 100)
		UNION SELECT id FROM (SELECT id FROM jobs WHERE user_id=?1 AND status='done' ORDER BY finished_at DESC LIMIT 50))
		ORDER BY CASE status WHEN 'running' THEN 0 WHEN 'queued' THEN 1 ELSE 2 END, finished_at DESC, subscription_id IS NOT NULL, priority DESC, id`, u.ID)
	if err != nil {
		return nil, err
	}
	s.Wk.Live(jobs)
	return jobs, nil
}

type queueStats struct {
	Platform string `json:"platform"`
	Running  int    `json:"running"`
	Waiting  int    `json:"waiting"`
	Later    int    `json:"later"`  // of those waiting, for another attempt
	Paused   int64  `json:"paused"` // until when the platform gets a break, or 0
	ETA      int64  `json:"eta"`    // seconds at the pace of the last hour, 0 if unknown
}

// jobStats sums up the queue, which can be far longer than the list shows.
func (s *Server) jobStats(w http.ResponseWriter, r *http.Request, u *User) (any, error) {
	now := store.Now()
	var out struct {
		Failed int           `json:"failed"`
		Held   int           `json:"held"` // by stopped subscriptions
		Done   int           `json:"done"` // in the last 24 hours
		Size   int64         `json:"size"`
		Queues []*queueStats `json:"queues"`
	}
	out.Queues = []*queueStats{}
	// Counted from the media, as the list of finished jobs can be cleared.
	const loaded = "FROM media WHERE user_id=? AND downloaded_at>? AND snap_at IS NULL AND ext_id NOT LIKE 'upload\\_%' ESCAPE '\\'"
	if err := s.St.QueryRow("SELECT count(*),coalesce(sum(size),0) "+loaded, u.ID, now-24*3600).Scan(&out.Done, &out.Size); err != nil {
		return nil, err
	}
	if err := s.St.QueryRow("SELECT count(*) FROM jobs WHERE user_id=? AND status='held'", u.ID).Scan(&out.Held); err != nil {
		return nil, err
	}
	type pace struct{ n, since int64 }
	paces := map[string]pace{}
	rows, err := s.St.Query("SELECT platform,count(*),min(downloaded_at) "+loaded+" GROUP BY platform", u.ID, now-3600)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var p string
		var v pace
		if err := rows.Scan(&p, &v.n, &v.since); err != nil {
			return nil, err
		}
		paces[p] = v
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	q, err := s.St.Query(`SELECT platform,sum(status='running'),sum(status='queued'),sum(status='queued' AND next_attempt>?),sum(status='failed')
		FROM jobs WHERE user_id=? AND status NOT IN('done','held') GROUP BY platform ORDER BY 3 DESC,platform`, now, u.ID)
	if err != nil {
		return nil, err
	}
	defer q.Close()
	for q.Next() {
		var x queueStats
		var failed int
		if err := q.Scan(&x.Platform, &x.Running, &x.Waiting, &x.Later, &failed); err != nil {
			return nil, err
		}
		out.Failed += failed
		if x.Running+x.Waiting == 0 {
			continue
		}
		if x.Running == 0 {
			x.Paused = s.Wk.Paused(x.Platform)
		}
		// The first download only marks the start, so it takes three to tell.
		if v := paces[x.Platform]; v.n >= 3 {
			x.ETA = int64(x.Running+x.Waiting) * max(1, now-v.since) / (v.n - 1)
		}
		out.Queues = append(out.Queues, &x)
	}
	return out, q.Err()
}

func (s *Server) addJob(w http.ResponseWriter, r *http.Request, u *User) (any, error) {
	in, err := body[struct {
		Text string
		store.Options
	}](r)
	if err != nil {
		return nil, err
	}
	t, err := resolve(in.Text)
	if err != nil {
		return nil, err
	}
	if t.Kind != "item" {
		return nil, bad("Das ist ein Profil oder eine Playlist. Bitte abonnieren.")
	}
	if err := in.Normalize(); err != nil {
		return nil, bad(err.Error())
	}
	id, added, err := s.St.AddJob(&store.Job{UserID: u.ID, Platform: t.Platform, URL: t.URL, Options: in.Options})
	return map[string]any{"id": id, "added": added}, err
}

func (s *Server) deleteJob(w http.ResponseWriter, r *http.Request, u *User) (any, error) {
	return nil, s.Wk.Remove(u.ID, pathID(r))
}

func (s *Server) retryJob(w http.ResponseWriter, r *http.Request, u *User) (any, error) {
	_, err := s.St.Exec("UPDATE jobs SET status='queued',attempts=0,next_attempt=0,error='' WHERE id=? AND user_id=? AND status IN('failed','queued')", pathID(r), u.ID)
	return nil, err
}

func (s *Server) clearJobs(w http.ResponseWriter, r *http.Request, u *User) (any, error) {
	in, err := body[struct{ Status string }](r)
	if err != nil {
		return nil, err
	}
	switch in.Status {
	case "done", "failed":
		_, err = s.St.Exec("DELETE FROM jobs WHERE user_id=? AND status=?", u.ID, in.Status)
	case "retry_failed":
		_, err = s.St.Exec("UPDATE jobs SET status='queued',attempts=0,next_attempt=0,error='' WHERE user_id=? AND status='failed'", u.ID)
	default:
		err = bad("Unbekannter Status")
	}
	return nil, err
}

func (s *Server) listSubs(w http.ResponseWriter, r *http.Request, u *User) (any, error) {
	subs, err := s.St.Subscriptions("s.user_id=? ORDER BY s.name COLLATE NOCASE", u.ID)
	if err != nil {
		return nil, err
	}
	for _, x := range subs {
		x.Checking = s.Wk.Checking(x.ID)
	}
	return map[string]any{"subscriptions": subs, "tabs": tabNames()}, nil
}

func tabNames() map[string][]platform.Tab {
	m := map[string][]platform.Tab{}
	for _, d := range platform.Defaults {
		if d.Tabs != nil {
			m[d.ID] = d.Tabs
		}
	}
	return m
}

type subInput struct {
	Text        string   `json:"text"`
	Name        string   `json:"name"`
	Enabled     bool     `json:"enabled"`
	IntervalMin int      `json:"interval_min"`
	Tabs        []string `json:"tabs"`
	store.Options
	TitleRegex  string `json:"title_regex"`
	SkipMembers bool   `json:"skip_members"`
	Backfill    int    `json:"backfill"`
}

func (in *subInput) check(platformID, kind string) error {
	in.Name = strings.TrimSpace(in.Name)
	if len([]rune(in.Name)) > 120 {
		return bad("Der Name ist zu lang")
	}
	if in.IntervalMin < 5 || in.IntervalMin > 43200 {
		return bad("Das Intervall muss zwischen 5 Minuten und 30 Tagen liegen")
	}
	if in.Backfill < store.BackfillAll || in.Backfill > 500 {
		return bad("Es können höchstens 500 ältere Beiträge geladen werden")
	}
	if err := in.Normalize(); err != nil {
		return bad(err.Error())
	}
	if _, err := regexp.Compile(in.TitleRegex); err != nil {
		return bad("Der Titelfilter ist kein gültiger regulärer Ausdruck")
	}
	d := platform.Get(platformID)
	if err := d.ValidTabs(in.Tabs); err != nil {
		return bad(err.Error())
	}
	if kind == "profile" && len(d.Tabs) > 0 && len(in.Tabs) == 0 {
		return bad("Bitte mindestens einen Bereich auswählen")
	}
	return nil
}

func (s *Server) addSub(w http.ResponseWriter, r *http.Request, u *User) (any, error) {
	in, err := body[subInput](r)
	if err != nil {
		return nil, err
	}
	t, err := resolve(in.Text)
	if err != nil {
		return nil, err
	}
	if t.Kind == "item" {
		return nil, bad("Das ist ein einzelner Beitrag, kein Profil")
	}
	if err := in.check(t.Platform, t.Kind); err != nil {
		return nil, err
	}
	if in.Name == "" {
		if in.Name = t.Handle; in.Name == "" {
			in.Name = "Playlist"
		}
	}
	var id int64
	err = s.St.Tx(func(tx *sql.Tx) error {
		var n int
		if err := tx.QueryRow("SELECT count(*) FROM subscriptions WHERE user_id=? AND url=? COLLATE NOCASE", u.ID, t.URL).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			return bad("Diesem Profil folgst du bereits")
		}
		return tx.QueryRow(`INSERT INTO subscriptions(user_id,platform,kind,url,name,interval_min,tabs,mode,quality,codec,audio_format,title_regex,
			skip_members,backfill,created_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?) RETURNING id`, u.ID, t.Platform, t.Kind, t.URL, in.Name, in.IntervalMin,
			strings.Join(in.Tabs, ","), in.Mode, in.Quality, in.Codec, in.AudioFormat, in.TitleRegex, in.SkipMembers, in.Backfill, store.Now()).Scan(&id)
	})
	if err != nil {
		return nil, err
	}
	s.Wk.Check(id)
	return map[string]int64{"id": id}, nil
}

func (s *Server) userSub(u *User, id int64) (*store.Subscription, error) {
	subs, err := s.St.Subscriptions("s.id=? AND s.user_id=?", id, u.ID)
	if err != nil {
		return nil, err
	}
	if len(subs) == 0 {
		return nil, errNotFound
	}
	return subs[0], nil
}

func (s *Server) updateSub(w http.ResponseWriter, r *http.Request, u *User) (any, error) {
	in, err := body[subInput](r)
	if err != nil {
		return nil, err
	}
	old, err := s.userSub(u, pathID(r))
	if err != nil {
		return nil, err
	}
	if err := in.check(old.Platform, old.Kind); err != nil {
		return nil, err
	}
	if in.Name == "" {
		in.Name = old.Name
	}
	tabs := strings.Join(in.Tabs, ",")
	next := old.NextCheck
	if in.IntervalMin != old.IntervalMin && old.LastChecked > 0 {
		next = old.LastChecked + int64(in.IntervalMin)*60
	}
	// A newly chosen tab starts fresh: what it holds now counts as known.
	fresh := tabs != strings.Join(old.Tabs, ",")
	_, err = s.St.Exec(`UPDATE subscriptions SET name=?,interval_min=?,tabs=?,mode=?,quality=?,codec=?,audio_format=?,title_regex=?,skip_members=?,
		next_check=?,initialized=CASE WHEN ? THEN 0 ELSE initialized END,backfill=CASE WHEN ? THEN 0 ELSE backfill END WHERE id=? AND user_id=?`,
		in.Name, in.IntervalMin, tabs, in.Mode, in.Quality, in.Codec, in.AudioFormat, in.TitleRegex, in.SkipMembers,
		next, fresh, fresh, old.ID, u.ID)
	if err == nil && in.Enabled != old.Enabled {
		if in.Enabled {
			err = s.Wk.Resume(old.ID)
		} else {
			err = s.Wk.Hold(old.ID)
		}
	}
	if err != nil {
		return nil, err
	}
	return s.userSub(u, old.ID)
}

func (s *Server) deleteSub(w http.ResponseWriter, r *http.Request, u *User) (any, error) {
	sub, err := s.userSub(u, pathID(r))
	if err != nil {
		return nil, err
	}
	if err := s.Wk.Hold(sub.ID); err != nil {
		return nil, err
	}
	if r.URL.Query().Has("media") {
		rows, err := s.St.Query("SELECT id FROM media WHERE subscription_id=?", sub.ID)
		if err != nil {
			return nil, err
		}
		var ids []int64
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return nil, err
			}
			ids = append(ids, id)
		}
		rows.Close()
		if err := s.Wk.DeleteMedia(context.WithoutCancel(r.Context()), u.ID, ids, false); err != nil {
			return nil, err
		}
	}
	return nil, s.St.Tx(func(tx *sql.Tx) error {
		_, e1 := tx.Exec("DELETE FROM jobs WHERE subscription_id=? AND status='held'", sub.ID)
		_, e2 := tx.Exec("DELETE FROM subscriptions WHERE id=?", sub.ID)
		return errors.Join(e1, e2)
	})
}

// dropHeld forgets the downloads a stopped subscription still holds. Their
// posts count as known, so only a full sync brings them back.
func (s *Server) dropHeld(w http.ResponseWriter, r *http.Request, u *User) (any, error) {
	_, err := s.St.Exec("DELETE FROM jobs WHERE subscription_id=? AND user_id=? AND status='held'", pathID(r), u.ID)
	return nil, err
}

// syncSub queues everything the profile holds that is neither in the library
// nor deleted by the user.
func (s *Server) syncSub(w http.ResponseWriter, r *http.Request, u *User) (any, error) {
	sub, err := s.userSub(u, pathID(r))
	if err != nil {
		return nil, err
	}
	if !sub.Enabled {
		return nil, bad("Das Abo ist gestoppt, bitte erst fortsetzen")
	}
	if s.Wk.Checking(sub.ID) {
		return nil, bad("Das Abo wird gerade geprüft, bitte gleich noch einmal versuchen")
	}
	err = s.St.Tx(func(tx *sql.Tx) error {
		_, e1 := tx.Exec("DELETE FROM seen WHERE subscription_id=?", sub.ID)
		_, e2 := tx.Exec("DELETE FROM jobs WHERE subscription_id=? AND status='failed'", sub.ID)
		_, e3 := tx.Exec("UPDATE subscriptions SET initialized=0,backfill=? WHERE id=?", store.BackfillAll, sub.ID)
		return errors.Join(e1, e2, e3)
	})
	if err != nil {
		return nil, err
	}
	s.Wk.Check(sub.ID)
	return nil, nil
}

// checkSubs checks the given subscriptions now, or all active ones.
func (s *Server) checkSubs(w http.ResponseWriter, r *http.Request, u *User) (any, error) {
	in, err := body[struct{ IDs []int64 }](r)
	if err != nil {
		return nil, err
	}
	subs, err := s.St.Subscriptions("s.user_id=?", u.ID)
	if err != nil {
		return nil, err
	}
	want := map[int64]bool{}
	for _, id := range in.IDs {
		want[id] = true
	}
	for _, x := range subs {
		if x.Enabled && (want[x.ID] || len(in.IDs) == 0) {
			s.Wk.Check(x.ID)
		}
	}
	return nil, nil
}
