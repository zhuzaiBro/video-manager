package platform

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

func (h *Handler) registerCourseCovers(r gin.IRoutes) {
	admin := func(action gin.HandlerFunc) gin.HandlerFunc {
		return h.required(func(c *gin.Context, caller Caller) {
			c.Header("Cache-Control", "private, no-store")
			if err := h.service.requireAdmin(c.Request.Context(), caller); err != nil {
				writeErr(c, err)
				return
			}
			if h.covers == nil {
				writeErr(c, coverUnavailable())
				return
			}
			action(c)
		})
	}
	r.GET("/api/platform/admin/course-cover-storage", admin(h.getCoverConfig))
	r.PUT("/api/platform/admin/course-cover-storage", admin(h.setCoverConfig))
	r.POST("/api/platform/admin/course-covers", admin(h.uploadCourseCover))
	r.GET(coverPath+":filename", h.getCourseCover)
}

func coverUnavailable() *Error {
	return NewError(http.StatusServiceUnavailable, "STORAGE_UNAVAILABLE", "课程封面存储不可用，请检查配置")
}

func coverInfo(c *gin.Context, v coverCredentials, source string) {
	hint := ""
	if source != "none" {
		hint = "****" + v.SecretID[len(v.SecretID)-4:]
	}
	c.JSON(http.StatusOK, gin.H{
		"configured": source != "none", "source": source, "secretIdHint": hint, "bucket": v.Bucket, "region": v.Region,
	})
}

func (h *Handler) getCoverConfig(c *gin.Context) {
	all, source, err := h.covers.destinations()
	if err != nil {
		writeErr(c, coverUnavailable())
		return
	}
	var v coverCredentials
	if len(all) > 0 {
		v = all[0]
	}
	coverInfo(c, v, source)
}

func (h *Handler) setCoverConfig(c *gin.Context) {
	var v coverCredentials
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4096)
	dec := json.NewDecoder(c.Request.Body)
	dec.DisallowUnknownFields()
	if dec.Decode(&v) != nil || dec.Decode(&struct{}{}) != io.EOF || !v.valid() {
		writeErr(c, invalid("请填写有效的 SecretId、SecretKey、存储桶全名和地域代码"))
		return
	}
	s := h.covers
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	old, err := s.load()
	if err != nil {
		writeErr(c, coverUnavailable())
		return
	}
	next := []coverCredentials{v}
	for _, o := range old {
		if !v.sameBucket(o) {
			next = append(next, o)
		}
	}
	if len(next) > maxCoverBuckets {
		writeErr(c, invalid("历史存储桶已达上限，请先迁移旧封面"))
		return
	}
	// Reuse one reserved key. A read-only or write-only account cannot pass.
	probe := make([]byte, 32)
	if _, err = rand.Read(probe); err != nil {
		writeErr(c, coverUnavailable())
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 15*time.Second)
	defer cancel()
	store := s.open(v)
	var seen []byte
	if err = store.put(ctx, ".probe", probe, "application/octet-stream"); err == nil {
		seen, err = store.get(ctx, ".probe")
	}
	if err != nil || !bytes.Equal(seen, probe) {
		writeErr(c, NewError(http.StatusBadGateway, "STORAGE_VERIFICATION_FAILED", "腾讯云 COS 读写验证失败，请核对密钥、桶名、地域及封面目录的读写权限"))
		return
	}
	if s.save(next) != nil {
		writeErr(c, coverUnavailable())
		return
	}
	coverInfo(c, v, "admin")
}

func (h *Handler) uploadCourseCover(c *gin.Context) {
	s := h.covers
	all, _, err := s.destinations()
	if err != nil || len(all) == 0 || s.publicBase == "" {
		writeErr(c, coverUnavailable())
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, coverMax+(64<<10))
	file, header, err := c.Request.FormFile("file")
	if err != nil {
		writeErr(c, invalid("请上传不超过 5 MB 的封面图片"))
		return
	}
	defer file.Close()
	if header.Size <= 0 || header.Size > coverMax {
		writeErr(c, invalid("封面大小须在 5 MB 以内"))
		return
	}
	body, err := io.ReadAll(io.LimitReader(file, coverMax+1))
	if err != nil || int64(len(body)) != header.Size {
		writeErr(c, invalid("无法读取封面文件"))
		return
	}
	ext := coverType(body, true)
	if ext == "" {
		writeErr(c, invalid("请上传有效的 PNG、JPEG 或静态 WebP 图片，最多 1600 万像素"))
		return
	}
	filename := uuid.NewString() + "." + ext
	ctx, cancel := context.WithTimeout(c.Request.Context(), 20*time.Second)
	defer cancel()
	if s.open(all[0]).put(ctx, filename, body, coverMIME[ext]) != nil {
		writeErr(c, NewError(http.StatusBadGateway, "STORAGE_UNAVAILABLE", "课程封面上传失败，请检查腾讯云 COS 配置"))
		return
	}
	c.JSON(http.StatusOK, gin.H{"publicUrl": s.publicBase + coverPath + filename})
}

func (h *Handler) getCourseCover(c *gin.Context) {
	file := c.Param("filename")
	name, ext, _ := strings.Cut(file, ".")
	id, err := uuid.Parse(name)
	if err != nil || id == uuid.Nil || name != id.String() || coverMIME[ext] == "" {
		writeErr(c, notFound("封面不存在"))
		return
	}
	if h.covers == nil {
		writeErr(c, coverUnavailable())
		return
	}
	all, _, err := h.covers.destinations()
	if err != nil || len(all) == 0 {
		writeErr(c, coverUnavailable())
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 18*time.Second)
	defer cancel()
	failed := false
	for _, v := range all {
		data, err := h.covers.open(v).get(ctx, file)
		if errors.Is(err, errCoverMissing) {
			continue
		}
		if err != nil || coverType(data, false) != ext {
			failed = true
			continue
		}
		c.Header("Cache-Control", "public, max-age=31536000, immutable")
		c.Header("X-Content-Type-Options", "nosniff")
		c.Header("Content-Security-Policy", "default-src 'none'; sandbox")
		c.Data(http.StatusOK, coverMIME[ext], data)
		return
	}
	if failed {
		writeErr(c, coverUnavailable())
		return
	}
	writeErr(c, notFound("封面不存在"))
}
