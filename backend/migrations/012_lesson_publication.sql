BEGIN;
ALTER TABLE public.lessons ADD COLUMN IF NOT EXISTS is_published boolean NOT NULL DEFAULT true;

ALTER POLICY "Users can view lessons of published courses" ON public.lessons
USING (is_published AND EXISTS (
    SELECT 1 FROM public.chapters ch JOIN public.courses c ON c.id = ch.course_id
    WHERE ch.id = lessons.chapter_id AND c.status = 'published'
));

-- A media asset may be shared by several lessons or used outside the course catalog.
CREATE OR REPLACE FUNCTION public.course_video_playable(media_id text, viewer_id text)
RETURNS boolean LANGUAGE sql STABLE SECURITY DEFINER SET search_path = '' AS $$
    SELECT NOT EXISTS (SELECT 1 FROM public.lessons WHERE video_id = media_id)
        OR EXISTS (
            SELECT 1 FROM public.lessons l
            JOIN public.chapters ch ON ch.id = l.chapter_id
            JOIN public.courses c ON c.id = ch.course_id
            WHERE l.video_id = media_id AND l.is_published AND c.status = 'published'
        )
        OR EXISTS (SELECT 1 FROM public.user_profiles WHERE id::text = viewer_id AND is_admin);
$$;
REVOKE ALL ON FUNCTION public.course_video_playable(text, text) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION public.course_video_playable(text, text) TO zood_app;
COMMIT;
