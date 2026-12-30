package service

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/zood/video-manager/internal/config"
	cosclient "github.com/zood/video-manager/internal/cos"
	"github.com/zood/video-manager/internal/model"
	redisclient "github.com/zood/video-manager/internal/redis"
	"github.com/zood/video-manager/internal/repository"
	"gorm.io/gorm"
)

// The public route sets this marker internally. Older guest tickets may
// still resolve to it until they expire.
const PreviewViewer = "guest-preview"
const previewURLLifetime = 2 * time.Minute

type PlaybackService struct {
	platformDB     *sql.DB
	previewAllowed func(context.Context, string) (bool, error)
	cfg            *config.Config
	videos         *repository.VideoRepository
	usage          *repository.UsageRepository
	redis          *redisclient.Client
	cos            *cosclient.Client
}

func NewPlaybackService(
	cfg *config.Config,
	videos *repository.VideoRepository,
	usage *repository.UsageRepository,
	redis *redisclient.Client,
	cos *cosclient.Client,
) *PlaybackService {
	return &PlaybackService{
		cfg:    cfg,
		videos: videos,
		usage:  usage,
		redis:  redis,
		cos:    cos,
	}
}

func (s *PlaybackService) SetPlatformDB(db *sql.DB, previewAllowed func(context.Context, string) (bool, error)) {
	s.platformDB = db
	s.previewAllowed = previewAllowed
}

func (s *PlaybackService) playableVideo(ctx context.Context, userID string, videoID uuid.UUID) (*model.Video, error) {
	video, err := s.videos.FindByID(videoID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrVideoNotFound
		}
		return nil, err
	}
	if video.Status != model.VideoStatusReady {
		return nil, ErrVideoNotReady
	}
	if userID == PreviewViewer {
		if s.previewAllowed == nil {
			return nil, ErrVideoNotFound
		}
		allowed, err := s.previewAllowed(ctx, videoID.String())
		if err != nil {
			return nil, err
		}
		if !allowed {
			return nil, ErrVideoNotFound
		}
	} else if s.cfg.PlatformDataSource == "postgres" {
		if s.platformDB == nil {
			return nil, errors.New("course publication database unavailable")
		}
		var visible bool
		if err := s.platformDB.QueryRowContext(ctx, "SELECT public.course_video_playable($1, $2)", videoID.String(), userID).Scan(&visible); err != nil {
			return nil, err
		}
		if !visible {
			return nil, ErrVideoNotFound
		}
	}
	return video, nil
}

type PlayResult struct {
	PlayURL  string `json:"playUrl"`
	ExpireAt int64  `json:"expireAt,omitempty"`
}

func (s *PlaybackService) Play(ctx context.Context, userID string, videoID uuid.UUID, sessionExpiry time.Time) (*PlayResult, error) {
	video, err := s.playableVideo(ctx, userID, videoID)
	if err != nil {
		return nil, err
	}
	if video.M3U8Path == nil || *video.M3U8Path == "" {
		return nil, ErrVideoNotReady
	}

	if userID == PreviewViewer {
		// Compatibility for clients that still ask for the playback URL.
		return &PlayResult{PlayURL: fmt.Sprintf("%s/api/videos/%s/preview/index.m3u8",
			strings.TrimRight(s.apiBase(), "/"), videoID)}, nil
	}

	watchSeconds, err := s.redis.GetWatchSeconds(ctx, userID, time.Now())
	if err != nil {
		return nil, err
	}
	if watchSeconds >= config.DailyWatchLimitSeconds {
		return nil, ErrWatchLimitExceeded
	}
	_ = s.redis.RefreshOnline(ctx, userID)
	_ = s.logAccess(ctx, userID, videoID, "play_start", 0, "")

	expires := playbackExpiry(time.Now(), time.Duration(s.cfg.TokenExpireSec)*time.Second, sessionExpiry)
	ticket := uuid.NewString()
	if err := s.redis.SavePlaybackTicket(ctx, videoID.String(), ticket, userID, time.Until(expires)); err != nil {
		return nil, err
	}
	return &PlayResult{
		PlayURL: fmt.Sprintf("%s/api/videos/%s/media/index.m3u8?ticket=%s",
			strings.TrimRight(s.apiBase(), "/"), videoID, ticket),
		ExpireAt: expires.Unix(),
	}, nil
}

func playbackExpiry(now time.Time, ttl time.Duration, sessionExpiry time.Time) time.Time {
	expires := now.Add(ttl)
	if !sessionExpiry.IsZero() && sessionExpiry.Before(expires) {
		return sessionExpiry
	}
	return expires
}

// Only the source playlist is shared. Never put personalized URLs in COS or
// reuse a rewritten playlist between viewers.
func (s *PlaybackService) playlist(ctx context.Context, video *model.Video, startup bool) ([]byte, error) {
	version := video.MediaVersion()
	if startup {
		if raw, err := s.redis.StartupPlaylist(ctx, version); err == nil {
			return raw, nil
		}
	}
	raw, err := s.redis.Playlist(ctx, version)
	if err != nil {
		resp, err := s.cos.GetObject(ctx, s.cos.ObjectKey(video.ID, "index.m3u8"))
		if err != nil {
			return nil, fmt.Errorf("read video playlist: %w", err)
		}
		defer resp.Body.Close()
		const maxBytes = 2 << 20
		raw, err = io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
		if err != nil || len(raw) > maxBytes || !bytes.HasPrefix(raw, []byte("#EXTM3U")) {
			return nil, errors.New("invalid video playlist")
		}
		_ = s.redis.SavePlaylist(ctx, version, raw)
	}
	return raw, nil
}

func ticketPlaylist(raw []byte, ticket string) (*MediaObject, error) {
	if uuid.Validate(ticket) != nil {
		return nil, ErrVideoNotFound
	}
	// Relative paths stay on the same video route. Both init and media
	// requests still go through playableVideo and the segment metering path.
	data, err := rewriteM3U8(bytes.NewReader(raw), func(name string) string {
		return url.PathEscape(name) + "?ticket=" + url.QueryEscape(ticket)
	})
	if err != nil {
		return nil, err
	}
	return playlistObject(data), nil
}

func playlistObject(data []byte) *MediaObject {
	return &MediaObject{
		Body:        io.NopCloser(bytes.NewReader(data)),
		ContentType: "application/vnd.apple.mpegurl",
		Length:      int64(len(data)),
	}
}

type MediaObject struct {
	Body        io.ReadCloser
	ContentType string
	Length      int64
	RedirectURL string
}

func (s *PlaybackService) ServeMedia(ctx context.Context, userID string, videoID uuid.UUID, filename, ticket, ip string, native bool, startup string) (*MediaObject, error) {
	if err := validateMediaFilename(filename); err != nil {
		return nil, err
	}

	video, err := s.playableVideo(ctx, userID, videoID)
	if err != nil {
		return nil, err
	}
	if filename == "index.m3u8" || userID == PreviewViewer {
		if ticket == "" && userID != PreviewViewer {
			return nil, ErrVideoNotFound
		}
		// An optimized opening has its own map and first segment. Validate
		// those against this exact video version, even on a direct preview URL.
		optimized := (filename == "index.m3u8" && (startup == "1" || startup == "native")) || strings.HasPrefix(filename, "intro_")
		raw, err := s.playlist(ctx, video, optimized)
		if err != nil {
			return nil, err
		}
		if filename == "index.m3u8" {
			if ticket == "" {
				// Only the public trial may skip the first redirect. All paid
				// requests keep their tickets and per-segment usage checks.
				if startup == "native" && userID == PreviewViewer {
					raw = previewOpening(raw, func(name string) (string, error) {
						return s.cos.PresignedGetURL(ctx, s.cos.ObjectKey(videoID, name), previewURLLifetime)
					})
				}
				return playlistObject(raw), nil
			}
			return ticketPlaylist(raw, ticket)
		}
		if !previewAsset(raw, filename) {
			return nil, ErrVideoNotFound
		}
	}

	if userID != PreviewViewer && strings.HasSuffix(strings.ToLower(filename), ".m4s") {
		if err := s.recordSegmentWatch(ctx, userID, videoID, filename, ip); err != nil {
			return nil, err
		}
	}

	cosKey := s.cos.ObjectKey(videoID, filename)
	// Only proxy tiny init files and older native players that cannot follow
	// cross-origin redirects. Full segments use the storage delivery network.
	if (userID == PreviewViewer || ticket != "") && strings.HasSuffix(filename, "init.mp4") {
		return s.initSegment(ctx, video.MediaVersion()+":"+filename, cosKey)
	}
	if (userID == PreviewViewer || ticket != "") && native {
		resp, err := s.cos.GetObject(ctx, cosKey)
		if err != nil {
			return nil, err
		}
		return &MediaObject{Body: resp.Body, ContentType: "video/mp4", Length: resp.ContentLength}, nil
	}
	expire := time.Duration(s.cfg.TokenExpireSec) * time.Second
	if userID == PreviewViewer {
		// The stable public URL never expires. A redirect only delegates this
		// single object read to the private bucket and needs no viewer token.
		expire = previewURLLifetime
	}
	presigned, err := s.cos.PresignedGetURL(ctx, cosKey, expire)
	if err != nil {
		return nil, fmt.Errorf("presign cos url: %w", err)
	}

	return &MediaObject{RedirectURL: presigned}, nil
}

// WebKit can request many byte ranges for the first fragment. Sign that one
// object once per response, never in the shared playlist. The rest stay relative
// so a long lesson won't run into expired URLs as it plays.
func previewOpening(raw []byte, sign func(string) (string, error)) []byte {
	lines := bytes.Split(raw, []byte{'\n'})
	for i, line := range lines {
		name := strings.TrimSpace(string(line))
		if name == "" || strings.HasPrefix(name, "#") {
			continue
		}
		if !strings.HasSuffix(name, ".m4s") || validateMediaFilename(name) != nil || strings.ContainsAny(name, "?#%:") {
			return raw
		}
		direct, err := sign(name)
		if err != nil || direct == "" {
			return raw
		}
		lines[i] = []byte(direct)
		return bytes.Join(lines, []byte{'\n'})
	}
	return raw
}

// Called only after the lesson, ticket and publication checks above.
func (s *PlaybackService) initSegment(ctx context.Context, key, object string) (*MediaObject, error) {
	data, err := s.redis.InitSegment(ctx, key)
	if err != nil {
		resp, err := s.cos.GetObject(ctx, object)
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()
		const maxInit = 128 << 10
		data, err = io.ReadAll(io.LimitReader(resp.Body, maxInit+1))
		if err != nil || len(data) == 0 || len(data) > maxInit {
			return nil, errors.New("invalid init segment")
		}
		_ = s.redis.SaveInitSegment(ctx, key, data)
	}
	return &MediaObject{Body: io.NopCloser(bytes.NewReader(data)), ContentType: "video/mp4", Length: int64(len(data))}, nil
}

func (s *PlaybackService) apiBase() string {
	if s.cfg.APIBaseURL != "" {
		return s.cfg.APIBaseURL
	}
	return s.cfg.ProxyBaseURL
}

func previewAsset(raw []byte, filename string) bool {
	if strings.HasSuffix(filename, "init.mp4") {
		return bytes.Contains(raw, []byte(`#EXT-X-MAP:URI="`+filename+`"`))
	}
	if !strings.HasSuffix(filename, ".m4s") {
		return false
	}
	for _, line := range bytes.Split(raw, []byte{'\n'}) {
		if string(bytes.TrimSpace(line)) == filename {
			return true
		}
	}
	return false
}

func validateMediaFilename(filename string) error {
	if filename == "" || strings.Contains(filename, "..") || strings.ContainsAny(filename, "/\\") ||
		(filename != "index.m3u8" && strings.HasSuffix(strings.ToLower(filename), ".m3u8")) {
		return ErrVideoNotFound
	}
	return nil
}

func rewriteM3U8(r io.Reader, buildURL func(string) string) ([]byte, error) {
	var out bytes.Buffer
	scanner := bufio.NewScanner(r)
	for scanner.Scan() {
		line := scanner.Text()
		trimmed := strings.TrimSpace(line)

		switch {
		case trimmed == "":
			out.WriteString(line + "\n")
		case strings.HasPrefix(trimmed, "#"):
			if strings.Contains(trimmed, `URI="`) {
				out.WriteString(rewriteMapURI(trimmed, buildURL) + "\n")
			} else {
				out.WriteString(line + "\n")
			}
		default:
			out.WriteString(buildURL(trimmed) + "\n")
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

func rewriteMapURI(line string, buildURL func(string) string) string {
	start := strings.Index(line, `URI="`)
	if start == -1 {
		return line
	}
	start += len(`URI="`)
	end := strings.Index(line[start:], `"`)
	if end == -1 {
		return line
	}
	filename := line[start : start+end]
	return line[:start] + buildURL(filename) + line[start+end:]
}

func (s *PlaybackService) ReportSegment(ctx context.Context, userID string, videoID uuid.UUID, segmentName, ip string) error {
	return s.recordSegmentWatch(ctx, userID, videoID, segmentName, ip)
}

func (s *PlaybackService) recordSegmentWatch(ctx context.Context, userID string, videoID uuid.UUID, segmentName, ip string) error {
	first, err := s.redis.TryMarkSegmentWatched(ctx, userID, videoID.String(), segmentName)
	if err != nil {
		return err
	}
	if !first {
		return nil
	}

	today := time.Now()
	watchSeconds, err := s.redis.GetWatchSeconds(ctx, userID, today)
	if err != nil {
		return err
	}
	if watchSeconds >= config.DailyWatchLimitSeconds {
		return ErrWatchLimitExceeded
	}

	newTotal, err := s.redis.AddWatchSeconds(ctx, userID, today, config.SegmentDurationSeconds)
	if err != nil {
		return err
	}

	if err := s.logAccess(ctx, userID, videoID, segmentName, config.SegmentDurationSeconds, ip); err != nil {
		return err
	}

	return s.usage.UpsertUsage(userID, today, newTotal)
}

func (s *PlaybackService) logAccess(ctx context.Context, userID string, videoID uuid.UUID, segmentName string, watchSeconds int, ip string) error {
	seg := segmentName
	log := &model.VideoAccessLog{
		UserID:      userID,
		VideoID:     videoID,
		SegmentName: &seg,
	}
	if watchSeconds > 0 {
		log.WatchSeconds = &watchSeconds
	}
	if ip != "" {
		log.IP = &ip
	}
	return s.usage.CreateAccessLog(log)
}

type WatchStatsResult struct {
	Summary    []repository.UserWatchSummary `json:"summary"`
	RecentLogs []model.VideoAccessLog        `json:"recentLogs"`
}

func (s *PlaybackService) WatchStats(ctx context.Context, videoID uuid.UUID) (*WatchStatsResult, error) {
	if _, err := s.videos.FindByID(videoID); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrVideoNotFound
		}
		return nil, err
	}

	summary, err := s.usage.SummarizeByVideo(videoID)
	if err != nil {
		return nil, err
	}
	logs, err := s.usage.ListAccessLogsByVideo(videoID, 50)
	if err != nil {
		return nil, err
	}

	return &WatchStatsResult{
		Summary:    summary,
		RecentLogs: logs,
	}, nil
}
