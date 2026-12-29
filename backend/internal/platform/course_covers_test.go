package platform

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"image"
	"image/jpeg"
	"image/png"
	"mime/multipart"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/zood/video-manager/internal/auth"
	"github.com/zood/video-manager/internal/config"
)

const (
	coverSettings = "/api/platform/admin/course-cover-storage"
	coverUpload   = "/api/platform/admin/course-covers"
	coverUser     = "6db21bd3-037a-44d5-b729-0f73f98f089a"
	coverBody     = `{"secretId":"exampleID-123456","secretKey":"private-test-only","bucket":"shop-1234567890","region":"ap-shanghai"}`
)

type memoryCovers struct {
	objects map[string][]byte
	fail    bool
}

func (m *memoryCovers) get(_ context.Context, name string) ([]byte, error) {
	if m.fail {
		return nil, errors.New("failure containing private-test-only")
	}
	if v, ok := m.objects[name]; ok {
		return v, nil
	}
	return nil, errCoverMissing
}
func (m *memoryCovers) put(_ context.Context, name string, data []byte, mime string) error {
	m.objects[name] = append([]byte(nil), data...)
	return nil
}

func setupCovers(t *testing.T, admin bool) (*gin.Engine, *Handler, map[string]*memoryCovers, *fakeSource) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	source := &fakeSource{tables: map[string][]map[string]any{"user_profiles": {{"id": coverUser, "is_admin": admin}}}}
	v := auth.NewValidator(&config.Config{SupabaseJWTSecret: "test-secret", SupabaseURL: "https://gmfuorleragagsqbkajh.supabase.co"})
	h := NewHandler(NewService(source, nil, "supabase"), v)
	h.SetCourseCoverStorage(&config.Config{
		CourseCoverStorageDir: filepath.Join(t.TempDir(), "private"),
		COSSecretID:           "test-server-id", COSSecretKey: "test-server-secret",
		COSBucket: "old-1234567890", COSRegion: "ap-guangzhou",
	})
	all := map[string]*memoryCovers{}
	h.covers.open = func(v coverCredentials) coverObjects {
		if !v.valid() {
			t.Fatal("invalid destination opened")
		}
		if all[v.Bucket] == nil {
			all[v.Bucket] = &memoryCovers{objects: map[string][]byte{}}
		}
		return all[v.Bucket]
	}
	r := gin.New()
	h.Register(r)
	return r, h, all, source
}
func TestCoverAdminRequired(t *testing.T) {
	r, _, all, _ := setupCovers(t, false)
	for _, req := range []struct{ method, path string }{{"GET", coverSettings}, {"PUT", coverSettings}, {"POST", coverUpload}} {
		for token, want := range map[string]int{"": 401, signUser(t, coverUser): 403} {
			w := perform(r, req.method, req.path, coverBody, token)
			if w.Code != want {
				t.Fatalf("%s %s got %d expected %d", req.method, req.path, w.Code, want)
			}
		}
	}
	if len(all) != 0 {
		t.Fatal("unauthorized COS call")
	}
}
func TestCoverConfigValidationAndRotation(t *testing.T) {
	r, h, all, _ := setupCovers(t, true)
	token := signUser(t, coverUser)
	request := func(method, body string, code int, source string) {
		t.Helper()
		w := perform(r, method, coverSettings, body, token)
		if w.Code != code || w.Header().Get("Cache-Control") != "private, no-store" {
			t.Fatal(w.Code, w.Body.String())
		}
		for _, s := range []string{"private-test-only", "exampleID-123456", "test-server-secret", "test-server-id", "secretKey"} {
			if strings.Contains(w.Body.String(), s) {
				t.Fatal("secret leaked")
			}
		}
		if code == 200 {
			var details map[string]any
			if err := json.Unmarshal(w.Body.Bytes(), &details); err != nil || len(details) != 5 || details["source"] != source || details["configured"] != (source != "none") {
				t.Fatal(w.Body.String())
			}
		}
	}
	request("GET", "", 200, "server")
	server := h.covers.server
	h.covers.server = coverCredentials{}
	request("GET", "", 200, "none")
	h.covers.server = server
	for _, bad := range []string{
		"{}", coverBody + "{}",
		strings.ReplaceAll(coverBody, "ap-shanghai", "ap-shanghai.invalid/"),
		strings.ReplaceAll(coverBody, "shop-", "evil@shop-"),
		strings.ReplaceAll(coverBody, "private-test-only", ""),
		strings.ReplaceAll(coverBody, "ap-shanghai", "ap-shanghai:8443"),
		strings.ReplaceAll(coverBody, "ap-shanghai", "ap-shanghai/../media"),
		strings.ReplaceAll(coverBody, `"region":`, `"endpoint":"https://example.invalid", "region":`),
	} {
		request("PUT", bad, 400, "")
	}
	if len(all) > 0 {
		t.Fatal("attempt to probe invalid config")
	}
	bucket := "shop-1234567890"
	all[bucket] = &memoryCovers{objects: map[string][]byte{}, fail: true}
	request("PUT", coverBody, 502, "")
	if _, err := os.Stat(h.covers.dir); !os.IsNotExist(err) {
		t.Fatal("wrote unverified configuration")
	}
	request("GET", "", 200, "server")
	all[bucket].fail = false
	request("PUT", coverBody, 200, "admin")
	request("GET", "", 200, "admin")
	for name, perm := range map[string]os.FileMode{"": 0700, coverKeyFile: 0600, coverConfigFile: 0600} {
		p := filepath.Join(h.covers.dir, name)
		info, err := os.Lstat(p)
		if err != nil || info.Mode().Perm() != perm {
			t.Fatal("unexpected permissions", name, err)
		}
		if name != "" {
			b, err := os.ReadFile(p)
			if err != nil || bytes.Contains(b, []byte("private-test-only")) || bytes.Contains(b, []byte("exampleID-123456")) {
				t.Fatal("plaintext on disk")
			}
		}
	}
	rotated := strings.ReplaceAll(coverBody, "private-test-only", "test-new-secret")
	request("PUT", rotated, 200, "admin")
	if len(all[bucket].objects) != 1 || len(all[bucket].objects[".probe"]) != 32 {
		t.Fatal("probe leaked additional objects")
	}
	request("PUT", strings.ReplaceAll(coverBody, "shop-", "store-"), 200, "admin")
	list, src, err := h.covers.destinations()
	if err != nil || len(list) != 3 || list[1].SecretKey != "test-new-secret" || list[2] != server || src != "admin" {
		t.Fatal("failed bucket rotation", err)
	}
	all[bucket].fail = true
	request("PUT", coverBody, 502, "")
	list, _, err = h.covers.destinations()
	if err != nil || len(list) != 3 || list[0].Bucket != "store-1234567890" {
		t.Fatal("overwrote working storage after failed change")
	}
	p := filepath.Join(h.covers.dir, coverConfigFile)
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	b[len(b)-1] ^= 1
	if err := os.WriteFile(p, b, 0600); err != nil {
		t.Fatal(err)
	}
	request("GET", "", 503, "")
}
func coverPNG(t *testing.T) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewGray(image.Rect(0, 0, 4, 3))); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}
func TestCoverUploadAndRead(t *testing.T) {
	r, h, all, _ := setupCovers(t, true)
	token := signUser(t, coverUser)
	upload := func(raw []byte, code int) string {
		t.Helper()
		var b bytes.Buffer
		form := multipart.NewWriter(&b)
		part, err := form.CreateFormFile("file", "../../x.svg")
		if err != nil {
			t.Fatal(err)
		}
		if _, err = part.Write(raw); err != nil {
			t.Fatal(err)
		}
		if err = form.Close(); err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest("POST", coverUpload, &b)
		req.Host = "invalid.example"
		req.Header.Set("Content-Type", form.FormDataContentType())
		req.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != code {
			t.Fatal(w.Code, w.Body.String())
		}
		if code != 200 {
			return ""
		}
		var reply struct {
			PublicURL string `json:"publicUrl"`
		}
		if json.Unmarshal(w.Body.Bytes(), &reply) != nil || !strings.HasPrefix(reply.PublicURL, "https://video-api.zood.work"+coverPath) || !strings.HasSuffix(reply.PublicURL, ".png") {
			t.Fatal("incorrect response")
		}
		return strings.TrimPrefix(reply.PublicURL, "https://video-api.zood.work"+coverPath)
	}
	data := coverPNG(t)
	upload([]byte("<svg/>"), 400)
	upload(data[:24], 400)
	upload(make([]byte, coverMax+1), 400)
	if len(all) > 0 {
		t.Fatal("invalid file reached storage")
	}
	for _, file := range []string{".probe", "any.jpg", coverUser + ".pdf", coverUser + ".png.html", "../private.png", coverUser + ".png%2fmore.png", strings.ToUpper(coverUser) + ".jpg"} {
		w := perform(r, "GET", coverPath+file, "", "")
		if w.Code == 200 {
			t.Fatal("illegal path accepted", file)
		}
	}
	if len(all) > 0 {
		t.Fatal("invalid name reached storage")
	}
	filename := upload(data, 200)
	first := all[h.covers.server.Bucket]
	if !bytes.Equal(first.objects[filename], data) {
		t.Fatal("upload not stored")
	}
	w := perform(r, "PUT", coverSettings, coverBody, token)
	if w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	other := upload(data, 200)
	for _, name := range []string{filename, other} {
		resp := perform(r, "GET", coverPath+name, "", "")
		if resp.Code != 200 || !bytes.Equal(resp.Body.Bytes(), data) || resp.Header().Get("Content-Type") != "image/png" || resp.Header().Get("X-Content-Type-Options") != "nosniff" {
			t.Fatal("bad cover", resp.Code)
		}
	}
	first.objects[filename] = []byte("<script>oops</script>")
	if resp := perform(r, "GET", coverPath+filename, "", ""); resp.Code == 200 || strings.Contains(resp.Body.String(), "oops") {
		t.Fatal("unsafe upstream response")
	}
	if resp := perform(r, "GET", coverPath+coverUser+".jpg", "", ""); resp.Code != 404 {
		t.Fatal(resp.Code)
	}
}

func TestCoverImageTypes(t *testing.T) {
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, image.NewGray(image.Rect(0, 0, 8, 8)), nil); err != nil {
		t.Fatal(err)
	}
	if coverType(buf.Bytes(), true) != "jpg" {
		t.Fatal("JPEG not recognized")
	}
	webp, err := base64.StdEncoding.DecodeString("UklGRiIAAABXRUJQVlA4IBYAAAAwAQCdASoBAAEADsD+JaQAA3AAAAAA")
	if err != nil || coverType(webp, true) != "webp" || coverType(webp[:28], true) != "" {
		t.Fatal("webp validation failed", err)
	}
	if coverSize(4096, 4096) || coverSize(0, 30) || !coverSize(4000, 4000) {
		t.Fatal("incorrect bounds")
	}
}

func TestCourseCreateAndEditCover(t *testing.T) {
	r, _, _, source := setupCovers(t, true)
	token := signUser(t, coverUser)
	link := "https://video-api.zood.work" + coverPath + coverUser + ".jpg"
	body := `{"title":"Test","coverImageUrl":"` + link + `"}`
	for method, path := range map[string]string{"POST": "/api/platform/admin/courses", "PATCH": "/api/platform/courses/" + coverUser} {
		w := perform(r, method, path, body, token)
		if w.Code != 200 {
			t.Fatal(w.Code, w.Body.String())
		}
		last := source.writes[len(source.writes)-1]
		if last.Payload.(map[string]any)["cover_image_url"] != link || !strings.Contains(last.Query.Select, "cover_image_url") {
			t.Fatal("cover was dropped", method)
		}
	}
}
