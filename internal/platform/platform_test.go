package platform

import (
	"errors"
	"testing"
)

func TestResolve(t *testing.T) {
	for in, want := range map[string]Target{
		"https://youtu.be/jNQXAC9IVRw?si=x":                               {YouTube, "item", "https://www.youtube.com/watch?v=jNQXAC9IVRw", "", "jNQXAC9IVRw"},
		"https://m.youtube.com/shorts/IhkeY07LCLE":                        {YouTube, "item", "https://www.youtube.com/watch?v=IhkeY07LCLE", "", "IhkeY07LCLE"},
		"https://www.youtube.com/@YouTube/videos":                         {YouTube, "profile", "https://www.youtube.com/@YouTube", "@YouTube", ""},
		"https://www.youtube.com/playlist?list=PLabc":                     {YouTube, "playlist", "https://www.youtube.com/playlist?list=PLabc", "", "PLabc"},
		"tiktok.com/@some.user?lang=de":                                   {TikTok, "profile", "https://www.tiktok.com/@some.user", "some.user", ""},
		"Schau mal https://www.tiktok.com/@a_b/photo/7724477482014887199": {TikTok, "item", "https://www.tiktok.com/@a_b/video/7724477482014887199", "a_b", "7724477482014887199"},
		"https://vm.tiktok.com/ZMabc/":                                    {TikTok, "item", "https://vm.tiktok.com/ZMabc/", "", ""},
		"https://www.instagram.com/some.user/?hl=de":                      {Instagram, "profile", "https://www.instagram.com/some.user/", "some.user", ""},
		"https://www.instagram.com/some.user/reel/Cabc-_1/":               {Instagram, "item", "https://www.instagram.com/p/Cabc-_1/", "", "Cabc-_1"},
		"https://www.instagram.com/stories/user/123/":                     {Instagram, "item", "https://www.instagram.com/stories/user/123/", "user", "story_123"},
		"https://vimeo.com/123#t=1":                                       {Other, "item", "https://vimeo.com/123", "", ""},
	} {
		got, err := Resolve(in)
		if err != nil || *got != want {
			t.Errorf("%s:\n got %+v %v\nwant %+v", in, got, err, want)
		}
	}
	for _, in := range []string{"", "hallo welt", "https://www.youtube.com/", "https://www.tiktok.com/foryou", "https://www.instagram.com/explore/",
		"http://localhost/x", "file:///etc/passwd", "https://user:pw@example.com/"} {
		if got, err := Resolve(in); err == nil {
			t.Errorf("%q should be refused, got %+v", in, got)
		}
	}
}

func TestCheckPublic(t *testing.T) {
	for _, u := range []string{"http://127.0.0.1/a.mp4", "http://10.0.0.5/", "http://169.254.169.254/", "http://[::1]/", "http://100.64.1.1/"} {
		if CheckPublic(t.Context(), u) == nil {
			t.Errorf("%s allowed", u)
		}
	}
	if err := CheckPublic(t.Context(), "http://93.184.216.34/"); err != nil {
		t.Error(err)
	}
}

func TestSplitArgs(t *testing.T) {
	got, err := SplitArgs(`--extractor-args "youtube:player_client=tv,web" --sleep-requests 1`)
	if err != nil || len(got) != 4 || got[1] != "youtube:player_client=tv,web" {
		t.Fatal(got, err)
	}
	for _, a := range []string{"--exec id", "--exe id", "--exec=id", "-o /etc/x", "-o/etc/x", "--config-loc x", "-- http://x", `"open`,
		"--option extractor.postprocessors=[]", "--cookies /x", "--plugin-dirs /x"} {
		if _, err := SplitArgs(a); err == nil {
			t.Errorf("%s allowed", a)
		}
	}
}

func TestParseGalleryInstagram(t *testing.T) {
	l, err := parseGallery(Instagram, []byte(`[
	 [2,{"post_shortcode":"ABC","username":"u","fullname":"U Name","description":"Hallo\nWelt","date":"2026-12-28 21:57:57","type":"post","post_url":"https://www.instagram.com/p/ABC/"}],
	 [3,"https://cdn/1.jpg",{"post_shortcode":"ABC","username":"u","media_id":"1","type":"post"}],
	 [3,"https://cdn/2.jpg",{"post_shortcode":"ABC","username":"u","media_id":"2","type":"post"}],
	 [2,{"post_shortcode":"SAME","username":"u","type":"story","post_url":"https://www.instagram.com/stories/u/"}],
	 [3,"https://cdn/3.jpg",{"post_shortcode":"SAME","username":"u","media_id":"77","type":"story","post_url":"https://www.instagram.com/stories/u/"}],
	 [3,"https://cdn/4.jpg",{"post_shortcode":"SAME","username":"u","media_id":"78","type":"story","post_url":"https://www.instagram.com/stories/u/"}]]`))
	if err != nil {
		t.Fatal(err)
	}
	e := l.Tabs[0]
	if len(e) != 3 || e[0].ID != "ABC" || e[0].Title != "Hallo" || e[0].PublishedAt != 1798495077 ||
		e[1].URL != "https://www.instagram.com/stories/u/77/" || e[2].ID != "story_78" || l.Creator.Key != "u" {
		t.Fatalf("%+v", l)
	}
	if _, err := parseGallery(Instagram, []byte(`[[-1,{"error":"AuthRequired","message":"login"}]]`)); err == nil {
		t.Error("error message ignored")
	}
}

func TestClassify(t *testing.T) {
	for msg, code := range map[string]string{
		"ERROR: [youtube] x: Sign in to confirm you're not a bot. Use --cookies": "bot",
		"[instagram][error] HttpError: '401 Unauthorized' for 'https://x'":       "login",
		"HTTP Error 429: Too Many Requests":                                      "ratelimit",
		"ERROR: [youtube] x: Video unavailable":                                  "gone",
		"something odd":                                                          "unknown",
	} {
		var f *Failure
		if !errors.As(Classify(errors.New(msg)), &f) || f.Code != code {
			t.Errorf("%s: got %v, want %s", msg, f.Code, code)
		}
	}
}
