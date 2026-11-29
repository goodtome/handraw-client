package server

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yang0/handraw-client/internal/secrets"
	"github.com/yang0/handraw-client/internal/site"
	"github.com/yang0/handraw-client/internal/store"
)

func makeSolidTestPNG(t *testing.T, w, h int, c color.RGBA) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestWorkRefetchRestoresCorruptedAndDeletedLocalImageViaSiteTask(t *testing.T) {
	srv, _ := setupTestServer(t, "")
	h := srv.Handler()

	goodPNG := makeSolidTestPNG(t, 64, 48, color.RGBA{220, 80, 60, 255})
	var gotOriginalQuery string
	mockSite := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/studio/tasks":
			if r.URL.Query().Get("id") != "task_refetch_1" {
				http.NotFound(w, r)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":     true,
				"taskId": "task_refetch_1",
				"genId":  "gen_refetch_1",
				"status": "success",
				"images": []string{"/generated/u1/orig_01.png"},
			})
		case "/generated/u1/orig_01.png":
			gotOriginalQuery = r.URL.Query().Get("original")
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(goodPNG)
		default:
			http.NotFound(w, r)
		}
	}))
	defer mockSite.Close()

	srv.Site = site.NewWithBase(mockSite.URL, "test")
	_ = secrets.Set(secrets.SiteToken, "tok_test_refetch")
	defer func() { _ = secrets.Delete(secrets.SiteToken) }()

	runDir := filepath.Join(t.TempDir(), "run_broken")
	if err := os.MkdirAll(runDir, 0o755); err != nil {
		t.Fatal(err)
	}
	corruptPath := filepath.Join(runDir, "01.png")
	if err := os.WriteFile(corruptPath, []byte("not-a-valid-png"), 0o644); err != nil {
		t.Fatal(err)
	}

	run := &store.Run{
		ID:     "run_broken_1",
		Mode:   "single",
		Title:  "损坏图片测试",
		Source: "site",
		Status: "done",
		Dir:    runDir,
	}
	imgs := []store.Image{{
		ID:           "img_broken_1",
		Idx:          0,
		Status:       "done",
		Path:         corruptPath,
		RemoteTaskID: "task_refetch_1",
		Meta:         json.RawMessage(`{"requestId":"req_refetch_1"}`),
	}}
	if err := srv.DB.InsertRun(run, imgs); err != nil {
		t.Fatal(err)
	}

	// Simulate user deleting the whole folder before clicking refetch!
	if err := os.RemoveAll(runDir); err != nil {
		t.Fatal(err)
	}

	rr := doReq(t, h, srv.Token, http.MethodPost, "/api/works/run_broken_1/refetch", map[string]any{})
	if rr.Code != 200 {
		t.Fatalf("expected 200 refetch, got %d: %s", rr.Code, rr.Body.String())
	}
	if gotOriginalQuery != "1" {
		t.Fatalf("expected FetchOriginal to request ?original=1, got %q", gotOriginalQuery)
	}

	var resp struct {
		OK             bool      `json:"ok"`
		RefetchedCount int       `json:"refetchedCount"`
		Run            store.Run `json:"run"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if !resp.OK || resp.RefetchedCount != 1 || len(resp.Run.Images) != 1 {
		t.Fatalf("unexpected refetch response: %+v", resp)
	}
	restored := resp.Run.Images[0]
	if restored.Width != 64 || restored.Height != 48 {
		t.Fatalf("expected restored 64x48, got %dx%d", restored.Width, restored.Height)
	}
	if restored.Thumb == "" {
		t.Fatalf("expected regenerated thumbnail path")
	}
	diskBytes, err := os.ReadFile(restored.Path)
	if err != nil {
		t.Fatalf("restored file unreadable: %v", err)
	}
	if !bytes.Equal(diskBytes, goodPNG) {
		t.Fatalf("restored bytes mismatch")
	}
	if _, err := os.Stat(restored.Thumb); err != nil {
		t.Fatalf("regenerated thumbnail missing: %v", err)
	}
	// Verify remoteUrl was cached back into meta while preserving requestId.
	remoteURL, reqID := extractImageMetaRefs(restored.Meta)
	if remoteURL != "/generated/u1/orig_01.png" || reqID != "req_refetch_1" {
		t.Fatalf("expected meta to retain requestId and store remoteUrl, got remoteUrl=%q reqID=%q", remoteURL, reqID)
	}
}

func TestWorkRefetchFallbackToPublishedWork(t *testing.T) {
	srv, _ := setupTestServer(t, "")
	h := srv.Handler()

	goodPNG := makeSolidTestPNG(t, 80, 60, color.RGBA{40, 140, 200, 255})
	mockSite := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/works/work_pub_99":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok": true,
				"work": map[string]any{
					"id":     "work_pub_99",
					"images": []string{"/uploads/works/pub_99.png"},
				},
			})
		case "/uploads/works/pub_99.png":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(goodPNG)
		default:
			http.NotFound(w, r)
		}
	}))
	defer mockSite.Close()

	srv.Site = site.NewWithBase(mockSite.URL, "test")
	_ = secrets.Delete(secrets.SiteToken)

	runDir := filepath.Join(t.TempDir(), "run_pub")
	run := &store.Run{
		ID:              "run_pub_99",
		Mode:            "single",
		Title:           "已发布本地作品",
		Source:          "provider",
		Status:          "done",
		Dir:             runDir,
		PublishedWorkID: "work_pub_99",
	}
	imgs := []store.Image{{
		ID:     "img_pub_99",
		Idx:    0,
		Status: "done",
		Path:   filepath.Join(runDir, "01.png"),
	}}
	if err := srv.DB.InsertRun(run, imgs); err != nil {
		t.Fatal(err)
	}

	rr := doReq(t, h, srv.Token, http.MethodPost, "/api/works/run_pub_99/refetch", map[string]any{"imageId": "img_pub_99"})
	if rr.Code != 200 {
		t.Fatalf("expected 200 refetch from published work, got %d: %s", rr.Code, rr.Body.String())
	}
	got, err := srv.DB.GetRun("run_pub_99")
	if err != nil {
		t.Fatal(err)
	}
	if got.Images[0].Width != 80 || got.Images[0].Height != 60 {
		t.Fatalf("expected 80x60 from published work, got %dx%d", got.Images[0].Width, got.Images[0].Height)
	}
}

func TestWorkRefetchLocalOnlyReturnsHelpfulError(t *testing.T) {
	srv, _ := setupTestServer(t, "")
	h := srv.Handler()

	run := &store.Run{
		ID:     "run_local_only",
		Mode:   "single",
		Title:  "本地接口生图",
		Source: "provider",
		Status: "done",
		Dir:    t.TempDir(),
	}
	imgs := []store.Image{{
		ID:     "img_local_only",
		Idx:    0,
		Status: "done",
		Path:   filepath.Join(run.Dir, "01.png"),
	}}
	if err := srv.DB.InsertRun(run, imgs); err != nil {
		t.Fatal(err)
	}

	rr := doReq(t, h, srv.Token, http.MethodPost, "/api/works/run_local_only/refetch", map[string]any{})
	if rr.Code != 400 {
		t.Fatalf("expected 400 for local-only unpublished run, got %d: %s", rr.Code, rr.Body.String())
	}
	if !strings.Contains(rr.Body.String(), "没有可重新拉取的远端图片源") {
		t.Fatalf("expected clear Chinese message, got: %s", rr.Body.String())
	}
}
