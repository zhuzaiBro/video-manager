package postgres

import (
	"context"
	"database/sql"

	"github.com/zood/video-manager/internal/platform"
)

// Never infer trial access from a course's price or a user-supplied lesson ID.
func (s *Source) IsPublishedPreview(ctx context.Context, videoID string) (bool, error) {
	var allowed bool
	err := s.withScope(ctx, platform.Caller{}, func(tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, `SELECT EXISTS(
            SELECT 1 FROM public.lessons l
            JOIN public.chapters ch ON ch.id = l.chapter_id
            JOIN public.courses c ON c.id = ch.course_id
            WHERE l.video_id = $1 AND l.is_free AND c.status = 'published'
        )`, videoID).Scan(&allowed)
	})
	return allowed, err
}
