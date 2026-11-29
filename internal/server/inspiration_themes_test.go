package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/yang0/handraw-client/internal/secrets"
	"github.com/yang0/handraw-client/internal/site"
)

func TestParseAIInspirationThemesAndExclude(t *testing.T) {
	raw := "```json\n" + `{
		"themes": [
			{"tag": "单图", "text": "旧主题A"},
			{"tag": "单图", "text": "冬夜热气腾腾的社区馄饨摊，窗上凝结雾气"},
			{"tag": "多图", "text": "画 4 张阳台多肉植物换盆、浇水、晒太阳和度夏指南"},
			{"tag": "海报", "text": "做一张复古黑胶唱片交换集市手绘竖版海报"}
		]
	}` + "\n```"

	items, ok := parseAIInspirationThemes(raw, []string{"旧主题A"})
	if !ok || len(items) != 3 {
		t.Fatalf("expected 3 parsed themes, got ok=%v items=%+v", ok, items)
	}
	if items[0].Tag != "单图" || items[0].Text != "冬夜热气腾腾的社区馄饨摊，窗上凝结雾气" {
		t.Fatalf("unexpected single theme (should skip excluded): %+v", items[0])
	}
	if items[1].Tag != "多图" || items[2].Tag != "海报" {
		t.Fatalf("unexpected tags order: %+v", items)
	}
}

func TestCreateInspirationThemesSiteGateway(t *testing.T) {
	srv, _ := setupTestServer(t, "")
	h := srv.Handler()

	var gotScope string
	mockSite := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/ai/chat" {
			http.NotFound(w, r)
			return
		}
		var req map[string]any
		_ = json.NewDecoder(r.Body).Decode(&req)
		gotScope, _ = req["featureScope"].(string)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"ok":         true,
			"capability": "text",
			"content": `{
				"themes": [
					{"tag": "单图", "text": "深秋森林火车站台上等车的毛衣旅人与红枫叶"},
					{"tag": "多图", "text": "画 4 张城市菜鸟露台种番茄全流程：育苗、搭架、授粉、采摘"},
					{"tag": "海报", "text": "做一张社区旧物漂流市集与维修角暖纸手绘海报"}
				]
			}`,
		})
	}))
	defer mockSite.Close()

	srv.Site = site.NewWithBase(mockSite.URL, "test")
	_ = secrets.Set(secrets.SiteToken, "tok_test_ai_themes")
	defer func() { _ = secrets.Delete(secrets.SiteToken) }()

	rr := doReq(t, h, srv.Token, http.MethodPost, "/api/create/inspiration-themes", map[string]any{
		"style":     "FA-002",
		"styleName": "暖纸彩铅",
		"exclude":   []string{"清晨阳光洒进窗台的手冲咖啡桌，温暖治愈的手绘风插画"},
	})
	if rr.Code != 200 {
		t.Fatalf("expected 200, got %d: %s", rr.Code, rr.Body.String())
	}
	if gotScope != "client_chat" {
		t.Fatalf("expected FeatureScope=client_chat, got %q", gotScope)
	}
	var resp struct {
		OK     bool                   `json:"ok"`
		Source string                 `json:"source"`
		Themes []inspirationThemeItem `json:"themes"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if !resp.OK || resp.Source != "site" || len(resp.Themes) != 3 {
		t.Fatalf("unexpected AI response: %+v", resp)
	}
	if resp.Themes[0].Text != "深秋森林火车站台上等车的毛衣旅人与红枫叶" {
		t.Fatalf("unexpected AI theme 0: %+v", resp.Themes[0])
	}
}

func TestCreateInspirationThemesOfflineFallback(t *testing.T) {
	srv, _ := setupTestServer(t, "")
	h := srv.Handler()
	_ = secrets.Delete(secrets.SiteToken)

	prev := []string{
		"清晨阳光洒进窗台的手冲咖啡桌，温暖治愈的手绘风插画",
		"画 4 张周末去菜市场买菜做饭的治愈日常手账，温暖生活气息",
		"做一张春日手作市集竖版海报，暖纸手绘插画质感",
	}
	rr := doReq(t, h, srv.Token, http.MethodPost, "/api/create/inspiration-themes", map[string]any{
		"exclude": prev,
	})
	if rr.Code != 200 {
		t.Fatalf("expected 200 offline fallback, got %d: %s", rr.Code, rr.Body.String())
	}
	var resp struct {
		OK     bool                   `json:"ok"`
		Source string                 `json:"source"`
		Themes []inspirationThemeItem `json:"themes"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if !resp.OK || resp.Source != "local" || len(resp.Themes) != 3 {
		t.Fatalf("unexpected fallback response: %+v", resp)
	}
	for i, th := range resp.Themes {
		if th.Text == prev[i] {
			t.Fatalf("fallback repeated excluded item %d: %q", i, th.Text)
		}
	}
}
