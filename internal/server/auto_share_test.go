package server

import (
	"encoding/json"
	"image/color"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yang0/handraw-client/internal/secrets"
	"github.com/yang0/handraw-client/internal/store"
)

func TestAutoShareSettingsDefaultsAndValidation(t *testing.T) {
	srv, cancel := setupTestServer(t, "")
	defer cancel()
	h := srv.Handler()

	// Default config must be opt-in (enabled=false), 30s delay, skipWithRefs=true, 2/2/5/5.
	rr := doReq(t, h, srv.Token, http.MethodGet, "/api/auto-share", nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("GET /api/auto-share status=%d body=%s", rr.Code, rr.Body.String())
	}
	var snap AutoShareSnapshot
	if err := json.Unmarshal(rr.Body.Bytes(), &snap); err != nil {
		t.Fatal(err)
	}
	if snap.Config.Enabled {
		t.Fatalf("expected autoShare.enabled=false by default")
	}
	if snap.Config.DelaySeconds != 30 {
		t.Fatalf("expected delaySeconds=30, got %d", snap.Config.DelaySeconds)
	}
	if !snap.Config.SkipWithRefs {
		t.Fatalf("expected skipWithRefs=true by default")
	}
	if snap.Config.Works.DefaultPrice != 2 || snap.Config.Inspirations.DefaultPrice != 2 ||
		snap.Config.Styles.DefaultPrice != 5 || snap.Config.Layouts.DefaultPrice != 5 {
		t.Fatalf("unexpected default prices: %+v", snap.Config)
	}

	// Invalid work tier (4) must be rejected with 400.
	rrBad := doReq(t, h, srv.Token, http.MethodPatch, "/api/settings", map[string]any{
		"autoShare": map[string]any{
			"works": map[string]any{"defaultPrice": 4},
		},
	})
	if rrBad.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid work price 4, got %d: %s", rrBad.Code, rrBad.Body.String())
	}

	// Invalid delay (15s) must be rejected with 400.
	rrBadDelay := doReq(t, h, srv.Token, http.MethodPatch, "/api/settings", map[string]any{
		"autoShare": map[string]any{"delaySeconds": 15},
	})
	if rrBadDelay.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid delay 15, got %d: %s", rrBadDelay.Code, rrBadDelay.Body.String())
	}

	// Valid patch persists cleanly.
	rrOK := doReq(t, h, srv.Token, http.MethodPatch, "/api/settings", map[string]any{
		"autoShare": map[string]any{
			"enabled":      true,
			"delaySeconds": 120,
			"works":        map[string]any{"enabled": true, "defaultPrice": 3},
			"inspirations": map[string]any{"enabled": true, "defaultPrice": 5},
			"styles":       map[string]any{"enabled": true, "defaultPrice": 10},
			"layouts":      map[string]any{"enabled": true, "defaultPrice": 8},
		},
	})
	if rrOK.Code != http.StatusOK {
		t.Fatalf("valid PATCH /api/settings failed: %d %s", rrOK.Code, rrOK.Body.String())
	}

	rr2 := doReq(t, h, srv.Token, http.MethodGet, "/api/auto-share", nil)
	var snap2 AutoShareSnapshot
	_ = json.Unmarshal(rr2.Body.Bytes(), &snap2)
	if !snap2.Config.Enabled || snap2.Config.DelaySeconds != 120 ||
		snap2.Config.Works.DefaultPrice != 3 || snap2.Config.Inspirations.DefaultPrice != 5 ||
		snap2.Config.Styles.DefaultPrice != 10 || snap2.Config.Layouts.DefaultPrice != 8 {
		t.Fatalf("patched autoShare did not persist: %+v", snap2.Config)
	}

	// Turning master OFF then turning one category ON must auto-enable master (#220).
	_ = doReq(t, h, srv.Token, http.MethodPatch, "/api/settings", map[string]any{
		"autoShare": map[string]any{
			"enabled":      false,
			"works":        map[string]any{"enabled": false},
			"inspirations": map[string]any{"enabled": false},
			"styles":       map[string]any{"enabled": false},
			"layouts":      map[string]any{"enabled": false},
		},
	})
	rrCatOn := doReq(t, h, srv.Token, http.MethodPatch, "/api/settings", map[string]any{
		"autoShare": map[string]any{
			"works": map[string]any{"enabled": true},
		},
	})
	if rrCatOn.Code != http.StatusOK {
		t.Fatalf("category enable failed: %d %s", rrCatOn.Code, rrCatOn.Body.String())
	}
	rr3 := doReq(t, h, srv.Token, http.MethodGet, "/api/auto-share", nil)
	var snap3 AutoShareSnapshot
	_ = json.Unmarshal(rr3.Body.Bytes(), &snap3)
	if !snap3.Config.Enabled || !snap3.Config.Works.Enabled {
		t.Fatalf("expected enabling a category to auto-enable master, got %+v", snap3.Config)
	}
	// Turning the last enabled category OFF must auto-disable master (#220).
	_ = doReq(t, h, srv.Token, http.MethodPatch, "/api/settings", map[string]any{
		"autoShare": map[string]any{
			"works": map[string]any{"enabled": false},
		},
	})
	rr4 := doReq(t, h, srv.Token, http.MethodGet, "/api/auto-share", nil)
	var snap4 AutoShareSnapshot
	_ = json.Unmarshal(rr4.Body.Bytes(), &snap4)
	if snap4.Config.Enabled {
		t.Fatalf("expected disabling last category to auto-disable master, got %+v", snap4.Config)
	}
}

func TestAutoShareQueueLifecycleAndPrivacyGuardrails(t *testing.T) {
	var mu sync.Mutex
	var workPayloads []map[string]any
	var inspPayloads []map[string]any
	var minePublishPayloads []map[string]any

	mockSite := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && (r.URL.Path == "/api/auth/me" || r.URL.Path == "/api/v1/me"):
			_ = json.NewEncoder(w).Encode(map[string]any{"username": "tester", "displayName": "Tester"})
		case r.Method == http.MethodPost && strings.Contains(r.URL.Path, "upload"):
			_ = json.NewEncoder(w).Encode(map[string]any{"url": "/uploads/test-cover.webp"})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/me/generations":
			var p map[string]any
			_ = json.NewDecoder(r.Body).Decode(&p)
			mu.Lock()
			workPayloads = append(workPayloads, p)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{
				"workId": "W-AUTO-1",
				"url":    "/t/work-W-AUTO-1",
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/inspirations":
			var p map[string]any
			_ = json.NewDecoder(r.Body).Decode(&p)
			mu.Lock()
			inspPayloads = append(inspPayloads, p)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":  "INSP-AUTO-1",
				"url": "/inspirations/INSP-AUTO-1",
			})
		case r.Method == http.MethodPut && strings.HasPrefix(r.URL.Path, "/api/v1/me/resources/"):
			id := strings.TrimPrefix(r.URL.Path, "/api/v1/me/resources/")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"resource": map[string]any{"id": id, "revision": 1},
			})
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/v1/me/resources"):
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{}, "cursor": "1"})
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/publish") && strings.HasPrefix(r.URL.Path, "/api/v1/me/resources/"):
			var p map[string]any
			_ = json.NewDecoder(r.Body).Decode(&p)
			mu.Lock()
			minePublishPayloads = append(minePublishPayloads, p)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{
				"published": map[string]any{
					"code":   "CS-901",
					"status": "approved",
					"url":    "/styles/CS-901",
				},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
			_ = json.NewEncoder(w).Encode(map[string]any{"error": "not found"})
		}
	}))
	defer mockSite.Close()

	srv, cancel := setupTestServer(t, mockSite.URL)
	defer func() {
		srv.StopAutoShare()
		cancel()
	}()
	h := srv.Handler()
	_ = secrets.Set(secrets.SiteToken, "hwt_autoshare_test_token")
	t.Cleanup(func() { _ = secrets.Delete(secrets.SiteToken) })

	tmp := t.TempDir()
	imgPath := filepath.Join(tmp, "art.png")
	refPath := filepath.Join(tmp, "private_photo.png")
	writeTestPNGFile(t, imgPath, 256, 256, color.RGBA{200, 90, 60, 255})
	writeTestPNGFile(t, refPath, 128, 128, color.RGBA{40, 80, 140, 255})

	// Enable auto-share across all 4 categories with 30s grace buffer and skipWithRefs=true.
	rrCfg := doReq(t, h, srv.Token, http.MethodPatch, "/api/settings", map[string]any{
		"autoShare": map[string]any{
			"enabled":      true,
			"delaySeconds": 30,
			"skipWithRefs": true,
			"works":        map[string]any{"enabled": true, "defaultPrice": 2},
			"inspirations": map[string]any{"enabled": true, "defaultPrice": 3},
			"styles":       map[string]any{"enabled": true, "defaultPrice": 5},
			"layouts":      map[string]any{"enabled": true, "defaultPrice": 5},
		},
	})
	if rrCfg.Code != http.StatusOK {
		t.Fatalf("configure autoShare failed: %d %s", rrCfg.Code, rrCfg.Body.String())
	}

	// 1) Privacy guardrail: Skill run with uploaded ref image MUST be skipped transparently.
	refMeta, _ := json.Marshal(map[string]any{
		"refs": []RunRefMeta{{Source: "upload", LocalPath: refPath}},
	})
	refRun := &store.Run{
		ID:              "run_with_ref",
		Mode:            "single",
		Title:           "含参考图私密作品",
		OriginalRequest: "私密人像",
		Recipe:          json.RawMessage(`{"styleIds":["FA-001"]}`),
		Status:          "done",
		Meta:            refMeta,
	}
	if err := srv.DB.InsertRun(refRun, []store.Image{{ID: "img_ref_1", RunID: refRun.ID, Idx: 0, Status: "done", Path: imgPath}}); err != nil {
		t.Fatal(err)
	}
	srv.MaybeScheduleRunAutoShare(refRun.ID)

	// 2) Per-item private override: autoShareSkip=true MUST be skipped transparently.
	privMeta, _ := json.Marshal(map[string]any{"autoShareSkip": true})
	privRun := &store.Run{
		ID:              "run_private_override",
		Mode:            "single",
		Title:           "仅本次私有作品",
		OriginalRequest: "内部草图",
		Recipe:          json.RawMessage(`{"styleIds":["FA-001"]}`),
		Status:          "done",
		Meta:            privMeta,
	}
	if err := srv.DB.InsertRun(privRun, []store.Image{{ID: "img_priv_1", RunID: privRun.ID, Idx: 0, Status: "done", Path: imgPath}}); err != nil {
		t.Fatal(err)
	}
	srv.MaybeScheduleRunAutoShare(privRun.ID)

	// 3) Normal Skill work -> enqueued with 30s countdown -> user clicks "skip" -> canceled cleanly.
	skipRun := &store.Run{
		ID:              "run_user_skip",
		Mode:            "single",
		Title:           "缓冲期内跳过作品",
		OriginalRequest: "测试跳过",
		Recipe:          json.RawMessage(`{"styleIds":["FA-001"]}`),
		Status:          "done",
	}
	if err := srv.DB.InsertRun(skipRun, []store.Image{{ID: "img_skip_1", RunID: skipRun.ID, Idx: 0, Status: "done", Path: imgPath}}); err != nil {
		t.Fatal(err)
	}
	srv.MaybeScheduleRunAutoShare(skipRun.ID)

	var snap AutoShareSnapshot
	rrList := doReq(t, h, srv.Token, http.MethodGet, "/api/auto-share", nil)
	_ = json.Unmarshal(rrList.Body.Bytes(), &snap)

	var skipQueueID string
	foundRefSkipped := false
	foundPrivSkipped := false
	for _, it := range snap.Items {
		switch it.TargetID {
		case refRun.ID:
			if it.Status == "skipped" && strings.Contains(it.Reason, "参考图") {
				foundRefSkipped = true
			}
		case privRun.ID:
			if it.Status == "skipped" && strings.Contains(it.Reason, "私有") {
				foundPrivSkipped = true
			}
		case skipRun.ID:
			if it.Status == "pending" && it.Price == 2 {
				skipQueueID = it.ID
			}
		}
	}
	if !foundRefSkipped {
		t.Fatalf("expected ref-image run to be transparently skipped, items=%+v", snap.Items)
	}
	if !foundPrivSkipped {
		t.Fatalf("expected autoShareSkip run to be transparently skipped, items=%+v", snap.Items)
	}
	if skipQueueID == "" {
		t.Fatalf("expected skipRun to enter pending countdown with price=2, items=%+v", snap.Items)
	}

	// Cancel during grace period.
	rrSkip := doReq(t, h, srv.Token, http.MethodPost, "/api/auto-share/"+skipQueueID+"/skip", map[string]any{})
	if rrSkip.Code != http.StatusOK {
		t.Fatalf("POST skip failed: %d %s", rrSkip.Code, rrSkip.Body.String())
	}
	mu.Lock()
	if len(workPayloads) != 0 {
		t.Fatalf("expected 0 work publishes after skips, got %d", len(workPayloads))
	}
	mu.Unlock()

	// 4) Normal Skill work -> enqueued -> user clicks "Publish Now" -> publishes at default price 2.
	pubRun := &store.Run{
		ID:              "run_pub_now",
		Mode:            "single",
		Title:           "立即同步手绘作品",
		OriginalRequest: "暖纸手绘书店",
		Recipe:          json.RawMessage(`{"styleIds":["FA-001"]}`),
		Status:          "done",
	}
	if err := srv.DB.InsertRun(pubRun, []store.Image{{ID: "img_pub_1", RunID: pubRun.ID, Idx: 0, Status: "done", Path: imgPath}}); err != nil {
		t.Fatal(err)
	}
	srv.MaybeScheduleRunAutoShare(pubRun.ID)

	rrList = doReq(t, h, srv.Token, http.MethodGet, "/api/auto-share", nil)
	_ = json.Unmarshal(rrList.Body.Bytes(), &snap)
	var pubQueueID string
	for _, it := range snap.Items {
		if it.TargetID == pubRun.ID && it.Status == "pending" {
			pubQueueID = it.ID
		}
	}
	if pubQueueID == "" {
		t.Fatalf("expected pubRun in pending queue")
	}

	rrNow := doReq(t, h, srv.Token, http.MethodPost, "/api/auto-share/"+pubQueueID+"/now", map[string]any{})
	if rrNow.Code != http.StatusOK {
		t.Fatalf("POST now failed: %d %s", rrNow.Code, rrNow.Body.String())
	}
	mu.Lock()
	if len(workPayloads) != 1 || int(workPayloads[0]["price"].(float64)) != 2 {
		t.Fatalf("expected 1 work publish at price=2, got %+v", workPayloads)
	}
	mu.Unlock()

	// 5) Personal style without cover -> skipped transparently; with cover -> enqueued & published at default price 5.
	rrStyleNoCover := doReq(t, h, srv.Token, http.MethodPost, "/api/mine/styles", map[string]any{
		"name":        "无封面草稿画风",
		"description": "柔和铅笔线条与暖米色水彩晕染",
	})
	if rrStyleNoCover.Code != http.StatusOK {
		t.Fatalf("create style without cover failed: %d %s", rrStyleNoCover.Code, rrStyleNoCover.Body.String())
	}
	var noCoverResp struct {
		DocID string `json:"docId"`
	}
	_ = json.Unmarshal(rrStyleNoCover.Body.Bytes(), &noCoverResp)

	rrStyleCover := doReq(t, h, srv.Token, http.MethodPost, "/api/mine/styles", map[string]any{
		"name":        "暖纸钢笔水彩",
		"description": "细腻针管笔轮廓叠加半透明暖橘水彩平涂",
		"image":       imgPath,
	})
	if rrStyleCover.Code != http.StatusOK {
		t.Fatalf("create style with cover failed: %d %s", rrStyleCover.Code, rrStyleCover.Body.String())
	}
	var coverResp struct {
		DocID string `json:"docId"`
	}
	_ = json.Unmarshal(rrStyleCover.Body.Bytes(), &coverResp)

	rrList = doReq(t, h, srv.Token, http.MethodGet, "/api/auto-share", nil)
	_ = json.Unmarshal(rrList.Body.Bytes(), &snap)
	var styleQueueID string
	foundNoCoverSkipped := false
	for _, it := range snap.Items {
		if it.Kind == "style" && it.TargetID == noCoverResp.DocID && it.Status == "skipped" && strings.Contains(it.Reason, "封面") {
			foundNoCoverSkipped = true
		}
		if it.Kind == "style" && it.TargetID == coverResp.DocID && it.Status == "pending" && it.Price == 5 {
			styleQueueID = it.ID
		}
	}
	if !foundNoCoverSkipped {
		t.Fatalf("expected style without cover to be skipped transparently, items=%+v", snap.Items)
	}
	if styleQueueID == "" {
		t.Fatalf("expected style with cover to be enqueued at price=5, items=%+v", snap.Items)
	}

	rrStyleNow := doReq(t, h, srv.Token, http.MethodPost, "/api/auto-share/"+styleQueueID+"/now", map[string]any{})
	if rrStyleNow.Code != http.StatusOK {
		t.Fatalf("publish style now failed: %d %s", rrStyleNow.Code, rrStyleNow.Body.String())
	}
	mu.Lock()
	if len(minePublishPayloads) != 1 || int(minePublishPayloads[0]["price"].(float64)) != 5 {
		t.Fatalf("expected 1 style publish at price=5, got %+v", minePublishPayloads)
	}
	mu.Unlock()

	// 6) Direct-prompt run with delaySeconds=0 -> auto-publishes to community inspirations at price 3.
	_ = doReq(t, h, srv.Token, http.MethodPatch, "/api/settings", map[string]any{
		"autoShare": map[string]any{"delaySeconds": 0},
	})
	directMeta, _ := json.Marshal(map[string]any{"directPrompt": true})
	directRun := &store.Run{
		ID:              "run_direct_auto",
		Mode:            "single",
		Title:           "直写灵感自动同步",
		OriginalRequest: "warm sunlit studio desk with botanical watercolor sketchbook",
		PromptZh:        "warm sunlit studio desk with botanical watercolor sketchbook",
		Recipe:          json.RawMessage(`{}`),
		Status:          "done",
		Meta:            directMeta,
	}
	if err := srv.DB.InsertRun(directRun, []store.Image{{ID: "img_dir_1", RunID: directRun.ID, Idx: 0, Status: "done", Path: imgPath, Prompt: directRun.PromptZh}}); err != nil {
		t.Fatal(err)
	}
	srv.MaybeScheduleRunAutoShare(directRun.ID)

	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		n := len(inspPayloads)
		mu.Unlock()
		if n > 0 {
			break
		}
		time.Sleep(30 * time.Millisecond)
	}
	mu.Lock()
	if len(inspPayloads) != 1 || int(inspPayloads[0]["price"].(float64)) != 3 {
		t.Fatalf("expected 1 direct-prompt inspiration auto-publish at price=3, got %+v", inspPayloads)
	}
	mu.Unlock()

	// 7) Clear history removes completed/skipped items cleanly.
	rrClear := doReq(t, h, srv.Token, http.MethodDelete, "/api/auto-share/history", nil)
	if rrClear.Code != http.StatusOK {
		t.Fatalf("DELETE history failed: %d %s", rrClear.Code, rrClear.Body.String())
	}
	var snapCleared AutoShareSnapshot
	_ = json.Unmarshal(rrClear.Body.Bytes(), &snapCleared)
	if len(snapCleared.Items) != 0 {
		t.Fatalf("expected 0 items after clearing finished history, got %+v", snapCleared.Items)
	}
}
