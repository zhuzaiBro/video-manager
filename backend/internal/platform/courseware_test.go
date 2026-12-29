package platform

import (
	"context"
	"net/http"
	"testing"
)

func TestCoursewareAccess(t *testing.T) {
	const course = "11111111-1111-4111-8111-111111111111"
	const chapter = "22222222-2222-4222-8222-222222222222"
	const lesson = "33333333-3333-4333-8333-333333333333"
	const url = "/api/courses/" + course + "/courseware/" + lesson
	c := map[string]any{"id": course, "status": "draft"}
	l := map[string]any{"id": lesson, "chapter_id": chapter, "courseware_url": url}
	p := map[string]any{"is_admin": false}
	source := &fakeSource{tables: map[string][]map[string]any{
		"courses": {c}, "chapters": {{"id": chapter, "course_id": course}}, "lessons": {l}, "user_profiles": {p},
	}}
	svc := NewService(source, nil, "postgres")
	user := Caller{UserID: "44444444-4444-4444-8444-444444444444", Token: "test"}
	check := func(who Caller, id string, allowed bool) {
		t.Helper()
		k, e := svc.coursewareKey(context.Background(), who, course, id)
		if allowed && (e != nil || k != "platform/lesson-courseware/"+course+"/"+lesson+".pdf") {
			t.Fatalf("key %q, err %v", k, e)
		}
		if !allowed && (e == nil || k != "") {
			t.Fatalf("access should fail, got %q", k)
		}
	}
	if w := perform(testRouter(source), "GET", "/api/platform/courses/"+course+"/courseware/"+lesson, "", ""); w.Code != http.StatusUnauthorized {
		t.Fatal(w.Code)
	}
	check(Caller{}, lesson, false)
	check(user, lesson, false)
	p["is_admin"] = true
	check(user, lesson, true)
	p["is_admin"] = false
	c["status"] = "published"
	check(user, lesson, false)
	l["is_free"] = true
	check(user, lesson, true)
	l["is_free"] = false
	source.tables["course_enrollments"] = []map[string]any{{"status": "active", "id": course}}
	check(user, lesson, true)
	check(user, chapter, false)
	check(user, "../invalid", false)
	l["courseware_url"] = "https://example.org/other"
	check(user, lesson, false)
}
