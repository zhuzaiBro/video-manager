BEGIN;
-- Apply the same paid lesson rule at ticket issue and every media request.
-- Assets outside courses retain their existing signed-in video API behavior.
CREATE OR REPLACE FUNCTION public.course_video_playable(media_id text, viewer_id text)
RETURNS boolean LANGUAGE sql STABLE SECURITY DEFINER SET search_path = '' AS $$
    SELECT NOT EXISTS (SELECT 1 FROM public.lessons WHERE video_id = media_id)
        OR EXISTS (
            SELECT 1 FROM public.lessons l
            JOIN public.chapters ch ON ch.id = l.chapter_id
            JOIN public.courses c ON c.id = ch.course_id
            WHERE l.video_id = media_id AND c.status = 'published'
              AND (l.is_free OR c.is_free OR EXISTS (
                  SELECT 1 FROM public.course_enrollments e
                  WHERE e.course_id = c.id AND e.user_id::text = viewer_id AND e.status = 'active'
              ))
        )
        OR EXISTS (SELECT 1 FROM public.user_profiles WHERE id::text = viewer_id AND is_admin);
$$;
REVOKE ALL ON FUNCTION public.course_video_playable(text, text) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION public.course_video_playable(text, text) TO zood_app;
COMMIT;
