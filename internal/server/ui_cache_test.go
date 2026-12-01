package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yang0/handraw-client/web"
)

// #255: embedded UI JS/CSS/HTML assets have zero ModTime in embed.FS and must
// return Cache-Control: no-store so WebView2 never serves stale scripts across
// client upgrades.
func TestEmbeddedUIAssetsSendNoStoreCacheControl(t *testing.T) {
	srv, _ := setupTestServer(t, "")
	srv.Web = web.FS
	h := srv.Handler()

	for _, path := range []string{"/", "/js/app.js", "/js/autoshare.js", "/css/app.css"} {
		req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:18520"+path, nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s status=%d", path, rec.Code)
		}
		cc := rec.Header().Get("Cache-Control")
		if !strings.Contains(cc, "no-store") {
			t.Fatalf("GET %s Cache-Control=%q, want no-store", path, cc)
		}
	}
}
