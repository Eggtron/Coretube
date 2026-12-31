package platform

import (
	"context"
	"errors"
	"os/exec"
	"slices"
	"strconv"
	"strings"
)

// FrameTimes tells when each picture of a video is shown.
type FrameTimes struct {
	Start  float64   `json:"start"`  // of the container; some browsers count from here
	FPS    float64   `json:"fps"`    // average
	Frames []float64 `json:"frames"` // seconds, ascending; empty if not listed
}

// Frames reads the timing of a video from a path or URL without decoding it.
// Phones and TikTok vary the frame rate, so counting in 1/fps would drift.
func Frames(ctx context.Context, src string, list bool) (*FrameTimes, error) {
	entries := "stream=avg_frame_rate:format=start_time"
	if list {
		entries += ":packet=pts_time,flags"
	}
	out, err := exec.CommandContext(ctx, "ffprobe", "-v", "error", "-select_streams", "v:0", "-show_entries", entries, "-of", "csv", src).Output()
	if err != nil {
		return nil, errors.New("Die Einzelbilder konnten nicht gelesen werden")
	}
	t := &FrameTimes{Frames: []float64{}}
	for l := range strings.Lines(string(out)) {
		f := strings.Split(strings.TrimSpace(l), ",")
		if len(f) < 2 {
			continue
		}
		v, err := strconv.ParseFloat(f[1], 64)
		switch f[0] {
		case "packet":
			// D marks packets that are decoded but cut off by an edit list.
			if err == nil && !(len(f) > 2 && strings.Contains(f[2], "D")) {
				t.Frames = append(t.Frames, v)
			}
		case "stream":
			a, b, _ := strings.Cut(f[1], "/")
			n, _ := strconv.ParseFloat(a, 64)
			if d, _ := strconv.ParseFloat(b, 64); d > 0 {
				t.FPS = n / d
			}
		case "format":
			t.Start = v
		}
	}
	slices.Sort(t.Frames) // packets come in decoding order
	t.Frames = slices.Compact(t.Frames)
	return t, nil
}
