package postgres

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/zood/video-manager/internal/platform"
)

func TestLessonProgressUpsert(t *testing.T) {
	dsn := createFixture(t, startIsolatedPostgres(t))
	db := openDB(t, "postgres://postgres@127.0.0.1:55499/zood_test?sslmode=disable")
	_, err := db.Exec(`
        CREATE TABLE public.lesson_progress (
          id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
          user_id uuid NOT NULL, lesson_id uuid NOT NULL, course_id uuid, video_id uuid,
          current_seconds int, duration_seconds int, progress_percent numeric(5,2),
          is_completed boolean, completed_at timestamptz, last_watched_at timestamptz,
          UNIQUE (user_id,lesson_id));
        ALTER TABLE public.lesson_progress ENABLE ROW LEVEL SECURITY;
        GRANT SELECT, INSERT, UPDATE ON public.lesson_progress TO authenticated;
        CREATE POLICY own_progress ON public.lesson_progress TO authenticated
          USING (user_id=auth.uid()) WITH CHECK (user_id=auth.uid());`)
	if err != nil {
		t.Fatal(err)
	}
	source, err := Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer source.db.Close()
	svc := platform.NewService(source, nil, "postgres")
	course, lesson, video := uuid.NewString(), uuid.NewString(), uuid.NewString()
	a, b := platform.Caller{UserID: uuid.NewString(), Token: "test"}, platform.Caller{UserID: uuid.NewString(), Token: "test"}
	ctx := context.Background()
	save := func(c platform.Caller, seconds float64) {
		t.Helper()
		_, err := svc.SaveProgress(ctx, c, map[string]any{"courseId": course, "lessonId": lesson, "videoId": video, "currentSeconds": seconds, "durationSeconds": 100.0})
		if err != nil {
			t.Fatal(err)
		}
	}
	save(a, 12)
	save(b, 20)
	save(a, 97)
	for caller, want := range map[platform.Caller]int{a: 97, b: 20} {
		res, err := svc.ListProgress(ctx, caller, course, "")
		if err != nil {
			t.Fatal(err)
		}
		got := res["progress"].(map[string]any)
		if got["user_id"] != caller.UserID || got["current_seconds"] != int64(want) || got["is_completed"] != (want >= 95) {
			t.Fatalf("unexpected saved progress: %#v", got)
		}
	}
}
