package platform

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
)

type CourseNote struct {
	LessonID string
	Kind     string
	Body     string
	ParentID string
}

type courseNoteStore interface {
	CourseNotes(context.Context, Caller, string, string, string, int, int) ([]map[string]any, error)
	SubmitCourseNote(context.Context, Caller, string, CourseNote) (string, error)
	ReviewCourseNote(context.Context, Caller, string, string) (bool, error)
}

func (h *Handler) notesStore(c *gin.Context) courseNoteStore {
	c.Header("Cache-Control", "private, no-store")
	c.Header("Vary", "Authorization, Origin")
	store, ok := h.service.source.(courseNoteStore)
	if !ok {
		writeErr(c, NewError(http.StatusServiceUnavailable, "UNAVAILABLE", "笔记服务暂不可用"))
	}
	return store
}

func (h *Handler) listCourseNotes(c *gin.Context, caller Caller) {
	courseID, lessonID := c.Param("id"), c.Query("lessonId")
	if !IsUUID(courseID) || !IsUUID(lessonID) {
		writeErr(c, invalid("请选择课程和课时"))
		return
	}
	// The course view always uses public + own scope, including for admins.
	h.notePage(c, caller, courseID, lessonID, "")
}

func (h *Handler) moderationQueue(c *gin.Context, caller Caller) {
	if err := h.service.requireAdmin(c.Request.Context(), caller); err != nil {
		writeErr(c, err)
		return
	}
	status := c.DefaultQuery("status", "pending")
	if status != "pending" && status != "approved" && status != "rejected" {
		writeErr(c, invalid("审核状态不正确"))
		return
	}
	h.notePage(c, caller, "", "", status)
}

func (h *Handler) notePage(c *gin.Context, caller Caller, courseID, lessonID, status string) {
	store := h.notesStore(c)
	if store == nil {
		return
	}
	offset, err := strconv.Atoi(c.DefaultQuery("offset", "0"))
	if err != nil || offset < 0 || offset > 100000 {
		writeErr(c, invalid("分页参数不正确"))
		return
	}
	const size = 20
	rows, err := store.CourseNotes(c.Request.Context(), caller, courseID, lessonID, status, offset, size+1)
	if err != nil {
		writeErr(c, NewError(500, "READ_FAILED", "暂时无法加载笔记和讨论"))
		return
	}
	more := len(rows) > size
	if more {
		rows = rows[:size]
	}
	if rows == nil {
		rows = []map[string]any{}
	}
	writeResult(c, gin.H{"notes": rows, "hasMore": more}, nil)
}

func (h *Handler) submitCourseNote(c *gin.Context, caller Caller) {
	store := h.notesStore(c)
	if store == nil {
		return
	}
	if err := h.service.requireUser(caller); err != nil {
		writeErr(c, err)
		return
	}
	data, err := readBody(c)
	if err != nil {
		writeErr(c, err)
		return
	}
	note := CourseNote{LessonID: stringField(data, "lessonId"), Kind: stringField(data, "kind"),
		Body: stringField(data, "body"), ParentID: stringField(data, "parentId")}
	if !IsUUID(c.Param("id")) || !IsUUID(note.LessonID) || (note.Kind != "note" && note.Kind != "discussion") ||
		(note.ParentID != "" && (!IsUUID(note.ParentID) || note.Kind != "discussion")) {
		writeErr(c, invalid("课时、内容类型或回复对象不正确"))
		return
	}
	if note.Body == "" || strings.ContainsRune(note.Body, 0) || utf8.RuneCountInString(note.Body) > 2000 {
		writeErr(c, invalid("请输入 1 至 2000 字的内容"))
		return
	}
	id, err := store.SubmitCourseNote(c.Request.Context(), caller, c.Param("id"), note)
	if err != nil {
		writeErr(c, NewError(500, "SUBMIT_FAILED", "提交失败，请稍后重试"))
		return
	}
	if id == "" {
		writeErr(c, notFound("课时或回复对象不可用，请刷新后重试"))
		return
	}
	writeResult(c, gin.H{"id": id, "status": "pending"}, nil)
}

func (h *Handler) reviewCourseNote(c *gin.Context, caller Caller) {
	if err := h.service.requireAdmin(c.Request.Context(), caller); err != nil {
		writeErr(c, err)
		return
	}
	store := h.notesStore(c)
	if store == nil {
		return
	}
	data, err := readBody(c)
	if err != nil {
		writeErr(c, err)
		return
	}
	status := stringField(data, "status")
	if !IsUUID(c.Param("id")) || (status != "approved" && status != "rejected") {
		writeErr(c, invalid("审核操作不正确"))
		return
	}
	updated, err := store.ReviewCourseNote(c.Request.Context(), caller, c.Param("id"), status)
	if err != nil {
		writeErr(c, NewError(500, "REVIEW_FAILED", "审核失败，请稍后重试"))
		return
	}
	if !updated {
		writeErr(c, NewError(409, "ALREADY_REVIEWED", "该内容已处理或不存在，请刷新"))
		return
	}
	writeResult(c, gin.H{"status": status}, nil)
}
