package resp_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"yabox/pkg/resp"
)

func init() {
	gin.SetMode(gin.TestMode)
}

func TestRespEnvelopes(t *testing.T) {
	r := gin.New()
	r.GET("/ok", func(c *gin.Context) {
		resp.Paginated(c, []string{"a", "b"}, 2, 10, 25)
	})
	r.GET("/val", func(c *gin.Context) {
		resp.ValidationError(c, "Bad fields", map[string]string{"email": "invalid"})
	})
	r.GET("/err", func(c *gin.Context) {
		resp.Unauthorized(c, "")
	})

	w1 := httptest.NewRecorder()
	r.ServeHTTP(w1, httptest.NewRequest(http.MethodGet, "/ok", nil))
	if w1.Code != http.StatusOK {
		t.Fatalf("code = %d, want 200", w1.Code)
	}
	var env1 struct {
		OK   bool          `json:"ok"`
		Data []string      `json:"data"`
		Meta resp.PageMeta `json:"meta"`
	}
	if err := json.Unmarshal(w1.Body.Bytes(), &env1); err != nil {
		t.Fatalf("unmarshal ok: %v", err)
	}
	if !env1.OK || env1.Meta.Total != 25 || env1.Meta.TotalPages != 3 {
		t.Fatalf("unexpected ok envelope: %+v", env1)
	}

	w2 := httptest.NewRecorder()
	r.ServeHTTP(w2, httptest.NewRequest(http.MethodGet, "/val", nil))
	if w2.Code != http.StatusUnprocessableEntity {
		t.Fatalf("val code = %d, want 422", w2.Code)
	}
	var env2 resp.Envelope
	if err := json.Unmarshal(w2.Body.Bytes(), &env2); err != nil {
		t.Fatalf("unmarshal val: %v", err)
	}
	if env2.OK || env2.Code != resp.CodeInvalidInput || env2.Fields["email"] != "invalid" {
		t.Fatalf("unexpected validation envelope: %+v", env2)
	}

	w3 := httptest.NewRecorder()
	r.ServeHTTP(w3, httptest.NewRequest(http.MethodGet, "/err", nil))
	if w3.Code != http.StatusUnauthorized {
		t.Fatalf("err code = %d, want 401", w3.Code)
	}
}
