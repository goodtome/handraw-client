package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"
	"github.com/yang0/handraw-client/internal/resources"
	"github.com/yang0/handraw-client/internal/secrets"
	"github.com/yang0/handraw-client/internal/store"
)

func TestInspectProtectedResourceAllowsFreeOfficialAndBlocksExclusive(t *testing.T) {
	srv, _ := setupTestServer(t, "http://127.0.0.1:1")
	snap := communityCatalogSnapshot{
		Styles: []resources.Style{
			{
				Number:        "FG-026",
				NameZh:        "Japanese Pop Sticker Anime Poster",
				Source:        "official",
				PromptHidden:  false,
				SiteModelOnly: false,
				Unlocked:      true,
			},
			{
				Number:        "FA-001",
				NameZh:        "松散黑线冷幽默涂鸦",
				Source:        "exclusive",
				PromptHidden:  true,
				SiteModelOnly: true,
				UnlockCost:    2,
				Unlocked:      false,
			},
		},
		Layouts: []resources.Layout{
			{
				ID:            "SC-099",
				Name:          "新增官方免费版式",
				Source:        "official",
				PromptHidden:  false,
				SiteModelOnly: false,
				Unlocked:      true,
			},
		},
	}
	raw, _ := json.Marshal(snap)
	cacheKey := communityCatalogCacheKey + ":" + srv.Site.Base() + ":" + srv.Site.TokenFingerprint()
	srv.setMarketCache(cacheKey, raw)

	ctx := context.Background()
	if prot, _ := srv.inspectProtectedResource(ctx, "style", "FG-026"); prot {
		t.Fatalf("free official style FG-026 synced into community snapshot must NOT be treated as protected (#262)")
	}
	if prot, _ := srv.inspectProtectedResource(ctx, "layout", "SC-099"); prot {
		t.Fatalf("free official layout SC-099 synced into community snapshot must NOT be treated as protected (#262)")
	}
	prot, meta := srv.inspectProtectedResource(ctx, "style", "FA-001")
	if !prot || meta.Source != "exclusive" || meta.UnlockCost != 2 {
		t.Fatalf("exclusive style FA-001 must remain protected, got prot=%v meta=%+v", prot, meta)
	}
}

func TestSyncCustomResourcesClearsTombstoneOnLocalized404(t *testing.T) {
	var delHits atomic.Int32
	siteSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/auth/me":
			_, _ = w.Write([]byte(`{"username":"tester","displayName":"Tester"}`))
		case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/api/v1/me/resources/"):
			delHits.Add(1)
			w.WriteHeader(http.StatusNotFound)
			// Localized Chinese 404 body WITHOUT literal "404" substring (#262).
			_, _ = w.Write([]byte(`{"error":"资源不存在"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/me/resources":
			_, _ = w.Write([]byte(`{"items":[]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":"not found"}`))
		}
	}))
	defer siteSrv.Close()

	srv, _ := setupTestServer(t, siteSrv.URL)
	if err := secrets.Set(secrets.SiteToken, "hwt_test_sync_404"); err != nil {
		t.Fatalf("secrets.Set failed: %v", err)
	}

	uid := uuid.NewString()
	docID := "mine:" + uid
	doc := store.Doc{
		ID:        docID,
		Kind:      "style",
		Name:      "已删除自定义画风",
		Data:      json.RawMessage(`{"number":"MY-S-001"}`),
		RemoteID:  uid,
		RemoteRev: 1,
		Dirty:     true,
		Deleted:   true,
	}
	if err := srv.DB.PutDoc(&doc); err != nil {
		t.Fatalf("PutDoc failed: %v", err)
	}

	// First sync hits DELETE -> localized 404 -> must hard-delete the tombstone.
	if _, err := srv.syncResourcesInternal(context.Background()); err != nil {
		t.Fatalf("first sync failed: %v", err)
	}
	if delHits.Load() != 1 {
		t.Fatalf("expected 1 DELETE attempt on first sync, got %d", delHits.Load())
	}
	// Second sync must NOT issue another DELETE (no infinite 10-min 404 loop!).
	if _, err := srv.syncResourcesInternal(context.Background()); err != nil {
		t.Fatalf("second sync failed: %v", err)
	}
	if delHits.Load() != 1 {
		t.Fatalf("expected tombstone to be cleared after localized 404 (no repeat DELETE), got %d attempts", delHits.Load())
	}
}
