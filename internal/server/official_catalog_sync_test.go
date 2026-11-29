package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/yang0/handraw-client/internal/resources"
	"github.com/yang0/handraw-client/internal/site"
	"github.com/yang0/handraw-client/internal/updater"
)

func TestOfficialCatalogOverridesHiddenAndManualUpdate(t *testing.T) {
	var version atomic.Int32
	version.Store(1)

	mockSite := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/community/resources":
			official := []map[string]any{
				{
					"code":        "FA-888",
					"kind":        "style",
					"sourceType":  "official",
					"group":       "FA 艺术插画 / Art",
					"name":        "官网新增水彩绘本风",
					"description": "官网后台新增官方画风",
					"definition":  "柔和手工水彩绘本，暖纸颗粒质感",
					"image":       "/uploads/fa888.webp",
					"unlockCost":  0,
				},
				{
					"code":        "SC-008",
					"kind":        "layout",
					"sourceType":  "official_override",
					"category":    "social_card",
					"name":        "官网新版图上文下留白卡",
					"description": "官网更新后的图型说明",
					"definition":  "顶部大图，底部大留白与清晰手写标题",
					"image":       "/uploads/sc008_v2.webp",
					"unlockCost":  0,
				},
			}
			if version.Load() >= 2 {
				official = append(official, map[string]any{
					"code":        "SC-999",
					"kind":        "layout",
					"sourceType":  "official",
					"category":    "infographic",
					"name":        "官网刚发布的新图型",
					"description": "全新信息图版式",
					"definition":  "三栏纵向结构化信息图",
					"image":       "/uploads/sc999.webp",
					"unlockCost":  0,
				})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":            true,
				"items":         []any{},
				"officialItems": official,
				"hiddenIds":     []string{"FA-002"},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer mockSite.Close()

	prevFeed := updater.ResourceFeed
	updater.ResourceFeed = []string{mockSite.URL + "/static/client/resources"}
	defer func() { updater.ResourceFeed = prevFeed }()

	srv, _ := setupTestServer(t, mockSite.URL)
	srv.Site = site.NewWithBase(mockSite.URL, "test")
	h := srv.Handler()

	// 1. Official style FA-888 appears free & unlocked; hidden FA-002 is suppressed.
	rrStyles := doReq(t, h, srv.Token, http.MethodGet, "/api/resources/styles", nil)
	if rrStyles.Code != 200 {
		t.Fatalf("GET /api/resources/styles failed: %d %s", rrStyles.Code, rrStyles.Body.String())
	}
	var stylesResp struct {
		Items []resources.Style `json:"items"`
	}
	if err := json.Unmarshal(rrStyles.Body.Bytes(), &stylesResp); err != nil {
		t.Fatal(err)
	}
	var foundNew, foundHidden bool
	for _, st := range stylesResp.Items {
		if st.Number == "FA-888" {
			foundNew = true
			if st.Source != "official" || !st.Unlocked || st.PromptHidden || !strings.Contains(st.Traits, "柔和手工水彩绘本") {
				t.Fatalf("unexpected official style fields: %+v", st)
			}
		}
		if st.Number == "FA-002" {
			foundHidden = true
		}
	}
	if !foundNew {
		t.Fatalf("expected website-added official style FA-888 in client styles")
	}
	if foundHidden {
		t.Fatalf("expected website-hidden style FA-002 to be filtered out")
	}

	// 2. Official layout override SC-008 replaces bundled copy cleanly without duplicating.
	rrLayouts := doReq(t, h, srv.Token, http.MethodGet, "/api/resources/layouts?category=social_card", nil)
	if rrLayouts.Code != 200 {
		t.Fatalf("GET /api/resources/layouts failed: %d %s", rrLayouts.Code, rrLayouts.Body.String())
	}
	var layResp struct {
		Items []resources.Layout `json:"items"`
	}
	if err := json.Unmarshal(rrLayouts.Body.Bytes(), &layResp); err != nil {
		t.Fatal(err)
	}
	sc008Count := 0
	for _, l := range layResp.Items {
		if l.ID == "SC-008" {
			sc008Count++
			if l.Name != "官网新版图上文下留白卡" {
				t.Fatalf("expected overridden SC-008 name, got %q", l.Name)
			}
		}
	}
	if sc008Count != 1 {
		t.Fatalf("expected exactly 1 SC-008 layout after override, got %d", sc008Count)
	}

	// 3. Website publishes SC-999 -> manual POST /api/update/resources immediately pulls it.
	version.Store(2)
	rrUpd := doReq(t, h, srv.Token, http.MethodPost, "/api/update/resources", map[string]any{})
	if rrUpd.Code != 200 {
		t.Fatalf("POST /api/update/resources failed: %d %s", rrUpd.Code, rrUpd.Body.String())
	}
	rrLayouts2 := doReq(t, h, srv.Token, http.MethodGet, "/api/resources/layouts?q=SC-999", nil)
	if !strings.Contains(rrLayouts2.Body.String(), "官网刚发布的新图型") {
		t.Fatalf("expected manual update to pull newly added website layout SC-999, got: %s", rrLayouts2.Body.String())
	}
}
