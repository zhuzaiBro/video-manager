package middleware

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

func TestMediaTicketBoundToVideo(t *testing.T) {
	id, ticket := uuid.NewString(), uuid.NewString()
	router := gin.New()
	lookup := func(_ context.Context, video, key string) (string, error) {
		if video == id && key == ticket {
			return "viewer", nil
		}
		return "", errors.New("no grant")
	}
	router.GET("/:id/media/*filename", new(AuthMiddleware).RequireMediaAuth(lookup), func(c *gin.Context) {
		if GetUserID(c) != "viewer" {
			t.Fatal("wrong caller")
		}
		c.Status(http.StatusOK)
	})
	for _, c := range []struct {
		video, key string
		want       int
	}{
		{id, ticket, 200}, {uuid.NewString(), ticket, 401}, {id, uuid.NewString(), 401}, {id, "", 401},
	} {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest("GET", "/"+c.video+"/media/index.m3u8?ticket="+c.key, nil))
		if w.Code != c.want {
			t.Fatalf("got %d, want %d", w.Code, c.want)
		}
	}
}
