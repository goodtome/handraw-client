package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/yang0/handraw-client/internal/secrets"
)

// #223: Editing a published inspiration via PATCH /api/inspirations/{id} automatically
// syncs the updated prompt & metadata to POST /api/inspirations/{publishedId}/update
// on the website; unpublished items do not call the site; batch sync updates all published items.
func TestInspirationPatchAutoSyncAndBatchSyncOnline(t *testing.T) {
	var mu sync.Mutex
	var updateCalls []map[string]any
	var updatePaths []string

	siteSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/api/inspirations/") && strings.HasSuffix(r.URL.Path, "/update") {
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			updatePaths = append(updatePaths, r.URL.Path)
			updateCalls = append(updateCalls, body)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "updated": true})
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer siteSrv.Close()

	srv, _ := setupTestServer(t, siteSrv.URL)
	if err := secrets.Set(secrets.SiteToken, "hwt_test_sync_token"); err != nil {
		t.Fatalf("set site token: %v", err)
	}
	h := srv.Handler()

	// Seed 1 published inspiration and 1 unpublished inspiration directly.
	pubItem, err := srv.saveInspiration("insp_local_pub_1", inspirationData{
		Title:        "旧标题",
		Prompt:       "提示词在评论区👇",
		Source:       "x",
		SourceURL:    "https://x.com/MrLarus/status/2103474938908647816",
		SourceAuthor: "@MrLarus",
		PublishedID:  "insp_online_abc123",
		PublishedURL: siteSrv.URL + "/?view=inspirations&id=insp_online_abc123",
	})
	if err != nil {
		t.Fatal(err)
	}
	unpubItem, err := srv.saveInspiration("insp_local_draft_1", inspirationData{
		Title:  "本地草稿",
		Prompt: "draft prompt",
		Source: "local",
	})
	if err != nil {
		t.Fatal(err)
	}

	// 1. Patch unpublished item -> zero site calls.
	rrDraft := doReq(t, h, srv.Token, http.MethodPatch, "/api/inspirations/"+unpubItem.ID, map[string]any{
		"prompt": "updated draft prompt",
	})
	if rrDraft.Code != 200 {
		t.Fatalf("patch draft failed: %d %s", rrDraft.Code, rrDraft.Body.String())
	}
	mu.Lock()
	if len(updateCalls) != 0 {
		t.Fatalf("expected 0 site update calls for unpublished item, got %d", len(updateCalls))
	}
	mu.Unlock()

	// 2. Patch published item -> automatically syncs to /api/inspirations/insp_online_abc123/update.
	newPrompt := "Create a 9:16 editorial moon poster on ivory paper with vermilion glow"
	rrPub := doReq(t, h, srv.Token, http.MethodPatch, "/api/inspirations/"+pubItem.ID, map[string]any{
		"title":  "东方流光留白海报",
		"prompt": newPrompt,
		"tags":   []string{"海报", "东方美学"},
	})
	if rrPub.Code != 200 {
		t.Fatalf("patch published failed: %d %s", rrPub.Code, rrPub.Body.String())
	}
	var patchResp struct {
		OK          bool `json:"ok"`
		CloudSynced bool `json:"cloudSynced"`
	}
	_ = json.Unmarshal(rrPub.Body.Bytes(), &patchResp)
	if !patchResp.OK || !patchResp.CloudSynced {
		t.Fatalf("expected cloudSynced=true, got %s", rrPub.Body.String())
	}
	mu.Lock()
	if len(updatePaths) != 1 || updatePaths[0] != "/api/inspirations/insp_online_abc123/update" {
		t.Fatalf("unexpected site update paths: %+v", updatePaths)
	}
	if updateCalls[0]["prompt"] != newPrompt || updateCalls[0]["title"] != "东方流光留白海报" {
		t.Fatalf("unexpected synced payload: %+v", updateCalls[0])
	}
	mu.Unlock()

	// 3. Batch sync endpoint updates only published items.
	rrBatch := doReq(t, h, srv.Token, http.MethodPost, "/api/inspirations/sync-published", map[string]any{})
	if rrBatch.Code != 200 {
		t.Fatalf("batch sync failed: %d %s", rrBatch.Code, rrBatch.Body.String())
	}
	var batchResp struct {
		OK     bool `json:"ok"`
		Total  int  `json:"total"`
		Synced int  `json:"synced"`
		Failed int  `json:"failed"`
	}
	_ = json.Unmarshal(rrBatch.Body.Bytes(), &batchResp)
	if !batchResp.OK || batchResp.Total != 1 || batchResp.Synced != 1 || batchResp.Failed != 0 {
		t.Fatalf("unexpected batch sync response: %+v", batchResp)
	}
}
