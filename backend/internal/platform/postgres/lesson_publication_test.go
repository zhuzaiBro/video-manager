package postgres

import (
	"context"
	"os"
	"testing"

	"github.com/zood/video-manager/internal/platform"
)

func TestLessonPublication(t *testing.T) {
	app := createFixture(t, startIsolatedPostgres(t))
	admin := openDB(t, "postgres://postgres@127.0.0.1:55499/zood_test?sslmode=disable")
	const lessonID = "00000000-0000-4000-8000-000000000001"
	const editorID = "00000000-0000-4000-8000-000000000002"
	_, err := admin.Exec(`
		ALTER TABLE public.user_profiles ADD is_admin boolean DEFAULT false;
		INSERT INTO public.user_profiles VALUES ('00000000-0000-4000-8000-000000000002', true);
		CREATE TABLE public.courses (id int PRIMARY KEY, status text);
		CREATE TABLE public.chapters (id int PRIMARY KEY, course_id int);
		CREATE TABLE public.lessons (id uuid PRIMARY KEY, chapter_id int, title text, video_id text,
			video_url text, sort_order int, updated_at timestamptz);
		INSERT INTO public.courses VALUES (1, 'published');
		INSERT INTO public.chapters VALUES (1, 1);
		INSERT INTO public.lessons (id, chapter_id, title, video_id)
			VALUES ('00000000-0000-4000-8000-000000000001', 1, 'lesson', 'video');
		ALTER TABLE public.lessons ENABLE ROW LEVEL SECURITY;
		CREATE POLICY "Users can view lessons of published courses" ON public.lessons FOR SELECT USING (true);
		CREATE POLICY editors ON public.lessons FOR ALL TO authenticated USING
			(EXISTS (SELECT 1 FROM public.user_profiles WHERE id = auth.uid() AND is_admin));
		GRANT SELECT ON public.courses, public.chapters, public.lessons TO anon, authenticated;
		GRANT UPDATE ON public.lessons TO authenticated;`)
	if err != nil {
		t.Fatal(err)
	}
	migration, err := os.ReadFile("../../../migrations/012_lesson_publication.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := admin.Exec(string(migration)); err != nil {
		t.Fatal(err)
	}
	source, err := Open(app)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { source.db.Close() })
	ctx := context.Background()
	svc := platform.NewService(source, nil, "postgres")
	editor := platform.Caller{UserID: editorID, Token: "session"}
	student := platform.Caller{UserID: "00000000-0000-4000-8000-000000000003", Token: "session"}
	query := platform.Query{Table: "lessons", Select: "id,is_published"}
	check := func(visible bool) {
		t.Helper()
		rows, err := source.Select(ctx, student, query)
		if err != nil || (len(rows.Rows) > 0) != visible {
			t.Fatalf("student rows: %v, %v", rows.Rows, err)
		}
		var allowed bool
		if err := source.db.QueryRow("SELECT public.course_video_playable($1,$2)", "video", student.UserID).Scan(&allowed); err != nil || allowed != visible {
			t.Fatalf("student playback: %v, %v", allowed, err)
		}
		if err := source.db.QueryRow("SELECT public.course_video_playable($1,$2)", "video", editorID).Scan(&allowed); err != nil || !allowed {
			t.Fatalf("editor preview: %v, %v", allowed, err)
		}
	}
	check(true)
	if _, err := svc.SaveLesson(ctx, student, lessonID, map[string]any{"isPublished": false}, false); err == nil {
		t.Fatal("student changed publication")
	}
	for _, value := range []bool{false, true} {
		updated, err := svc.SaveLesson(ctx, editor, lessonID, map[string]any{"isPublished": value}, false)
		if err != nil || updated["is_published"] != value {
			t.Fatalf("update: %v, %v", updated, err)
		}
		check(value)
	}
	if _, err := admin.Exec("UPDATE public.courses SET status='archived'"); err != nil {
		t.Fatal(err)
	}
	check(false)
}
