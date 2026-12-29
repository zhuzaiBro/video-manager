package postgres

import (
	"context"
	"os"
	"testing"

	"github.com/google/uuid"
	"github.com/zood/video-manager/internal/platform"
)

func TestCourseNotesVisibilityAndModeration(t *testing.T) {
	dsn := createFixture(t, startIsolatedPostgres(t))
	db := openDB(t, "postgres://postgres@127.0.0.1:55499/zood_test?sslmode=disable")
	setup := func(sql string, args ...any) {
		t.Helper()
		if _, err := db.Exec(sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	setup(`GRANT USAGE ON SCHEMA auth TO anon,authenticated;
        ALTER TABLE public.user_profiles ADD is_admin boolean DEFAULT false, ADD username text, ADD display_name text;
        CREATE POLICY public_profiles ON public.user_profiles FOR SELECT USING (true);
        CREATE TABLE public.courses (id uuid primary key, title text, status text);
        CREATE TABLE public.chapters (id uuid primary key, course_id uuid);
        CREATE TABLE public.lessons (id uuid primary key, chapter_id uuid, title text);
        GRANT SELECT ON public.user_profiles, public.courses,public.chapters,public.lessons TO anon,authenticated;`)
	migration, err := os.ReadFile("../../../migrations/014_course_notes.sql")
	if err != nil {
		t.Fatal(err)
	}
	setup(string(migration))
	course, chapter, lesson, other := uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString()
	setup("INSERT INTO public.courses VALUES ($1,'运营','published')", course)
	setup("INSERT INTO public.chapters VALUES ($1,$2)", chapter, course)
	setup("INSERT INTO public.lessons VALUES ($1,$2,'入门'),($3,$2,'进阶')", lesson, chapter, other)
	user := func(admin bool) platform.Caller {
		id := uuid.NewString()
		setup("INSERT INTO public.user_profiles (id,is_admin,display_name) VALUES ($1,$2,'学员甲')", id, admin)
		return platform.Caller{UserID: id, Token: "test"}
	}
	a, b, admin, guest := user(false), user(false), user(true), platform.Caller{}
	src, err := Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer src.db.Close()
	ctx := context.Background()
	list := func(c platform.Caller, status string, want int) []map[string]any {
		t.Helper()
		rows, err := src.CourseNotes(ctx, c, course, lesson, status, 0, 21)
		if err != nil || len(rows) != want {
			t.Fatalf("%s: want %d, got %v, %v", status, want, rows, err)
		}
		return rows
	}
	note := platform.CourseNote{LessonID: lesson, Kind: "note", Body: "先尝试，再复盘"}
	if _, err := src.SubmitCourseNote(ctx, guest, course, note); err == nil {
		t.Fatal("anonymous insert")
	}
	if _, err := src.queryMaps(ctx, a, `INSERT INTO course_notes (lesson_id,kind,body,status,reviewed_at,reviewed_by)
        VALUES ($1,'note','bypass','approved',now(),auth.uid()) RETURNING id`, []any{lesson}); err == nil {
		t.Fatal("spoofed approval")
	}
	id, err := src.SubmitCourseNote(ctx, a, course, note)
	if err != nil || id == "" {
		t.Fatalf("submit: %v", err)
	}
	mine := list(a, "", 1)[0]
	if mine["mine"] != true || mine["status"] != "pending" || mine["author"] != "学员甲" {
		t.Fatal(mine)
	}
	list(guest, "", 0)
	list(b, "", 0)
	list(admin, "", 0)
	list(admin, "pending", 1)
	list(a, "pending", 0)
	if rows, err := src.queryMaps(ctx, b, "SELECT * FROM course_notes", nil); err != nil || len(rows) != 0 {
		t.Fatal("RLS leaked pending content", err)
	}
	review := func(c platform.Caller, id, status string, want bool) {
		t.Helper()
		ok, err := src.ReviewCourseNote(ctx, c, id, status)
		if err != nil || ok != want {
			t.Fatalf("review: %v %v", ok, err)
		}
	}
	reply := platform.CourseNote{LessonID: lesson, Kind: "discussion", Body: "怎样复盘？", ParentID: id}
	if result, err := src.SubmitCourseNote(ctx, b, course, reply); err != nil || result != "" {
		t.Fatal("reply to pending", err)
	}
	review(a, id, "approved", false)
	review(admin, id, "approved", true)
	review(admin, id, "rejected", false)
	list(guest, "", 1)
	list(b, "", 1)
	reply.LessonID = other
	if result, err := src.SubmitCourseNote(ctx, b, course, reply); err != nil || result != "" {
		t.Fatal("cross lesson reply", err)
	}
	reply.LessonID = lesson
	rid, err := src.SubmitCourseNote(ctx, b, course, reply)
	if err != nil || rid == "" {
		t.Fatal(err)
	}
	list(a, "", 1)
	list(b, "", 2)
	if list(admin, "pending", 1)[0]["replyTo"] != note.Body {
		t.Fatal("missing reply context")
	}
	review(admin, rid, "rejected", true)
	list(admin, "rejected", 1)
	list(b, "", 2)
	list(guest, "", 1)
	list(a, "", 1)
	setup("UPDATE public.courses SET status='archived'")
	list(guest, "", 0)
	if res, err := src.SubmitCourseNote(ctx, a, course, note); err != nil || res != "" {
		t.Fatal("archived course", err)
	}
}
