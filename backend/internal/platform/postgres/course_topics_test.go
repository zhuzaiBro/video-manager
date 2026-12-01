package postgres

import (
	"context"
	"net/http"
	"os"
	"reflect"
	"testing"

	"github.com/zood/video-manager/internal/platform"
)

func TestCourseTopicMigrationAndEdit(t *testing.T) {
	appDSN := createFixture(t, startIsolatedPostgres(t))
	admin := openDB(t, "postgres://postgres@127.0.0.1:55499/zood_test?sslmode=disable")
	const id = "2afaa677-1f07-4d36-9b25-129a5fd346f1"
	if _, err := admin.Exec(`CREATE TABLE public.courses (id uuid PRIMARY KEY);
		GRANT SELECT, UPDATE ON public.courses TO authenticated;
		INSERT INTO public.courses VALUES ('2afaa677-1f07-4d36-9b25-129a5fd346f1')`); err != nil {
		t.Fatal(err)
	}
	migration, err := os.ReadFile("../../../migrations/011_course_topics.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := admin.Exec(string(migration)); err != nil {
		t.Fatal(err)
	}
	source, err := Open(appDSN)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = source.db.Close() })
	caller := platform.Caller{UserID: id, Token: "test-session"}
	query := platform.Query{Table: "courses", Select: "category,tags", Filters: []platform.Filter{{Column: "id", Op: "eq", Value: id}}}
	seed, err := source.Select(context.Background(), caller, query)
	if err != nil || len(seed.Rows) != 1 || seed.Rows[0]["category"] != "AI 应用开发" || !reflect.DeepEqual(seed.Rows[0]["tags"], []any{"Python", "LangChain", "LangGraph"}) {
		t.Fatalf("catalog seed: %#v, %v", seed, err)
	}
	_, err = source.Write(context.Background(), caller, http.MethodPatch, query, map[string]any{"category": nil, "tags": []string{}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := admin.Exec(string(migration)); err != nil {
		t.Fatal(err)
	}
	edited, err := source.Select(context.Background(), caller, query)
	if err != nil || len(edited.Rows) != 1 || edited.Rows[0]["category"] != nil || !reflect.DeepEqual(edited.Rows[0]["tags"], []any{}) {
		t.Fatalf("cleared topics after replay: %#v, %v", edited, err)
	}
}
