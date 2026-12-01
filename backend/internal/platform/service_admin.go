package platform

import (
	"context"
	"net/http"
	"time"
)

func (s *Service) CreateCourse(ctx context.Context, caller Caller, input map[string]any) (map[string]any, error) {
	if err := s.requireAdmin(ctx, caller); err != nil {
		return nil, err
	}
	title := stringField(input, "title")
	if title == "" {
		return nil, invalid("课程标题不能为空")
	}
	count, err := s.many(ctx, caller, Query{Table: "courses", Select: "id", Limit: 200, Count: true})
	if err != nil {
		return nil, err
	}
	total := len(count.Rows)
	if count.Count != nil {
		total = *count.Count
	}
	values := map[string]any{
		"title": title, "description": nullable(stringField(input, "description")),
		"sort_order": total, "created_by": caller.UserID, "status": "draft",
	}
	if err := applyCourseTopics(input, values); err != nil {
		return nil, err
	}
	result, err := s.source.Write(ctx, caller, http.MethodPost, Query{
		Table: "courses", Select: "id,title,description,category,tags,sort_order,status,created_at",
	}, values)
	if err != nil {
		return nil, err
	}
	if len(result.Rows) == 0 {
		return nil, forbidden("无权创建课程")
	}
	return result.Rows[0], nil
}

func (s *Service) SaveChapter(ctx context.Context, caller Caller, id string, input map[string]any, create bool) (map[string]any, error) {
	if err := s.requireAdmin(ctx, caller); err != nil {
		return nil, err
	}
	payload := map[string]any{}
	if _, ok := input["title"]; ok {
		title := stringField(input, "title")
		if title == "" {
			return nil, invalid("章节标题不能为空")
		}
		payload["title"] = title
	}
	if _, ok := input["description"]; ok {
		payload["description"] = nullable(stringField(input, "description"))
	}
	if _, ok := input["courseId"]; ok {
		courseID := stringField(input, "courseId")
		if !IsUUID(courseID) {
			return nil, invalid("课程标识不合法")
		}
		payload["course_id"] = courseID
	}
	if _, ok := input["sortOrder"]; ok {
		payload["sort_order"] = int(nonNegative(input["sortOrder"]))
	}
	if create {
		if payload["course_id"] == nil || payload["title"] == nil {
			return nil, invalid("章节缺少课程或标题")
		}
		result, err := s.source.Write(ctx, caller, http.MethodPost, Query{Table: "chapters", Select: "id,course_id,title,description,sort_order"}, payload)
		if err != nil {
			return nil, err
		}
		return firstRow(result)
	}
	if !IsUUID(id) {
		return nil, invalid("章节标识不合法")
	}
	result, err := s.source.Write(ctx, caller, http.MethodPatch, Query{
		Table: "chapters", Select: "id,course_id,title,description,sort_order", Filters: []Filter{{Column: "id", Op: "eq", Value: id}},
	}, payload)
	if err != nil {
		return nil, err
	}
	return firstRow(result)
}

func (s *Service) DeleteChapter(ctx context.Context, caller Caller, id string) error {
	if err := s.requireAdmin(ctx, caller); err != nil {
		return err
	}
	if !IsUUID(id) {
		return invalid("章节标识不合法")
	}
	_, err := s.source.Write(ctx, caller, http.MethodDelete, Query{
		Table: "chapters", Select: "id", Filters: []Filter{{Column: "id", Op: "eq", Value: id}},
	}, map[string]any{})
	return ignoreNotFound(err)
}

func (s *Service) SaveLesson(ctx context.Context, caller Caller, id string, input map[string]any, create bool) (map[string]any, error) {
	if err := s.requireAdmin(ctx, caller); err != nil {
		return nil, err
	}
	payload := map[string]any{}
	copyString(payload, input, "title", "title")
	copyString(payload, input, "description", "description")
	copyString(payload, input, "coursewareName", "courseware_name")
	copyString(payload, input, "coursewareUrl", "courseware_url")
	copyString(payload, input, "contentHtml", "content_html")
	copyString(payload, input, "contentMarkdown", "content_markdown")
	copyString(payload, input, "videoId", "video_id")
	copyString(payload, input, "videoUrl", "video_url")
	if raw, provided := input["isPublished"]; provided {
		published, ok := raw.(bool)
		if !ok {
			return nil, invalid("上下架状态必须是布尔值")
		}
		payload["is_published"] = published
	}
	if _, ok := input["chapterId"]; ok {
		chapterID := stringField(input, "chapterId")
		if !IsUUID(chapterID) {
			return nil, invalid("章节标识不合法")
		}
		payload["chapter_id"] = chapterID
	}
	if _, ok := input["isFree"]; ok {
		payload["is_free"] = boolField(input, "isFree")
	}
	if _, ok := input["sortOrder"]; ok {
		payload["sort_order"] = int(nonNegative(input["sortOrder"]))
	}
	if _, ok := input["duration"]; ok {
		payload["duration"] = int(nonNegative(input["duration"]))
	}
	if create {
		if payload["chapter_id"] == nil || stringField(input, "title") == "" {
			return nil, invalid("课时缺少章节或标题")
		}
		payload["title"] = stringField(input, "title")
		result, err := s.source.Write(ctx, caller, http.MethodPost, Query{Table: "lessons", Select: "id,chapter_id,title,video_id,sort_order"}, payload)
		if err != nil {
			return nil, err
		}
		return firstRow(result)
	}
	if !IsUUID(id) {
		return nil, invalid("课时标识不合法")
	}
	result, err := s.source.Write(ctx, caller, http.MethodPatch, Query{
		Table: "lessons", Select: "id,chapter_id,title,video_id,video_url,is_published,sort_order,updated_at",
		Filters: []Filter{{Column: "id", Op: "eq", Value: id}},
	}, payload)
	if err != nil {
		return nil, err
	}
	return firstRow(result)
}

func (s *Service) DeleteLesson(ctx context.Context, caller Caller, id string) error {
	if err := s.requireAdmin(ctx, caller); err != nil {
		return err
	}
	if !IsUUID(id) {
		return invalid("课时标识不合法")
	}
	_, err := s.source.Write(ctx, caller, http.MethodDelete, Query{
		Table: "lessons", Select: "id", Filters: []Filter{{Column: "id", Op: "eq", Value: id}},
	}, map[string]any{})
	return ignoreNotFound(err)
}

func (s *Service) Reorder(ctx context.Context, caller Caller, table string, ids []string) error {
	if err := s.requireAdmin(ctx, caller); err != nil {
		return err
	}
	if table != "courses" && table != "chapters" && table != "lessons" {
		return invalid("不支持的排序资源")
	}
	if len(ids) == 0 || len(ids) > 200 {
		return invalid("排序列表不合法")
	}
	for index, id := range ids {
		if !IsUUID(id) {
			return invalid("排序标识不合法")
		}
		if _, err := s.source.Write(ctx, caller, http.MethodPatch, Query{
			Table: table, Select: "id,sort_order", Filters: []Filter{{Column: "id", Op: "eq", Value: id}},
		}, map[string]any{"sort_order": index}); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) CourseAccess(ctx context.Context, caller Caller, courseID string) (map[string]any, error) {
	if err := s.requireAdmin(ctx, caller); err != nil {
		return nil, err
	}
	if !IsUUID(courseID) {
		return nil, invalid("课程标识不合法")
	}
	profiles, err := s.many(ctx, caller, Query{
		Table: "user_profiles", Select: "id,username,display_name,avatar_url,is_admin,created_at",
		Orders: []Order{{Column: "created_at", Desc: true}}, Limit: 200,
	})
	if err != nil {
		return nil, err
	}
	enrollments, err := s.many(ctx, caller, Query{
		Table: "course_enrollments", Select: "id,course_id,user_id,source,status,granted_at,revoked_at,note,created_at,updated_at",
		Filters: []Filter{{Column: "course_id", Op: "eq", Value: courseID}},
		Orders:  []Order{{Column: "created_at", Desc: true}}, Limit: 200,
	})
	if err != nil {
		return nil, err
	}
	return map[string]any{"profiles": profiles.Rows, "enrollments": enrollments.Rows}, nil
}

func (s *Service) GrantEnrollment(ctx context.Context, caller Caller, courseID, userID string) error {
	if err := s.requireAdmin(ctx, caller); err != nil {
		return err
	}
	if !IsUUID(courseID) || !IsUUID(userID) {
		return invalid("开通参数不合法")
	}
	_, err := s.source.Write(ctx, caller, http.MethodPost, Query{
		Table: "course_enrollments", Select: "id", OnConflict: "course_id,user_id",
	}, map[string]any{
		"course_id": courseID, "user_id": userID, "source": "manual", "status": "active",
		"granted_by": caller.UserID, "granted_at": time.Now().UTC().Format(time.RFC3339),
		"revoked_by": nil, "revoked_at": nil,
	})
	return err
}

func (s *Service) RevokeEnrollment(ctx context.Context, caller Caller, courseID, userID string) error {
	if err := s.requireAdmin(ctx, caller); err != nil {
		return err
	}
	if !IsUUID(courseID) || !IsUUID(userID) {
		return invalid("撤销参数不合法")
	}
	_, err := s.source.Write(ctx, caller, http.MethodPatch, Query{
		Table: "course_enrollments", Select: "id",
		Filters: []Filter{{Column: "course_id", Op: "eq", Value: courseID}, {Column: "user_id", Op: "eq", Value: userID}},
	}, map[string]any{
		"status": "revoked", "revoked_by": caller.UserID, "revoked_at": time.Now().UTC().Format(time.RFC3339),
	})
	return err
}

func (s *Service) ListPurchaseRequests(ctx context.Context, caller Caller) (Result, error) {
	if err := s.requireAdmin(ctx, caller); err != nil {
		return Result{}, err
	}
	return s.many(ctx, caller, Query{
		Table:  "course_purchase_requests",
		Select: "id,course_id,course_title,course_price,user_id,phone,wechat,note,status,admin_note,contacted_at,paid_at,created_at",
		Orders: []Order{{Column: "created_at", Desc: true}}, Limit: 200,
	})
}

func (s *Service) UpdatePurchaseRequest(ctx context.Context, caller Caller, id string, input map[string]any) (map[string]any, error) {
	if err := s.requireAdmin(ctx, caller); err != nil {
		return nil, err
	}
	if !safeFilterValue(id) {
		return nil, invalid("申请标识不合法")
	}
	status := stringField(input, "status")
	if status != "pending" && status != "contacted" && status != "paid" && status != "closed" {
		return nil, invalid("无效的申请状态")
	}
	result, err := s.source.Write(ctx, caller, http.MethodPatch, Query{
		Table: "course_purchase_requests", Select: "id,status,admin_note",
		Filters: []Filter{{Column: "id", Op: "eq", Value: id}},
	}, map[string]any{"status": status, "admin_note": nullable(stringField(input, "adminNote"))})
	if err != nil {
		return nil, err
	}
	return result.Rows[0], nil
}

func (s *Service) ListConsultations(ctx context.Context, caller Caller) (Result, error) {
	if err := s.requireAdmin(ctx, caller); err != nil {
		return Result{}, err
	}
	return s.many(ctx, caller, Query{
		Table:  "membership_consultation_requests",
		Select: "id,user_id,phone,wechat,note,source,plan_price,status,admin_note,created_at",
		Orders: []Order{{Column: "created_at", Desc: true}}, Limit: 200,
	})
}

func (s *Service) UpdateConsultation(ctx context.Context, caller Caller, id string, input map[string]any) (map[string]any, error) {
	if err := s.requireAdmin(ctx, caller); err != nil {
		return nil, err
	}
	if !safeFilterValue(id) {
		return nil, invalid("咨询标识不合法")
	}
	status := stringField(input, "status")
	if status != "pending" && status != "contacted" && status != "closed" {
		return nil, invalid("无效的咨询状态")
	}
	result, err := s.source.Write(ctx, caller, http.MethodPatch, Query{
		Table: "membership_consultation_requests", Select: "id,status,admin_note",
		Filters: []Filter{{Column: "id", Op: "eq", Value: id}},
	}, map[string]any{"status": status, "admin_note": nullable(stringField(input, "adminNote"))})
	if err != nil {
		return nil, err
	}
	return result.Rows[0], nil
}

func (s *Service) ListSubmissions(ctx context.Context, caller Caller) (Result, error) {
	if err := s.requireAdmin(ctx, caller); err != nil {
		return Result{}, err
	}
	return s.many(ctx, caller, Query{
		Table:  "interview_question_submissions",
		Select: "id,user_id,collection_id,title,content,tags,status,admin_note,source,contact,difficulty,attachment_name,attachment_path,attachment_mime_type,attachment_size_bytes,created_at,updated_at,user_profiles(id,username,display_name,avatar_url),interview_collections(id,title)",
		Orders: []Order{{Column: "created_at", Desc: true}}, Limit: 200,
	})
}

func (s *Service) ListVideos(ctx context.Context, caller Caller) (Result, error) {
	if err := s.requireAdmin(ctx, caller); err != nil {
		return Result{}, err
	}
	return s.many(ctx, caller, Query{
		Table: "videos", Select: "id,title,status,duration,created_at,updated_at",
		Orders: []Order{{Column: "created_at", Desc: true}}, Limit: 200,
	})
}

func copyString(dest, src map[string]any, from, to string) {
	if _, ok := src[from]; ok {
		dest[to] = nullable(stringField(src, from))
	}
}

func firstRow(result Result) (map[string]any, error) {
	if len(result.Rows) == 0 {
		return nil, forbidden("无权写入")
	}
	return result.Rows[0], nil
}

func ignoreNotFound(err error) error {
	if apiErr, ok := err.(*Error); ok && apiErr.Status == http.StatusNotFound {
		return nil
	}
	return err
}
