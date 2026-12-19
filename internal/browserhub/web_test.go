package browserhub

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func TestHubPagesRender(t *testing.T) {
	t.Setenv("ARTEL_HUB_FILE", filepath.Join(t.TempDir(), "browsers.json"))
	h := NewHandler()

	for _, path := range []string{"/", "/services", "/browsers"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusOK {
			t.Errorf("GET %s: status %d, body %s", path, rec.Code, rec.Body.String())
		}
		body := rec.Body.String()
		if path != "/browsers" {
			if strings.Count(body, `class="card"`) != 1 || !strings.Contains(body, `href="/browsers"`) {
				t.Errorf("GET %s should show one Browsers card linking to /browsers", path)
			}
		}
	}
}
