package platform

import (
	"os/exec"
	"path/filepath"
	"testing"
)

func TestFrames(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("needs ffmpeg")
	}
	p := filepath.Join(t.TempDir(), "a.mp4")
	// Uneven spacing and B-frames, whose packets are out of order.
	if err := ffmpeg(t.Context(), "-f", "lavfi", "-i", "testsrc=s=64x64:r=30", "-frames:v", "30", "-vf", "setpts=(N+floor(N/3))/30/TB", "-fps_mode", "vfr",
		"-c:v", "libx264", "-bf", "3", "-pix_fmt", "yuv420p", p); err != nil {
		t.Fatal(err)
	}
	f, err := Frames(t.Context(), p, true)
	if err != nil || len(f.Frames) != 30 {
		t.Fatalf("%v %+v", err, f)
	}
	for n, at := range f.Frames {
		if want := float64(n+n/3) / 30; at < want-0.001 || at > want+0.001 {
			t.Errorf("frame %d at %f, want %f", n, at, want)
		}
	}
	if f, err = Frames(t.Context(), p, false); err != nil || len(f.Frames) != 0 || f.FPS == 0 {
		t.Errorf("unlisted: %v %+v", err, f)
	}
}
