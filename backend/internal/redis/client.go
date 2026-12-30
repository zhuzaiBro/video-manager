package redis

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/zood/video-manager/internal/config"
)

type Client struct {
	rdb *redis.Client
}

func NewClient(cfg *config.Config) *Client {
	return &Client{
		rdb: redis.NewClient(&redis.Options{
			Addr:     cfg.RedisAddr,
			Password: cfg.RedisPassword,
			DB:       cfg.RedisDB,
		}),
	}
}

func (c *Client) Ping(ctx context.Context) error {
	return c.rdb.Ping(ctx).Err()
}

func usageKey(date, userID string) string {
	return fmt.Sprintf("video:usage:%s:%s", date, userID)
}

func onlineKey(userID string) string {
	return fmt.Sprintf("video:online:%s", userID)
}

func (c *Client) GetWatchSeconds(ctx context.Context, userID string, date time.Time) (int, error) {
	val, err := c.rdb.Get(ctx, usageKey(date.Format("2006-01-02"), userID)).Result()
	if err == redis.Nil {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(val)
}

func (c *Client) AddWatchSeconds(ctx context.Context, userID string, date time.Time, seconds int) (int, error) {
	key := usageKey(date.Format("2006-01-02"), userID)
	pipe := c.rdb.Pipeline()
	incr := pipe.IncrBy(ctx, key, int64(seconds))
	pipe.Expire(ctx, key, config.UsageKeyTTL)
	if _, err := pipe.Exec(ctx); err != nil {
		return 0, err
	}
	return int(incr.Val()), nil
}

func (c *Client) SetWatchSeconds(ctx context.Context, userID string, date time.Time, seconds int) error {
	key := usageKey(date.Format("2006-01-02"), userID)
	pipe := c.rdb.Pipeline()
	pipe.Set(ctx, key, seconds, config.UsageKeyTTL)
	if _, err := pipe.Exec(ctx); err != nil {
		return err
	}
	return nil
}

func (c *Client) RefreshOnline(ctx context.Context, userID string) error {
	return c.rdb.Set(ctx, onlineKey(userID), "1", config.OnlineDeviceTTL).Err()
}

// Native HLS clients cannot send a Bearer header. The opaque ticket grants
// access to just this video, never to the user's other APIs.
func (c *Client) SavePlaybackTicket(ctx context.Context, videoID, ticket, userID string, ttl time.Duration) error {
	if ttl <= 0 {
		return fmt.Errorf("playback session expired")
	}
	return c.rdb.Set(ctx, "video:ticket:"+videoID+":"+ticket, userID, ttl).Err()
}

func (c *Client) PlaybackUser(ctx context.Context, videoID, ticket string) (string, error) {
	return c.rdb.Get(ctx, "video:ticket:"+videoID+":"+ticket).Result()
}

func (c *Client) Playlist(ctx context.Context, version string) ([]byte, error) {
	return c.rdb.Get(ctx, "video:playlist:"+version).Bytes()
}

func (c *Client) SavePlaylist(ctx context.Context, version string, raw []byte) error {
	return c.rdb.Set(ctx, "video:playlist:"+version, raw, 10*time.Minute).Err()
}

func segmentKey(userID, videoID, segment string) string {
	return fmt.Sprintf("video:seg:%s:%s:%s", userID, videoID, segment)
}

// TryMarkSegmentWatched 同一切片 6 秒内只计一次，避免 HLS 重试重复统计。
func (c *Client) TryMarkSegmentWatched(ctx context.Context, userID, videoID, segment string) (bool, error) {
	return c.rdb.SetNX(ctx, segmentKey(userID, videoID, segment), "1", config.SegmentDurationSeconds*time.Second).Result()
}

// Each editor tab owns a short lease. One agent leaving cannot clear another's status.
func (c *Client) SetSupportTyping(ctx context.Context, session, editor string, active bool) error {
	key := "support:typing:" + session
	if !active {
		return c.rdb.ZRem(ctx, key, editor).Err()
	}
	const lifetime = 7 * time.Second
	now := time.Now()
	pipe := c.rdb.TxPipeline()
	pipe.ZRemRangeByScore(ctx, key, "-inf", strconv.FormatInt(now.UnixMilli(), 10))
	pipe.ZAdd(ctx, key, redis.Z{Score: float64(now.Add(lifetime).UnixMilli()), Member: editor})
	pipe.Expire(ctx, key, lifetime)
	_, err := pipe.Exec(ctx)
	return err
}

func (c *Client) SupportTypingFor(ctx context.Context, session string) (int64, error) {
	rows, err := c.rdb.ZRevRangeWithScores(ctx, "support:typing:"+session, 0, 0).Result()
	if err != nil || len(rows) == 0 {
		return 0, err
	}
	return max(int64(0), int64(rows[0].Score)-time.Now().UnixMilli()), nil
}

// Only unticketed, per-version playlists are stored here. The original
// playlist remains the fallback if an optimized copy is unavailable.
func (c *Client) StartupPlaylist(ctx context.Context, version string) ([]byte, error) {
	return c.rdb.Get(ctx, "video:startup:"+version).Bytes()
}

func (c *Client) SaveStartupPlaylist(ctx context.Context, version string, raw []byte) error {
	return c.rdb.Set(ctx, "video:startup:"+version, raw, 0).Err()
}

// Cache only raw init segments, never signed URLs or viewer-specific tickets.
func (c *Client) InitSegment(ctx context.Context, key string) ([]byte, error) {
	return c.rdb.Get(ctx, "video:init:"+key).Bytes()
}

func (c *Client) SaveInitSegment(ctx context.Context, key string, data []byte) error {
	return c.rdb.Set(ctx, "video:init:"+key, data, time.Hour).Err()
}
