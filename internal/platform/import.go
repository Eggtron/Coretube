package platform

import (
	"context"
	"errors"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

// ImportType reports whether a file with this name can be added by hand.
func ImportType(name string) (ext string, ok bool) {
	ext = strings.ToLower(filepath.Ext(name))
	t, ok := types[ext]
	// Only Apple shows HEIC, and ffmpeg may see just one tile of it.
	return ext, ok && t[0] != "audio" && ext != ".heic"
}

// formats an upload may really contain, whatever its name says. This keeps
// ffmpeg away from playlists, which would make it open other files and URLs.
const formats = "mov,mp4,m4a,3gp,3g2,mj2,matroska,webm,image2,jpeg_pipe,png_pipe,webp_pipe,gif"

// Import prepares files the user supplied. New files are written to dir.
func Import(ctx context.Context, paths []string, dir string) (*Result, error) {
	res := &Result{}
	for i, p := range paths {
		out, err := exec.CommandContext(ctx, "ffprobe", "-v", "error", "-format_whitelist", formats, "-protocol_whitelist", "file",
			"-show_entries", "format=format_name", "-of", "csv=p=0", p).Output()
		if err != nil || len(out) == 0 {
			return nil, errors.New("Die Datei ist beschädigt oder kein unterstütztes Format")
		}
		ext := strings.ToLower(filepath.Ext(p))
		t := types[ext]
		f := File{Path: p, Kind: t[0], Mime: t[1]}
		if ext == ".mov" || ext == ".mkv" || ext == ".m4v" {
			// The same streams in a container every browser accepts.
			mp4 := filepath.Join(dir, "import"+strconv.Itoa(i)+".mp4")
			if ffmpeg(ctx, "-i", p, "-map", "0:v:0", "-map", "0:a:0?", "-c", "copy", "-movflags", "+faststart", mp4) == nil {
				f.Path, f.Mime = mp4, "video/mp4"
			}
		}
		if err := f.probe(ctx); err != nil {
			return nil, err
		}
		if f.Kind == "audio" || f.Width == 0 {
			return nil, errors.New("Die Datei enthält kein Bild")
		}
		res.Files = append(res.Files, f)
	}
	return res, nil
}
