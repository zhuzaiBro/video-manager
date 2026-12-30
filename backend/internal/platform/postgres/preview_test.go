package postgres

import (
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/zood/video-manager/internal/config"
	"github.com/zood/video-manager/internal/handler"
	"github.com/zood/video-manager/internal/repository"
	"github.com/zood/video-manager/internal/service"
)

func TestPreviewWithoutPlaybackTicket(t *testing.T) {
	app := createFixture(t, startIsolatedPostgres(t))
	db := openDB(t, "postgres://postgres@127.0.0.1:55499/zood_test?sslmode=disable")
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := db.Exec(sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`CREATE TABLE videos(id uuid PRIMARY KEY, status text, m3u8_path text);
	      CREATE TABLE courses(id int PRIMARY KEY, status text);
	      CREATE TABLE chapters(id int PRIMARY KEY, course_id int);
	      CREATE TABLE lessons(chapter_id int, video_id text, is_free bool);
	      INSERT INTO courses VALUES (1, 'published');
	      INSERT INTO chapters VALUES (1, 1);
	      GRANT SELECT ON videos TO zood_app;
	      GRANT SELECT ON courses,chapters,lessons TO anon;`)
	id := uuid.NewString()
	exec("INSERT INTO videos VALUES ($1,'ready','index.m3u8')", id)
	exec("INSERT INTO lessons VALUES (1,$1,true)", id)
	src, err := Open(app)
	if err != nil {
		t.Fatal(err)
	}
	defer src.db.Close()
	repo, err := repository.NewDB(app)
	if err != nil {
		t.Fatal(err)
	}
	pool, err := repo.DB.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	// No login, Redis ticket store or watch accounting is available here.
	svc := service.NewPlaybackService(&config.Config{APIBaseURL: "https://video.example/"}, repository.NewVideoRepository(repo), nil, nil, nil)
	svc.SetPlatformDB(src.Pool(), src.IsPublishedPreview)
	h := handler.NewVideoHandler(nil, svc)
	r := gin.New()
	r.GET("/api/videos/:id/preview", h.Preview)
	r.GET("/api/videos/:id/preview/:filepath", h.PreviewMedia)
	get := func(file string, want int) string {
		t.Helper()
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest("GET", "/api/videos/"+id+"/preview"+file, nil))
		if w.Code != want {
			t.Fatalf("%s: %d %s", file, w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	expected := `{"playUrl":"https://video.example/api/videos/` + id + `/preview/index.m3u8"}`
	for range 2 {
		if got := get("", 200); got != expected {
			t.Fatalf("expected stable public URL, got %s", got)
		}
	}
	exec("UPDATE lessons SET is_free = false")
	for _, path := range []string{"", "/index.m3u8", "/init.mp4", "/index0.m4s", "/index.m3u8?startup=1", "/index.m3u8?startup=native", "/intro_123_init.mp4", "/intro_123_index0.m4s"} {
		get(path, 404)
	}
	exec("UPDATE lessons SET is_free = true; UPDATE courses SET status = 'archived'")
	get("/index.m3u8", 404)
	get("/index.m3u8?startup=native", 404)
	get("/index0.m4s", 404)
}
