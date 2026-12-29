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

func TestInlineHandoutsFollowLessonAccess(t *testing.T) {
	const course = "11111111-1111-4111-8111-111111111111"
	const chapter = "22222222-2222-4222-8222-222222222222"
	const lesson = "33333333-3333-4333-8333-333333333333"
	c := map[string]any{"id": course, "status": "published", "is_free": false}
	l := map[string]any{"id": lesson, "chapter_id": chapter, "title": "lesson", "video_id": "video", "content_html": "<p>private</p>", "content_markdown": "private"}
	p := map[string]any{"is_admin": false}
	src := &fakeSource{tables: map[string][]map[string]any{
		"courses": {c}, "chapters": {{"id": chapter, "course_id": course}}, "lessons": {l}, "user_profiles": {p},
	}}
	svc := NewService(src, nil, "postgres")
	user := Caller{UserID: "44444444-4444-4444-8444-444444444444", Token: "test"}
	check := func(who Caller, want bool) {
		t.Helper()
		body, e := svc.CourseDetail(context.Background(), who, course)
		if e != nil {
			t.Fatal(e)
		}
		x := body["chapters"].([]map[string]any)[0]["lessons"].([]map[string]any)[0]
		if x["hasVideo"] == false && (x["hasDocument"] != true || x["isLocked"] != !want) {
			t.Fatal("incorrect document-only access")
		}
		if !who.SignedIn() && x["hasVideo"] == true {
			trial := l["is_free"] == true && c["status"] == "published"
			if x["isLocked"] != !trial || (x["accessReason"] == "login") == trial ||
				(x["videoId"] == l["video_id"]) != trial || x["videoUrl"] != nil || x["coursewareUrl"] != nil {
				t.Fatal("incorrect guest playback permissions")
			}
		}
		if x["title"] != "lesson" || (want && (x["contentHtml"] != l["content_html"] || x["contentMarkdown"] != l["content_markdown"])) || (!want && (x["contentHtml"] != nil || x["contentMarkdown"] != nil)) {
			t.Fatalf("incorrect reading permissions, want %v", want)
		}
		if k, err := svc.coursewareKey(context.Background(), who, course, lesson); err == nil || k != "" {
			t.Fatal("inline lesson cannot sign a PDF URL")
		}
	}
	w := perform(testRouter(src), "GET", "/api/platform/courses/"+course, "", "")
	if w.Code != 200 || w.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatal("course must not be cached")
	}
	check(Caller{}, false)
	check(user, false)
	l["is_free"] = true
	check(user, true)
	check(Caller{}, false)
	l["is_free"] = false
	src.tables["course_enrollments"] = []map[string]any{{"id": course, "status": "active"}}
	check(user, true)
	c["status"] = "draft"
	check(user, false)
	p["is_admin"] = true
	check(user, true)
	c["status"] = "published"
	p["is_admin"] = false
	delete(src.tables, "course_enrollments")
	l["video_id"] = ""
	check(Caller{}, false)
	check(user, false)
	l["is_free"] = true
	check(Caller{}, true)
}
