BEGIN;
SET LOCAL lock_timeout = '4s';
CREATE TABLE public.course_notes (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    lesson_id uuid NOT NULL REFERENCES public.lessons(id) ON DELETE CASCADE,
    author_id uuid NOT NULL DEFAULT auth.uid() REFERENCES public.user_profiles(id) ON DELETE CASCADE,
    kind text NOT NULL CHECK (kind IN ('note', 'discussion')),
    body text NOT NULL CHECK (length(btrim(body)) BETWEEN 1 AND 2000 AND length(body) <= 2000),
    parent_id uuid REFERENCES public.course_notes(id) ON DELETE SET NULL,
    status text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'approved', 'rejected')),
    created_at timestamptz NOT NULL DEFAULT now(),
    reviewed_at timestamptz,
    reviewed_by uuid,
    CHECK (parent_id IS NULL OR kind = 'discussion'),
    CHECK ((status = 'pending' AND reviewed_at IS NULL AND reviewed_by IS NULL)
        OR (status <> 'pending' AND reviewed_at IS NOT NULL AND reviewed_by IS NOT NULL))
);
CREATE INDEX course_notes_lesson ON public.course_notes (lesson_id, created_at DESC, id DESC);
CREATE INDEX course_notes_review ON public.course_notes (status, created_at DESC, id DESC);
CREATE INDEX course_notes_author ON public.course_notes (author_id);
CREATE INDEX course_notes_parent ON public.course_notes (parent_id) WHERE parent_id IS NOT NULL;

ALTER TABLE public.course_notes ENABLE ROW LEVEL SECURITY;
REVOKE ALL ON public.course_notes FROM PUBLIC, anon, authenticated;
GRANT SELECT ON public.course_notes TO anon, authenticated;
GRANT INSERT (lesson_id, kind, body, parent_id) ON public.course_notes TO authenticated;
GRANT UPDATE (status, reviewed_at, reviewed_by) ON public.course_notes TO authenticated;

CREATE POLICY visible_notes ON public.course_notes FOR SELECT USING (
    (status = 'approved' OR author_id = (SELECT auth.uid()))
    AND EXISTS (SELECT 1 FROM public.lessons l
        JOIN public.chapters ch ON ch.id = l.chapter_id
        JOIN public.courses c ON c.id = ch.course_id
        WHERE l.id = course_notes.lesson_id AND c.status = 'published')
);
CREATE POLICY review_queue ON public.course_notes FOR SELECT TO authenticated USING (
    EXISTS (SELECT 1 FROM public.user_profiles WHERE id = (SELECT auth.uid()) AND is_admin)
);
CREATE POLICY submit_note ON public.course_notes FOR INSERT TO authenticated WITH CHECK (
    author_id = (SELECT auth.uid()) AND status = 'pending'
    AND EXISTS (SELECT 1 FROM public.lessons l
        JOIN public.chapters ch ON ch.id = l.chapter_id
        JOIN public.courses c ON c.id = ch.course_id
        WHERE l.id = course_notes.lesson_id AND c.status = 'published')
);
-- A self-join inside the insert policy would recursively expand its own RLS.
-- Check replies under the caller's normal SELECT policy before the insert.
CREATE FUNCTION public.check_course_note_reply() RETURNS trigger
LANGUAGE plpgsql SET search_path = '' AS $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM public.course_notes
        WHERE id = NEW.parent_id AND lesson_id = NEW.lesson_id AND status = 'approved') THEN
        RETURN NULL;
    END IF;
    RETURN NEW;
END;
$$;
CREATE TRIGGER course_note_reply BEFORE INSERT ON public.course_notes
    FOR EACH ROW WHEN (NEW.parent_id IS NOT NULL) EXECUTE FUNCTION public.check_course_note_reply();
CREATE POLICY moderate_note ON public.course_notes FOR UPDATE TO authenticated
    USING (status = 'pending' AND EXISTS (
        SELECT 1 FROM public.user_profiles WHERE id = (SELECT auth.uid()) AND is_admin))
    WITH CHECK (status IN ('approved', 'rejected') AND reviewed_by = (SELECT auth.uid()));
COMMIT;
