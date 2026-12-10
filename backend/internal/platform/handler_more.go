package platform

import (
	"errors"
	"github.com/zood/video-manager/internal/support"
	"io"

	"github.com/gin-gonic/gin"
)

func (h *Handler) interviewHome(c *gin.Context, caller Caller) {
	row, err := h.service.InterviewHome(c.Request.Context(), caller, c.Query("tag"), c.Query("role"))
	writeResult(c, row, err)
}

func (h *Handler) claimReferral(c *gin.Context, caller Caller) {
	body, err := readBody(c)
	if err != nil {
		writeErr(c, err)
		return
	}
	row, err := h.service.ClaimReferral(c.Request.Context(), caller, stringField(body, "referrerUserId"), stringField(body, "sourceCollectionId"), stringField(body, "sourceUrl"))
	writeResult(c, row, err)
}

func (h *Handler) adminStudy(c *gin.Context, caller Caller) {
	row, err := h.service.AdminStudy(c.Request.Context(), caller, c.Request.URL.Query())
	writeResult(c, row, err)
}

func (h *Handler) syncProfiles(c *gin.Context, caller Caller) {
	row, err := h.service.SyncMissingProfiles(c.Request.Context(), caller)
	writeResult(c, row, err)
}

func (h *Handler) grantMembership(c *gin.Context, caller Caller) {
	body, err := readBody(c)
	if err != nil {
		writeErr(c, err)
		return
	}
	vip := 1
	if raw, present := body["vipLevel"]; present {
		level, ok := numberValue(raw)
		if !ok || level != float64(int(level)) {
			writeErr(c, invalid("会员等级必须是 0-5 的整数"))
			return
		}
		vip = int(level)
	}
	consultation := 0
	if raw, present := body["consultationRequestId"]; present {
		id, ok := numberValue(raw)
		if !ok || id <= 0 || id != float64(int(id)) {
			writeErr(c, invalid("咨询单 ID 必须是正整数"))
			return
		}
		consultation = int(id)
	}
	row, err := h.service.GrantMembership(c.Request.Context(), caller, c.Param("id"), vip, consultation)
	writeResult(c, row, err)
}

func (h *Handler) telegramWebhook(c *gin.Context) {
	body, err := io.ReadAll(io.LimitReader(c.Request.Body, 1<<20))
	if err != nil {
		writeErr(c, invalid("请求体无法读取"))
		return
	}
	if h.service.support != nil && (h.service.webhookSecret == "" || h.service.support.HasBot(c.Request.Context())) {
		answer, err := h.service.support.Webhook(c.Request.Context(), c.GetHeader("X-Telegram-Bot-Api-Secret-Token"), body)
		if errors.Is(err, support.ErrWebhook) {
			writeErr(c, unauthorized("Unauthorized"))
			return
		}
		if answer == nil {
			answer = gin.H{"ok": true}
		}
		supportResult(c, answer, err)
		return
	}
	status, payload, err := h.service.HandleTelegram(c.Request.Context(), c.GetHeader("X-Telegram-Bot-Api-Secret-Token"), body)
	if err != nil {
		writeErr(c, err)
		return
	}
	c.JSON(status, payload)
}

func (h *Handler) getCollection(c *gin.Context, caller Caller) {
	row, err := h.service.GetCollection(c.Request.Context(), caller, c.Param("id"))
	writeResult(c, row, err)
}

func (h *Handler) sitemap(c *gin.Context, caller Caller) {
	row, err := h.service.Sitemap(c.Request.Context(), caller)
	writeResult(c, row, err)
}

func (h *Handler) setPostCategories(c *gin.Context, caller Caller) {
	body, err := readBody(c)
	if err != nil {
		writeErr(c, err)
		return
	}
	raw, _ := body["categoryIds"].([]any)
	ids := make([]string, 0, len(raw))
	for _, item := range raw {
		text, _ := item.(string)
		ids = append(ids, text)
	}
	err = h.service.SetPostCategories(c.Request.Context(), caller, c.Param("id"), ids)
	writeResult(c, gin.H{"ok": err == nil}, err)
}

func (h *Handler) getQuestion(c *gin.Context, caller Caller) {
	row, err := h.service.GetQuestion(c.Request.Context(), caller, c.Param("id"))
	writeResult(c, row, err)
}

func (h *Handler) profileCenter(c *gin.Context, caller Caller) {
	row, err := h.service.ProfileCenter(c.Request.Context(), caller)
	writeResult(c, row, err)
}

func (h *Handler) adminQuestions(c *gin.Context, caller Caller) {
	result, err := h.service.AdminQuestions(c.Request.Context(), caller, c.Query("collectionId"), c.Query("q"))
	writeResult(c, gin.H{"questions": result.Rows}, err)
}

func (h *Handler) createQuestion(c *gin.Context, caller Caller) {
	body, err := readBody(c)
	if err != nil {
		writeErr(c, err)
		return
	}
	row, err := h.service.SaveQuestion(c.Request.Context(), caller, "", body, true)
	writeResult(c, gin.H{"question": row}, err)
}

func (h *Handler) updateQuestion(c *gin.Context, caller Caller) {
	body, err := readBody(c)
	if err != nil {
		writeErr(c, err)
		return
	}
	row, err := h.service.SaveQuestion(c.Request.Context(), caller, c.Param("id"), body, false)
	writeResult(c, gin.H{"question": row}, err)
}

func (h *Handler) deleteQuestion(c *gin.Context, caller Caller) {
	err := h.service.DeleteQuestion(c.Request.Context(), caller, c.Param("id"))
	writeResult(c, gin.H{"ok": true}, err)
}

func (h *Handler) createSubmission(c *gin.Context, caller Caller) {
	body, err := readBody(c)
	if err != nil {
		writeErr(c, err)
		return
	}
	row, err := h.service.CreateSubmission(c.Request.Context(), caller, body)
	writeResult(c, gin.H{"submission": row}, err)
}

func (h *Handler) saveResume(c *gin.Context, caller Caller) {
	body, err := readBody(c)
	if err != nil {
		writeErr(c, err)
		return
	}
	err = h.service.SaveResumeRecord(c.Request.Context(), caller, body)
	writeResult(c, gin.H{"ok": err == nil}, err)
}

func (h *Handler) reserveFaucet(c *gin.Context, caller Caller) {
	body, err := readBody(c)
	if err != nil {
		writeErr(c, err)
		return
	}
	row, err := h.service.ReserveFaucet(c.Request.Context(), caller, stringField(body, "walletAddress"), stringField(body, "network"), c.ClientIP())
	writeResult(c, gin.H{"reservation": row}, err)
}

func (h *Handler) confirmFaucet(c *gin.Context, caller Caller) {
	body, err := readBody(c)
	if err != nil {
		writeErr(c, err)
		return
	}
	err = h.service.FinishFaucet(c.Request.Context(), caller, c.Param("id"), stringField(body, "txHash"), false)
	writeResult(c, gin.H{"ok": err == nil}, err)
}

func (h *Handler) releaseFaucet(c *gin.Context, caller Caller) {
	err := h.service.FinishFaucet(c.Request.Context(), caller, c.Param("id"), "", true)
	writeResult(c, gin.H{"ok": err == nil}, err)
}

func (h *Handler) createCourse(c *gin.Context, caller Caller) {
	body, err := readBody(c)
	if err != nil {
		writeErr(c, err)
		return
	}
	row, err := h.service.CreateCourse(c.Request.Context(), caller, body)
	writeResult(c, gin.H{"course": row}, err)
}

func (h *Handler) createChapter(c *gin.Context, caller Caller) {
	body, err := readBody(c)
	if err != nil {
		writeErr(c, err)
		return
	}
	row, err := h.service.SaveChapter(c.Request.Context(), caller, "", body, true)
	writeResult(c, gin.H{"chapter": row}, err)
}

func (h *Handler) updateChapter(c *gin.Context, caller Caller) {
	body, err := readBody(c)
	if err != nil {
		writeErr(c, err)
		return
	}
	row, err := h.service.SaveChapter(c.Request.Context(), caller, c.Param("id"), body, false)
	writeResult(c, gin.H{"chapter": row}, err)
}

func (h *Handler) deleteChapter(c *gin.Context, caller Caller) {
	err := h.service.DeleteChapter(c.Request.Context(), caller, c.Param("id"))
	writeResult(c, gin.H{"ok": err == nil}, err)
}

func (h *Handler) createLesson(c *gin.Context, caller Caller) {
	body, err := readBody(c)
	if err != nil {
		writeErr(c, err)
		return
	}
	row, err := h.service.SaveLesson(c.Request.Context(), caller, "", body, true)
	writeResult(c, gin.H{"lesson": row}, err)
}

func (h *Handler) updateLesson(c *gin.Context, caller Caller) {
	body, err := readBody(c)
	if err != nil {
		writeErr(c, err)
		return
	}
	row, err := h.service.SaveLesson(c.Request.Context(), caller, c.Param("id"), body, false)
	writeResult(c, gin.H{"lesson": row}, err)
}

func (h *Handler) deleteLesson(c *gin.Context, caller Caller) {
	err := h.service.DeleteLesson(c.Request.Context(), caller, c.Param("id"))
	writeResult(c, gin.H{"ok": err == nil}, err)
}

func (h *Handler) reorder(c *gin.Context, caller Caller) {
	body, err := readBody(c)
	if err != nil {
		writeErr(c, err)
		return
	}
	raw, _ := body["ids"].([]any)
	ids := make([]string, 0, len(raw))
	for _, item := range raw {
		text, _ := item.(string)
		ids = append(ids, text)
	}
	err = h.service.Reorder(c.Request.Context(), caller, stringField(body, "resource"), ids)
	writeResult(c, gin.H{"ok": err == nil}, err)
}

func (h *Handler) courseAccess(c *gin.Context, caller Caller) {
	row, err := h.service.CourseAccess(c.Request.Context(), caller, c.Param("id"))
	writeResult(c, row, err)
}

func (h *Handler) grantAccess(c *gin.Context, caller Caller) {
	body, err := readBody(c)
	if err != nil {
		writeErr(c, err)
		return
	}
	err = h.service.GrantEnrollment(c.Request.Context(), caller, c.Param("id"), stringField(body, "userId"))
	writeResult(c, gin.H{"ok": err == nil}, err)
}

func (h *Handler) revokeAccess(c *gin.Context, caller Caller) {
	err := h.service.RevokeEnrollment(c.Request.Context(), caller, c.Param("id"), c.Param("userId"))
	writeResult(c, gin.H{"ok": err == nil}, err)
}

func (h *Handler) listPurchases(c *gin.Context, caller Caller) {
	result, err := h.service.ListPurchaseRequests(c.Request.Context(), caller)
	writeResult(c, gin.H{"requests": result.Rows}, err)
}

func (h *Handler) updatePurchase(c *gin.Context, caller Caller) {
	body, err := readBody(c)
	if err != nil {
		writeErr(c, err)
		return
	}
	row, err := h.service.UpdatePurchaseRequest(c.Request.Context(), caller, c.Param("id"), body)
	writeResult(c, gin.H{"request": row}, err)
}

func (h *Handler) listConsultations(c *gin.Context, caller Caller) {
	result, err := h.service.ListConsultations(c.Request.Context(), caller)
	writeResult(c, gin.H{"requests": result.Rows}, err)
}

func (h *Handler) updateConsultation(c *gin.Context, caller Caller) {
	body, err := readBody(c)
	if err != nil {
		writeErr(c, err)
		return
	}
	row, err := h.service.UpdateConsultation(c.Request.Context(), caller, c.Param("id"), body)
	writeResult(c, gin.H{"request": row}, err)
}

func (h *Handler) listSubmissions(c *gin.Context, caller Caller) {
	result, err := h.service.ListSubmissions(c.Request.Context(), caller)
	writeResult(c, gin.H{"submissions": result.Rows}, err)
}

func (h *Handler) listVideos(c *gin.Context, caller Caller) {
	result, err := h.service.ListVideos(c.Request.Context(), caller)
	writeResult(c, gin.H{"videos": result.Rows}, err)
}
