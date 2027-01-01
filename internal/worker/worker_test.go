package worker

import (
	"testing"

	"github.com/eggtron/coretube/internal/platform"
	"github.com/eggtron/coretube/internal/store"
)

func setup(t *testing.T, backfill int) (*Worker, *store.Subscription) {
	st, err := store.Open(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	for _, q := range []string{
		"INSERT INTO users(id,username,password_hash,webauthn_id,created_at) VALUES(1,'a','',x'00',0)",
		`INSERT INTO subscriptions(id,user_id,platform,kind,url,name,interval_min,mode,quality,codec,audio_format,created_at)
		 VALUES(1,1,'tiktok','profile','u','n',60,'video','1080','compat','mp3',1000000000)`,
	} {
		if _, err := st.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	st.Exec("UPDATE subscriptions SET backfill=?", backfill)
	return New(st, nil, nil, nil, t.TempDir()), sub(t, st)
}

func sub(t *testing.T, st *store.Store) *store.Subscription {
	s, err := st.Subscriptions("s.id=1")
	if err != nil {
		t.Fatal(err)
	}
	return s[0]
}

func entry(id string, at int64) platform.Entry {
	return platform.Entry{ID: id, URL: "https://x/" + id, Title: "Titel " + id, PublishedAt: at}
}

func TestEnqueue(t *testing.T) {
	w, s := setup(t, 1)
	run := func(want int, es ...platform.Entry) {
		t.Helper()
		s = sub(t, w.St)
		n, err := w.enqueue(s, &platform.Listing{Tabs: [][]platform.Entry{es}}, false)
		if err != nil || n != want {
			t.Fatalf("got %d %v, want %d", n, err, want)
		}
	}
	const now = 1000000500
	// First check: only the backfill is loaded, the rest counts as known.
	run(1, entry("3", now), entry("2", now), entry("1", now))
	run(0, entry("3", now), entry("2", now), entry("1", now))
	// Later: only new posts, and none that are old but newly in view.
	run(1, entry("4", now), entry("3", now), entry("0", 5))
	// A live stream is left for later rather than marked as known.
	up := entry("5", 0)
	up.Upcoming = true
	run(0, up)
	run(1, entry("5", 0))
	// Members-only posts and titles that do not match are skipped.
	w.St.Exec("UPDATE subscriptions SET title_regex='(?i)titel 7'")
	m := entry("7", now)
	m.Members = true
	run(0, m, entry("6", now))
	// An unfinished job for the same post is not queued twice.
	w.St.Exec("DELETE FROM seen")
	w.St.Exec("UPDATE subscriptions SET title_regex=''")
	run(0, entry("4", now))
}

func TestBackfillAll(t *testing.T) {
	w, _ := setup(t, store.BackfillAll)
	var es []platform.Entry
	for _, id := range []string{"a", "b", "c", "d"} {
		es = append(es, entry(id, 5)) // far older than the subscription
	}
	add := func(want int, es ...platform.Entry) {
		t.Helper()
		if n, err := w.enqueue(sub(t, w.St), &platform.Listing{Tabs: [][]platform.Entry{es}}, false); err != nil || n != want {
			t.Fatalf("got %d %v, want %d", n, err, want)
		}
	}
	if n, err := w.enqueue(sub(t, w.St), &platform.Listing{Tabs: [][]platform.Entry{es[:2]}}, true); err != nil || n != 2 || sub(t, w.St).Initialized {
		t.Fatalf("partial: %d %v", n, err)
	}
	add(2, es...)
	add(1, entry("new", 1000000500))
	var url string
	w.St.QueryRow("SELECT url FROM jobs ORDER BY priority DESC,id LIMIT 1").Scan(&url)
	if url != "https://x/new" {
		t.Errorf("new post waits behind the back catalogue: %s", url)
	}
}

func TestDeletedStaysDeleted(t *testing.T) {
	w, _ := setup(t, store.BackfillAll)
	for i, id := range []string{"a", "b"} {
		if _, err := w.St.Exec(`INSERT INTO media(id,user_id,platform,ext_id,mode,kind,published_at,downloaded_at)
			VALUES(?,1,'tiktok',?,'video','video',0,0)`, i+1, id); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.DeleteMedia(t.Context(), 1, []int64{1}, true); err != nil {
		t.Fatal(err)
	}
	if err := w.DeleteMedia(t.Context(), 1, []int64{2}, false); err != nil { // ended subscription
		t.Fatal(err)
	}
	// Nothing is known as seen, like after "load everything" or subscribing anew.
	n, err := w.enqueue(sub(t, w.St), &platform.Listing{Tabs: [][]platform.Entry{{entry("a", 5), entry("b", 5)}}}, false)
	var url string
	w.St.QueryRow("SELECT url FROM jobs").Scan(&url)
	if err != nil || n != 1 || url != "https://x/b" {
		t.Fatalf("got %d %q %v", n, url, err)
	}
}

func TestHold(t *testing.T) {
	w, s := setup(t, 9)
	count := func(status string, want int) {
		t.Helper()
		var n int
		w.St.QueryRow("SELECT count(*) FROM jobs WHERE status=?", status).Scan(&n)
		if n != want {
			t.Fatalf("%d %s, want %d", n, status, want)
		}
	}
	list := func(ids ...string) {
		t.Helper()
		l := &platform.Listing{Tabs: [][]platform.Entry{{}}}
		for _, id := range ids {
			l.Tabs[0] = append(l.Tabs[0], entry(id, 1000000500))
		}
		if _, err := w.enqueue(s, l, false); err != nil {
			t.Fatal(err)
		}
	}
	list("1", "2")
	w.St.Exec("UPDATE jobs SET status='running' WHERE id=1")
	cancelled := false
	l := &live{cancel: func() { cancelled = true }, platform: s.Platform, sub: s.ID}
	w.running[1] = l
	w.St.Exec("INSERT INTO jobs(id,user_id,platform,url,mode,quality,codec,audio_format,created_at) VALUES(50,1,'tiktok','own','video','','','',0)")
	if err := w.Hold(s.ID); err != nil {
		t.Fatal(err)
	}
	count("held", 2)
	count("queued", 1) // added by hand
	if !cancelled || !l.removed {
		t.Fatal("still running")
	}
	list("3") // a check that was under way
	count("held", 3)
	if sub(t, w.St).Held != 3 {
		t.Fatal("not counted")
	}
	if err := w.Resume(s.ID); err != nil {
		t.Fatal(err)
	}
	count("held", 0)
	count("queued", 4)
}
