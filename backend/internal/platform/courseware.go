package platform

import (
	"context"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
)

// Use the same access decision as the player. Never sign a URL or object key supplied by a client.
func (s *Service) coursewareKey(ctx context.Context, caller Caller, courseID, lessonID string) (string, error) {
	if !caller.SignedIn() {
		return "", unauthorized("未登录")
	}
	if !IsUUID(courseID) || !IsUUID(lessonID) {
		return "", invalid("课程或课时标识不合法")
	}
	detail, err := s.CourseDetail(ctx, caller, courseID)
	if err != nil {
		return "", err
	}
	course, _ := detail["course"].(map[string]any)
	if course["id"] != courseID || (course["status"] != "published" && course["accessSource"] != "admin") {
		return "", notFound("课程不存在")
	}
	chapters, _ := detail["chapters"].([]map[string]any)
	for _, chapter := range chapters {
		lessons, _ := chapter["lessons"].([]map[string]any)
		for _, lesson := range lessons {
			if lesson["id"] != lessonID || lesson["coursewareUrl"] != "/api/courses/"+courseID+"/courseware/"+lessonID {
				continue
			}
			if !boolField(course, "hasAccess") && !boolField(lesson, "isFree") {
				return "", forbidden("请先开通课程")
			}
			return "platform/lesson-courseware/" + courseID + "/" + lessonID + ".pdf", nil
		}
	}
	return "", notFound("课件不存在")
}

func (h *Handler) courseware(c *gin.Context, caller Caller) {
	c.Header("Cache-Control", "private, no-store")
	key, err := h.service.coursewareKey(c.Request.Context(), caller, c.Param("id"), c.Param("lessonId"))
	if err != nil {
		writeErr(c, err)
		return
	}
	if h.blob == nil {
		writeErr(c, NewError(http.StatusServiceUnavailable, "STORAGE_UNAVAILABLE", "课件存储暂不可用"))
		return
	}
	link, err := h.blob.PresignedGetURL(c.Request.Context(), key, 5*time.Minute)
	if err != nil {
		writeErr(c, NewError(http.StatusBadGateway, "STORAGE_UNAVAILABLE", "课件暂时不可用"))
		return
	}
	c.JSON(http.StatusOK, gin.H{"url": link})
}
