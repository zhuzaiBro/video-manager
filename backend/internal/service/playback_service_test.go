package service

import (
	"io"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestPlaylistPerViewer(t *testing.T) {
	const raw = "#EXTM3U\n#EXT-X-MAP:URI=\"v123_init.mp4\"\n#EXTINF:6,\nv123_index0.m4s\n#EXT-X-ENDLIST\n"
	source := []byte(raw)
	public := playlistObject(source)
	manifest, err := io.ReadAll(public.Body)
	public.Body.Close()
	if err != nil || string(manifest) != raw || public.RedirectURL != "" || public.Length != int64(len(raw)) {
		t.Fatal("public preview should retain plain relative URLs")
	}
	if !previewAsset(source, "v123_init.mp4") || !previewAsset(source, "v123_index0.m4s") {
		t.Fatal("trial manifest assets must be playable")
	}
	for _, file := range []string{"init.mp4", "index0.m4s", "v123_index1.m4s", "source.mp4", "_play.m3u8"} {
		if previewAsset(source, file) {
			t.Fatalf("outside the trial manifest: %s", file)
		}
	}
	for range 2 {
		ticket := uuid.NewString()
		obj, err := ticketPlaylist(source, ticket)
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(obj.Body)
		obj.Body.Close()
		want := strings.NewReplacer(".mp4", ".mp4?ticket="+ticket, ".m4s", ".m4s?ticket="+ticket).Replace(raw)
		if err != nil || string(data) != want || string(source) != raw || obj.ContentType != "application/vnd.apple.mpegurl" {
			t.Fatal("expected a private playlist with both init and media URIs scoped to this viewer")
		}
	}
	for _, file := range []string{"../index.m3u8", "_play.m3u8", "other/index0.m4s"} {
		if validateMediaFilename(file) == nil {
			t.Errorf("invalid file allowed: %s", file)
		}
	}
	if _, err := ticketPlaylist(source, ""); err == nil {
		t.Fatal("empty ticket")
	}
}

func TestPlaybackTicketLifetime(t *testing.T) {
	now := time.Now()
	for _, d := range []time.Duration{-time.Minute, time.Minute, 2 * time.Hour} {
		if !playbackExpiry(now, time.Hour, now.Add(d)).Equal(now.Add(min(time.Hour, d))) {
			t.Fatal("unexpected expiry", d)
		}
	}
}
