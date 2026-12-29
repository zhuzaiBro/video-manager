package postgres

import (
	"context"
	"os"
	"testing"

	"github.com/zood/video-manager/internal/platform"
)

func TestCoursePublication(t *testing.T) {
	app := createFixture(t, startIsolatedPostgres(t))
	db := openDB(t, "postgres://postgres@127.0.0.1:55499/zood_test?sslmode=disable")
	const courseID = "00000000-0000-4000-8000-000000000001"
	const editorID = "00000000-0000-4000-8000-000000000002"
	_, err := db.Exec(`
		ALTER TABLE public.user_profiles ADD is_admin boolean DEFAULT false;
		INSERT INTO public.user_profiles VALUES ('00000000-0000-4000-8000-000000000002', true);
		CREATE TABLE public.courses (id uuid PRIMARY KEY, title text, status text, description text,
			category text, tags jsonb, cover_image_url text, price int, is_free bool, sort_order int,
			created_at timestamptz, updated_at timestamptz, created_by uuid);
		CREATE TABLE public.chapters (id uuid PRIMARY KEY, course_id uuid);
		CREATE TABLE public.course_enrollments (course_id uuid, user_id uuid, status text);
		CREATE TABLE public.lessons (id uuid PRIMARY KEY, chapter_id uuid, video_id text, duration int);
		INSERT INTO public.courses (id,title,status) VALUES ('00000000-0000-4000-8000-000000000001','QA','draft');
		INSERT INTO public.chapters VALUES ('00000000-0000-4000-8000-000000000003','00000000-0000-4000-8000-000000000001');
		INSERT INTO public.lessons VALUES ('00000000-0000-4000-8000-000000000004','00000000-0000-4000-8000-000000000003','video',75);
		ALTER TABLE public.lessons ADD COLUMN is_free boolean DEFAULT false;
		ALTER TABLE public.courses ENABLE ROW LEVEL SECURITY;
		CREATE POLICY published ON public.courses FOR SELECT USING (status = 'published');
		CREATE POLICY editors ON public.courses FOR ALL TO authenticated USING
			(EXISTS (SELECT 1 FROM public.user_profiles WHERE id = auth.uid() AND is_admin));
		GRANT SELECT ON public.courses, public.chapters, public.lessons TO anon, authenticated;
		GRANT UPDATE ON public.courses TO authenticated;`)
	if err != nil {
		t.Fatal(err)
	}
	migration, err := os.ReadFile("../../../migrations/012_course_publication.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(string(migration)); err != nil {
		t.Fatal(err)
	}
	migration, err = os.ReadFile("../../../migrations/015_course_playback_access.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(string(migration)); err != nil {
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
	student := platform.Caller{UserID: "00000000-0000-4000-8000-000000000005", Token: "session"}
	if _, err := svc.UpdateCourse(ctx, student, courseID, map[string]any{"status": "published"}); err == nil {
		t.Fatal("student changed publication")
	}
	for _, status := range []string{"published", "archived", "published"} {
		updated, err := svc.UpdateCourse(ctx, editor, courseID, map[string]any{"status": status})
		if err != nil || updated["status"] != status {
			t.Fatalf("course update: %v, %v", updated, err)
		}
		visible := status == "published"
		for _, free := range []bool{false, true} {
			if _, err := db.Exec("UPDATE public.lessons SET is_free = $1", free); err != nil {
				t.Fatal(err)
			}
			if ok, err := source.IsPublishedPreview(ctx, "video"); err != nil || ok != (visible && free) {
				t.Fatalf("trial access (%s, %v): %v, %v", status, free, ok, err)
			}
			if ok, err := source.IsPublishedPreview(ctx, "other"); err != nil || ok {
				t.Fatal("unbound video offered as a preview")
			}
			var allowed bool
			if err := source.db.QueryRow("SELECT public.course_video_playable($1,$2)", "video", student.UserID).Scan(&allowed); err != nil || allowed != (visible && free) {
				t.Fatalf("unenrolled playback (%s, %v): %v %v", status, free, allowed, err)
			}
		}
		rows, err := svc.ListCourses(ctx, student, "", false)
		if err != nil || (len(rows.Rows) > 0) != visible {
			t.Fatalf("student catalog: %v, %v", rows, err)
		}
		if visible && (rows.Rows[0]["lessonCount"] != 1 || rows.Rows[0]["totalDuration"] != 75) {
			t.Fatalf("course content: %v", rows)
		}
		var allowed bool
		if err := source.db.QueryRow("SELECT public.course_video_playable($1,$2)", "video", student.UserID).Scan(&allowed); err != nil || allowed != visible {
			t.Fatalf("student playback: %v, %v", allowed, err)
		}
		if err := source.db.QueryRow("SELECT public.course_video_playable($1,$2)", "video", editorID).Scan(&allowed); err != nil || !allowed {
			t.Fatalf("editor preview: %v, %v", allowed, err)
		}
	}
	if _, err := db.Exec("UPDATE public.lessons SET is_free=false"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO public.course_enrollments VALUES ($1,$2,'active')", courseID, student.UserID); err != nil {
		t.Fatal(err)
	}
	var allowed bool
	if err := source.db.QueryRow("SELECT public.course_video_playable($1,$2)", "video", student.UserID).Scan(&allowed); err != nil || !allowed {
		t.Fatal("active enrollment", err)
	}
	if ok, err := source.IsPublishedPreview(ctx, "video"); err != nil || ok {
		t.Fatal("private enrollment changed public trial", err)
	}
}
