package postgres

import (
	"context"
	"database/sql"
	"errors"

	"github.com/zood/video-manager/internal/platform"
)

func (s *Source) CourseNotes(ctx context.Context, caller platform.Caller, courseID, lessonID, reviewStatus string, offset, limit int) ([]map[string]any, error) {
	const query = `SELECT n.id, n.kind, n.body, n.status, n.created_at AS "createdAt",
            n.reviewed_at AS "reviewedAt", coalesce(n.author_id = (SELECT auth.uid()), false) AS mine,
            coalesce(nullif(trim(u.display_name), ''), nullif(trim(u.username), ''), '学员') AS author,
            l.title AS "lessonTitle", c.title AS "courseTitle",
            left(parent.body, 100) AS "replyTo"
        FROM public.course_notes n
        JOIN public.lessons l ON l.id = n.lesson_id
        JOIN public.chapters ch ON ch.id = l.chapter_id
        JOIN public.courses c ON c.id = ch.course_id
        LEFT JOIN public.user_profiles u ON u.id = n.author_id
        LEFT JOIN public.course_notes parent ON parent.id = n.parent_id
            AND parent.status = 'approved' AND parent.lesson_id = n.lesson_id
        WHERE `
	const page = ` ORDER BY n.created_at DESC, n.id DESC LIMIT $1 OFFSET $2`
	if reviewStatus != "" {
		return s.queryMaps(ctx, caller, query+`n.status = $3 AND EXISTS (
            SELECT 1 FROM public.user_profiles WHERE id = (SELECT auth.uid()) AND is_admin)`+page,
			[]any{limit, offset, reviewStatus})
	}
	return s.queryMaps(ctx, caller, query+`c.id = $3 AND n.lesson_id = $4 AND c.status = 'published'
        AND (n.status = 'approved' OR n.author_id = (SELECT auth.uid()))`+page,
		[]any{limit, offset, courseID, lessonID})
}

func (s *Source) SubmitCourseNote(ctx context.Context, caller platform.Caller, courseID string, note platform.CourseNote) (string, error) {
	var id string
	err := s.withScope(ctx, caller, func(tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, `INSERT INTO public.course_notes (lesson_id, kind, body, parent_id)
            SELECT l.id, $3, $4, nullif($5, '')::uuid
            FROM public.lessons l
            JOIN public.chapters ch ON ch.id = l.chapter_id
            JOIN public.courses c ON c.id = ch.course_id
            WHERE c.id = $1 AND l.id = $2 AND c.status = 'published'
            RETURNING id`, courseID, note.LessonID, note.Kind, note.Body, note.ParentID).Scan(&id)
	})
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return id, err
}

func (s *Source) ReviewCourseNote(ctx context.Context, caller platform.Caller, id, status string) (bool, error) {
	rows, err := s.queryMaps(ctx, caller, `UPDATE public.course_notes
        SET status = $2, reviewed_at = now(), reviewed_by = auth.uid()
        WHERE id = $1 AND status = 'pending' RETURNING id`, []any{id, status})
	return len(rows) == 1, err
}
