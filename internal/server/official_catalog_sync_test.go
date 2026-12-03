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

func TestWebCatalogJSONMergesNewOfficialStyleWithoutDowngradingExclusive(t *testing.T) {
	mockSite := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/community/resources":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok": true,
				"items": []map[string]any{
					{
						"code":          "FA-001",
						"kind":          "style",
						"sourceType":    "exclusive",
						"group":         "FA 国际社论幽默 / Editorial",
						"name":          "松散黑线冷幽默涂鸦",
						"unlockCost":    5,
						"unlocked":      false,
						"promptHidden":  true,
						"siteModelOnly": true,
					},
				},
			})
		case "/data/catalog.json":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"version": 1,
				"resources": []map[string]any{
					{
						"id":          "FA-001",
						"kind":        "style",
						"name":        "Playful Deadpan Doodle",
						"group":       "FA 国际社论幽默 / Editorial",
						"description": "should not downgrade exclusive FA-001",
						"image":       "/images/individual/FA/FA-001.webp",
					},
					{
						"id":          "FG-026",
						"kind":        "style",
						"name":        "Japanese Pop Sticker Anime Poster",
						"group":       "FG 动漫和赛璐璐 / Anime",
						"description": "日系波普动漫海报插画、满版构图、高饱和赛璐璐平涂",
						"image":       "/images/individual/FG/FG-026.webp",
					},
					{
						"id":          "SC-777",
						"kind":        "layout",
						"name":        "网站新增图型777",
						"group":       "social-card",
						"description": "网站 catalog.json 新增图型",
						"image":       "/images/layouts/social-cards/SC-777.webp",
					},
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer mockSite.Close()

	srv, _ := setupTestServer(t, mockSite.URL)
	srv.Site = site.NewWithBase(mockSite.URL, "test")
	h := srv.Handler()

	// FG-026 from /data/catalog.json must appear free & unlocked under group FG.
	rrFG := doReq(t, h, srv.Token, http.MethodGet, "/api/resources/styles?q=FG-026", nil)
	if rrFG.Code != 200 {
		t.Fatalf("GET FG-026 failed: %d %s", rrFG.Code, rrFG.Body.String())
	}
	var fgResp struct {
		Items []resources.Style `json:"items"`
	}
	if err := json.Unmarshal(rrFG.Body.Bytes(), &fgResp); err != nil {
		t.Fatal(err)
	}
	if len(fgResp.Items) != 1 || fgResp.Items[0].Number != "FG-026" || fgResp.Items[0].Source != "official" || !fgResp.Items[0].Unlocked || fgResp.Items[0].PromptHidden {
		t.Fatalf("expected FG-026 merged as free official style, got %+v", fgResp.Items)
	}
	if !strings.Contains(fgResp.Items[0].Traits, "日系波普动漫海报插画") {
		t.Fatalf("expected FG-026 traits hydrated from catalog.json description, got %q", fgResp.Items[0].Traits)
	}

	// FA-001 must remain exclusive & locked (never downgraded by /data/catalog.json).
	rrFA := doReq(t, h, srv.Token, http.MethodGet, "/api/resources/styles?q=FA-001", nil)
	var faResp struct {
		Items []resources.Style `json:"items"`
	}
	_ = json.Unmarshal(rrFA.Body.Bytes(), &faResp)
	if len(faResp.Items) != 1 || faResp.Items[0].Source != "exclusive" || faResp.Items[0].Unlocked || !faResp.Items[0].PromptHidden {
		t.Fatalf("expected FA-001 to remain protected exclusive, got %+v", faResp.Items)
	}

	// SC-777 layout from /data/catalog.json must also appear free & unlocked.
	rrLay := doReq(t, h, srv.Token, http.MethodGet, "/api/resources/layouts?q=SC-777", nil)
	if !strings.Contains(rrLay.Body.String(), "网站新增图型777") {
		t.Fatalf("expected SC-777 layout merged from catalog.json, got %s", rrLay.Body.String())
	}
}

func TestOnlineAddedOfficialStyleAndLayoutBuildAndGenerate(t *testing.T) {
	mockSite := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/community/resources":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok": true,
				"items": []map[string]any{
					{
						"code":          "FA-001",
						"kind":          "style",
						"sourceType":    "exclusive",
						"group":         "FA 国际社论幽默 / Editorial",
						"name":          "松散黑线冷幽默涂鸦",
						"unlockCost":    5,
						"unlocked":      false,
						"promptHidden":  true,
						"siteModelOnly": true,
					},
				},
			})
		case "/data/catalog.json":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"version": 1,
				"resources": []map[string]any{
					{
						"id":          "FG-026",
						"kind":        "style",
						"name":        "Japanese Pop Sticker Anime Poster",
						"group":       "FG 动漫和赛璐璐 / Anime",
						"description": "日系波普动漫海报插画、满版构图、高饱和赛璐璐平涂、粗描边潮流贴纸质感",
						"image":       "/images/individual/FG/FG-026.webp",
					},
					{
						"id":          "SC-777",
						"kind":        "layout",
						"name":        "网站新增图型777",
						"group":       "social-card",
						"description": "顶部主标题配潮流贴纸风主体与底部要点卡片",
						"image":       "/images/layouts/social-cards/SC-777.webp",
					},
				},
			})
		case "/api/v1/quote":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"quoteId":    "q-fg026",
				"totalCents": 0,
				"freeCount":  1,
				"affordable": true,
			})
		case "/api/v1/generate":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":    true,
				"image": "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+ip1sAAAAASUVORK5CYII=",
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer mockSite.Close()

	srv, _ := setupTestServer(t, mockSite.URL)
	srv.Site = site.NewWithBase(mockSite.URL, "test")
	h := srv.Handler()

	// 1. POST /api/prompt/build with online-added FG-026 + SC-777 succeeds, uses real traits,
	// and never injects local /files/remote proxy paths into the prompt.
	rrBuild := doReq(t, h, srv.Token, http.MethodPost, "/api/prompt", map[string]any{
		"theme":  "周末露营咖啡车",
		"style":  "FG-026",
		"layout": "SC-777",
		"mode":   "pure-image",
	})
	if rrBuild.Code != http.StatusOK {
		t.Fatalf("POST /api/prompt/build with FG-026 + SC-777 failed: %d %s", rrBuild.Code, rrBuild.Body.String())
	}
	var buildResp struct {
		Result struct {
			Primary  string `json:"primary"`
			StyleID  string `json:"styleId"`
			LayoutID string `json:"layoutId"`
		} `json:"result"`
		Preview map[string]string `json:"preview"`
	}
	if err := json.Unmarshal(rrBuild.Body.Bytes(), &buildResp); err != nil {
		t.Fatal(err)
	}
	if buildResp.Result.StyleID != "FG-026" || buildResp.Result.LayoutID != "SC-777" {
		t.Fatalf("expected FG-026 + SC-777 resolved, got %+v", buildResp.Result)
	}
	if !strings.Contains(buildResp.Result.Primary, "日系波普动漫海报插画") || !strings.Contains(buildResp.Result.Primary, "顶部主标题配潮流贴纸风主体") {
		t.Fatalf("expected online traits and layout instructions in prompt, got: %s", buildResp.Result.Primary)
	}
	if strings.Contains(buildResp.Result.Primary, "/files/remote") {
		t.Fatalf("prompt must not contain local /files/remote proxy path: %s", buildResp.Result.Primary)
	}

	// 2. English theme with online-only layout falls back cleanly to Chinese description/prompt.
	rrEn := doReq(t, h, srv.Token, http.MethodPost, "/api/prompt", map[string]any{
		"theme":  "Summer coffee truck poster",
		"style":  "FG-026",
		"layout": "SC-777",
	})
	if rrEn.Code != http.StatusOK {
		t.Fatalf("English build with FG-026 + SC-777 failed: %d %s", rrEn.Code, rrEn.Body.String())
	}
	if !strings.Contains(rrEn.Body.String(), "顶部主标题配潮流贴纸风主体") {
		t.Fatalf("expected English build to fall back to online layout prompt, got: %s", rrEn.Body.String())
	}

	// 3. FG-026 as style2 fusion also resolves cleanly.
	rrFuse := doReq(t, h, srv.Token, http.MethodPost, "/api/prompt", map[string]any{
		"theme":  "城市骑行",
		"style":  "FA-002",
		"style2": "FG-026",
	})
	if rrFuse.Code != http.StatusOK || !strings.Contains(rrFuse.Body.String(), "Japanese Pop Sticker Anime Poster") {
		t.Fatalf("expected FG-026 as style2 fusion to succeed, got %d %s", rrFuse.Code, rrFuse.Body.String())
	}

	// 4. Canvas POST /api/generate with FG-026 + SC-777 succeeds on a custom provider (no 400 unknown style).
	rrGen := doReq(t, h, srv.Token, http.MethodPost, "/api/generate", map[string]any{
		"mode":     "canvas",
		"modelRef": "openai:gpt-image-1",
		"items": []map[string]any{
			{
				"theme":  "露营手冲咖啡海报",
				"style":  "FG-026",
				"layout": "SC-777",
				"ratio":  "3:4",
				"mode":   "graphic-text",
			},
		},
	})
	if rrGen.Code != http.StatusOK {
		t.Fatalf("POST /api/generate with FG-026 + SC-777 failed: %d %s", rrGen.Code, rrGen.Body.String())
	}
	var genResp struct {
		Run struct {
			ID       string `json:"id"`
			PromptZh string `json:"promptZh"`
		} `json:"run"`
	}
	if err := json.Unmarshal(rrGen.Body.Bytes(), &genResp); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(genResp.Run.PromptZh, "日系波普动漫海报插画") {
		t.Fatalf("expected generated run prompt to include FG-026 traits, got: %q", genResp.Run.PromptZh)
	}

	// 5. Exclusive FA-001 must remain strictly blocked on custom providers (never leaked into local pack).
	rrExcl := doReq(t, h, srv.Token, http.MethodPost, "/api/generate", map[string]any{
		"mode":     "canvas",
		"modelRef": "openai:gpt-image-1",
		"items": []map[string]any{
			{"theme": "测试独占画风", "style": "FA-001"},
		},
	})
	if rrExcl.Code != http.StatusForbidden {
		t.Fatalf("expected 403 site_model_required for exclusive FA-001 on custom provider, got %d %s", rrExcl.Code, rrExcl.Body.String())
	}
}

func TestOnlineCatalogUpdateAndAutoRefreshOnGenerate(t *testing.T) {
	var ver atomic.Int32
	ver.Store(1)

	mockSite := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/community/resources":
			official := []map[string]any{}
			if ver.Load() >= 2 {
				official = append(official, map[string]any{
					"code":        "SC-001",
					"kind":        "layout",
					"sourceType":  "official_override",
					"category":    "social_card",
					"name":        "更新后社媒卡",
					"description": "新版社媒卡描述",
					"definition":  "线上更新后的全新双栏对比版式要求",
					"unlockCost":  0,
				})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":            true,
				"items":         []any{},
				"officialItems": official,
			})
		case "/data/catalog.json":
			resList := []map[string]any{}
			if ver.Load() >= 2 {
				resList = append(resList,
					map[string]any{
						"id":          "FG-027",
						"kind":        "style",
						"name":        "Neon Retro Arcade Poster",
						"group":       "FG 动漫和赛璐璐 / Anime",
						"description": "复古街机霓虹像素插画、荧光撞色描边",
						"image":       "/images/individual/FG/FG-027.webp",
					},
					map[string]any{
						"id":          "SC-998",
						"kind":        "layout",
						"name":        "未来新增图型998",
						"group":       "social-card",
						"description": "三段式步骤流程图解卡片",
						"image":       "/images/layouts/social-cards/SC-998.webp",
					},
					map[string]any{
						"id":          "FA-002",
						"kind":        "style",
						"name":        "Updated Minimal Ink v2",
						"group":       "FA 国际社论幽默 / Editorial",
						"description": "线上更新后的极简暖纸手绘新特征",
						"image":       "/images/individual/FA/FA-002.webp",
					},
				)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"version": ver.Load(), "resources": resList})
		default:
			http.NotFound(w, r)
		}
	}))
	defer mockSite.Close()

	srv, _ := setupTestServer(t, mockSite.URL)
	srv.Site = site.NewWithBase(mockSite.URL, "test")
	h := srv.Handler()

	// Warm catalog cache at v1 (before FG-027 / SC-998 / overrides exist).
	_ = doReq(t, h, srv.Token, http.MethodGet, "/api/resources/styles", nil)

	// Website publishes v2 resources while client still holds cached v1 snapshot.
	ver.Store(2)

	// POST /api/generate with brand-new FG-027 + SC-998 must auto-refresh catalog once and succeed.
	rrGen := doReq(t, h, srv.Token, http.MethodPost, "/api/generate", map[string]any{
		"mode":     "canvas",
		"modelRef": "openai:gpt-image-1",
		"items": []map[string]any{
			{"theme": "复古游戏厅海报", "style": "FG-027", "layout": "SC-998"},
		},
	})
	if rrGen.Code != http.StatusOK {
		t.Fatalf("expected auto-refresh generate for newly published FG-027 + SC-998 to succeed, got %d %s", rrGen.Code, rrGen.Body.String())
	}
	if !strings.Contains(rrGen.Body.String(), "复古街机霓虹像素插画") || !strings.Contains(rrGen.Body.String(), "三段式步骤流程图解卡片") {
		t.Fatalf("expected newly refreshed FG-027 traits and SC-998 layout in prompt, got: %s", rrGen.Body.String())
	}

	// Online-updated existing style FA-002 and layout override SC-001 take effect in prompt build.
	rrUpd := doReq(t, h, srv.Token, http.MethodPost, "/api/prompt", map[string]any{
		"theme":  "周一早会复盘",
		"style":  "FA-002",
		"layout": "SC-001",
	})
	if rrUpd.Code != http.StatusOK {
		t.Fatalf("expected prompt build with updated FA-002 + SC-001 to succeed, got %d %s", rrUpd.Code, rrUpd.Body.String())
	}
	if !strings.Contains(rrUpd.Body.String(), "线上更新后的极简暖纸手绘新特征") || !strings.Contains(rrUpd.Body.String(), "线上更新后的全新双栏对比版式要求") {
		t.Fatalf("expected online updated style traits & layout override in built prompt, got: %s", rrUpd.Body.String())
	}
}
