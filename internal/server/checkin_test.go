package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yang0/handraw-client/internal/secrets"
)

// #250: the client forwards the daily check-in once, never in parallel, and
// passes the website's verdict (e.g. 今日已签到) through unchanged.
func TestAccountCheckinForwardsOnceAndPassesErrors(t *testing.T) {
	var calls atomic.Int32
	release := make(chan struct{})
	entered := make(chan struct{}, 4)
	mockSite := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path != "/api/wallet/checkin" || r.Method != http.MethodPost {
			http.NotFound(w, r)
			return
		}
		n := calls.Add(1)
		if n == 1 {
			entered <- struct{}{}
			<-release
			_, _ = w.Write([]byte(`{"ok":true,"bonus":1,"credits":5}`))
			return
		}
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"ok":false,"error":"今日已签到"}`))
	}))
	defer mockSite.Close()

	srv, _ := setupTestServer(t, mockSite.URL)
	t.Setenv("HANDRAW_SECRETS", "memory")
	_ = secrets.Set(secrets.SiteToken, "hwt_test_checkin")
	t.Cleanup(func() { _ = secrets.Delete(secrets.SiteToken) })
	h := srv.Handler()

	first := make(chan int, 1)
	go func() {
		rr := doReq(t, h, srv.Token, "POST", "/api/account/checkin", map[string]any{})
		first <- rr.Code
	}()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("check-in never reached the website")
	}
	// A second click while the first is in flight must not hit the website.
	rr := doReq(t, h, srv.Token, "POST", "/api/account/checkin", map[string]any{})
	if rr.Code != http.StatusConflict {
		t.Fatalf("concurrent check-in: want 409, got %d %s", rr.Code, rr.Body.String())
	}
	close(release)
	if code := <-first; code != http.StatusOK {
		t.Fatalf("first check-in: want 200, got %d", code)
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("website should be called once, got %d", got)
	}

	rr = doReq(t, h, srv.Token, "POST", "/api/account/checkin", map[string]any{})
	if rr.Code == http.StatusOK {
		t.Fatalf("second check-in the same day must fail, got 200 %s", rr.Body.String())
	}
	var body map[string]any
	_ = json.Unmarshal(rr.Body.Bytes(), &body)
	if msg, _ := body["error"].(string); msg != "今日已签到" {
		t.Fatalf("website error should pass through, got %v", body)
	}
}
