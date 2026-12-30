// prepare-startup creates a lower bitrate opening segment for large VOD files.
// Run from backend with one or more published video UUIDs. Original media,
// playback URLs and watch accounting are unchanged.
package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/zood/video-manager/internal/config"
	cloud "github.com/zood/video-manager/internal/cos"
	"github.com/zood/video-manager/internal/model"
	cache "github.com/zood/video-manager/internal/redis"
	"github.com/zood/video-manager/internal/repository"
)

var opening = regexp.MustCompile(`(?m)^(#EXT-X-MAP:URI="([a-zA-Z0-9_-]*init\.mp4)")\n(#EXTINF:([0-9.]+),\n)([a-zA-Z0-9_-]*index0\.m4s)\n`)

type preparer struct {
	cfg     *config.Config
	storage *cloud.Client
	redis   *cache.Client
}

func (p preparer) read(ctx context.Context, key string, limit int64) ([]byte, error) {
	obj, err := p.storage.GetObject(ctx, key)
	if err != nil {
		return nil, fmt.Errorf("read %s", key)
	}
	defer obj.Body.Close()
	data, err := io.ReadAll(io.LimitReader(obj.Body, limit+1))
	if err != nil || int64(len(data)) > limit || len(data) == 0 {
		return nil, fmt.Errorf("invalid object %s", key)
	}
	return data, nil
}

// With a separate init file, libavformat can apply the segment index's
// presentation offset twice. Feed just the media boxes to FFmpeg.
func mediaBoxes(b []byte) ([]byte, error) {
	for len(b) >= 8 {
		size := int(binary.BigEndian.Uint32(b))
		if size < 8 || size > len(b) {
			break
		}
		switch string(b[4:8]) {
		case "moof":
			return b, nil
		case "sidx", "styp":
			b = b[size:]
		default:
			return nil, fmt.Errorf("unexpected segment header")
		}
	}
	return nil, fmt.Errorf("missing media fragment")
}

func (p preparer) process(ctx context.Context, v *model.Video) error {
	version := v.MediaVersion()
	if cached, err := p.redis.StartupPlaylist(ctx, version); err == nil && len(cached) > 0 {
		fmt.Println(v.ID, "cached")
		return nil
	}
	prefix := p.storage.Prefix(v.ID) + "/"
	raw, err := p.read(ctx, prefix+"index.m3u8", 2<<20)
	if err != nil {
		return err
	}
	m := opening.FindSubmatch(raw)
	if m == nil || bytes.Count(raw, []byte("#EXT-X-MAP:")) != 1 || bytes.Contains(raw, []byte("#EXT-X-KEY:")) || bytes.Count(raw, []byte("#EXTINF:")) < 2 {
		return fmt.Errorf("not a single rendition fMP4 VOD")
	}
	duration, err := strconv.ParseFloat(string(m[4]), 64)
	if err != nil || duration < 1 || duration > 20 {
		return fmt.Errorf("unexpected duration")
	}
	first, err := p.read(ctx, prefix+string(m[5]), 32<<20)
	if err != nil {
		return err
	}
	if len(first) < 1200000 {
		fmt.Println(v.ID, "small", len(first))
		return nil
	}
	init, err := p.read(ctx, prefix+string(m[2]), 128<<10)
	if err != nil {
		return err
	}
	payload, err := mediaBoxes(first)
	if err != nil {
		return err
	}
	dir, err := os.MkdirTemp("", "vod-intro-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	cmd := exec.CommandContext(ctx, p.cfg.FFmpegPath, "-nostdin", "-v", "error", "-xerror", "-threads", "2", "-i", "pipe:0",
		"-map", "0:v:0", "-map", "0:a:0", "-vsync", "0", "-c:v", "libx264", "-pix_fmt", "yuv420p", "-preset", "veryfast", "-threads", "2", "-crf", "20",
		"-maxrate", "2000k", "-bufsize", "1500k", "-c:a", "copy", "-hls_segment_type", "fmp4", "-hls_time", "30", "-hls_playlist_type", "vod", "-hls_flags", "independent_segments", "index.m3u8")
	cmd.Dir = dir
	cmd.Stdin = io.MultiReader(bytes.NewReader(init), bytes.NewReader(payload))
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("encode: %w", err)
	}
	result, err := os.ReadFile(filepath.Join(dir, "index.m3u8"))
	if err != nil {
		return err
	}
	out := opening.FindSubmatch(result)
	if out == nil || bytes.Count(result, []byte("#EXTINF:")) != 1 {
		return fmt.Errorf("unexpected output")
	}
	seconds, err := strconv.ParseFloat(string(out[4]), 64)
	if err != nil || math.Abs(seconds-duration) > 0.01 {
		return fmt.Errorf("duration differs %f vs %f", seconds, duration)
	}
	data, err := os.ReadFile(filepath.Join(dir, "index0.m4s"))
	if err != nil {
		return err
	}
	if len(data)*4 > len(first)*3 {
		fmt.Println(v.ID, "similar", len(first), len(data))
		return nil
	}
	header, err := os.ReadFile(filepath.Join(dir, "init.mp4"))
	if err != nil {
		return err
	}
	check := exec.CommandContext(ctx, p.cfg.FFmpegPath, "-nostdin", "-v", "error", "-xerror", "-threads", "2", "-i", "pipe:0", "-map", "0:v:0", "-map", "0:a:0", "-max_muxing_queue_size", "4096", "-f", "null", "-")
	check.Stdin = io.MultiReader(bytes.NewReader(header), bytes.NewReader(data))
	if err := check.Run(); err != nil {
		return fmt.Errorf("verify decode: %w", err)
	}
	sum := sha256.Sum256(data)
	tag := fmt.Sprintf("intro_%x_", sum[:8])
	for name, body := range map[string][]byte{"init.mp4": header, "index0.m4s": data} {
		key := prefix + tag + name
		if err := p.storage.PutObject(ctx, key, body, "video/mp4"); err != nil {
			return fmt.Errorf("write %s", name)
		}
		stored, err := p.read(ctx, key, int64(len(body)))
		if err != nil || !bytes.Equal(body, stored) {
			return fmt.Errorf("verify %s", name)
		}
	}
	replacement := fmt.Sprintf("#EXT-X-MAP:URI=\"%sinit.mp4\"\n%s%sindex0.m4s\n#EXT-X-DISCONTINUITY\n%s\n", tag, m[3], tag, m[1])
	alt := bytes.Replace(raw, m[0], []byte(replacement), 1)
	if err := p.redis.SaveStartupPlaylist(ctx, version, alt); err != nil {
		return err
	}
	fmt.Println(v.ID, "ready", len(first), len(data))
	return nil
}

func main() {
	cfg := config.Load()
	db, err := repository.NewDB(cfg.DatabaseURL)
	if err != nil {
		panic("database unavailable")
	}
	c, err := cloud.NewClient(cfg)
	if err != nil {
		panic("storage unavailable")
	}
	p := preparer{cfg, c, cache.NewClient(cfg)}
	repo := repository.NewVideoRepository(db)
	failed := false
	for _, arg := range os.Args[1:] {
		id := uuid.MustParse(strings.TrimSpace(arg))
		v, err := repo.FindByID(id)
		if err != nil || v.Status != model.VideoStatusReady {
			fmt.Println(id, "unavailable")
			failed = true
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		err = p.process(ctx, v)
		cancel()
		if err != nil {
			fmt.Println(id, "failed", err)
			failed = true
		}
	}
	if failed {
		os.Exit(1)
	}
}
