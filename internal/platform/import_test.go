package platform

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestImport(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("needs ffmpeg")
	}
	dir := t.TempDir()
	mov, jpg, list := filepath.Join(dir, "a.mov"), filepath.Join(dir, "b.jpg"), filepath.Join(dir, "c.mp4")
	for _, a := range [][]string{
		{"-f", "lavfi", "-i", "testsrc=s=64x96:d=1", "-pix_fmt", "yuv420p", mov},
		{"-f", "lavfi", "-i", "testsrc=s=80x60:d=1", "-frames:v", "1", jpg},
	} {
		if err := ffmpeg(t.Context(), a...); err != nil {
			t.Fatal(err)
		}
	}
	res, err := Import(t.Context(), []string{mov, jpg}, dir)
	if err != nil {
		t.Fatal(err)
	}
	if f := res.Files[0]; f.Mime != "video/mp4" || f.Width != 64 || f.Duration == 0 {
		t.Errorf("video: %+v", f)
	}
	if f := res.Files[1]; f.Kind != "image" || f.Width != 80 {
		t.Errorf("image: %+v", f)
	}
	// Playlists would make ffmpeg open other files.
	os.WriteFile(list, []byte("#EXTM3U\n#EXT-X-TARGETDURATION:1\n#EXTINF:1,\n"+mov+"\n#EXT-X-ENDLIST\n"), 0o600)
	if _, err := Import(t.Context(), []string{list}, dir); err == nil {
		t.Error("playlist accepted")
	}
	for n, want := range map[string]bool{"IMG_1.MOV": true, "x.jpeg": true, "x.heic": false, "x.mp3": false, "x.html": false, "x": false} {
		if _, ok := ImportType(n); ok != want {
			t.Errorf("%s: %t", n, ok)
		}
	}
}
