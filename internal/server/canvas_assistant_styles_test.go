package server

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/yang0/handraw-client/internal/resources"
)

func TestBuildCanvasAssistantPromptIncludesCatalogAndSchema(t *testing.T) {
	srv, _ := setupTestServer(t, "")
	ask := srv.buildCanvasAssistantPrompt(context.Background(), "帮我做一套手冲咖啡小红书6图")
	if !strings.Contains(ask, `"recommendedStyles"`) {
		t.Fatalf("expected recommendedStyles field in canvas assistant prompt")
	}
	if !strings.Contains(ask, "可选画风编号") || !strings.Contains(ask, "FA-002") {
		t.Fatalf("expected style catalog injected into canvas assistant prompt, got:\n%s", ask)
	}
}

func TestRecommendCanvasStylesLocallyMatchesTopicsAndSkipsLocked(t *testing.T) {
	styles := []resources.Style{
		{Number: "FA-001", Group: "FA 国际社论幽默", GroupCode: "FA", GroupZh: "国际社论幽默", NameZh: "毒舌漫画", Traits: "黑线、冷幽默", Source: "exclusive", Unlocked: false},
		{Number: "FA-036", Group: "FA 国际社论幽默", GroupCode: "FA", GroupZh: "国际社论幽默", NameZh: "极简粉彩社论", Traits: "极简线描、柔和粉彩、留白", Source: "official"},
		{Number: "FE-006", Group: "FE 新国风与传统工艺", GroupCode: "FE", GroupZh: "新国风与传统工艺", NameZh: "新国风水墨", Traits: "东方水墨、中国传统、宣纸肌理", Source: "official"},
		{Number: "FF-001", Group: "FF 3D黏土毛毡与纸雕", GroupCode: "FF", GroupZh: "3D黏土毛毡与纸雕", NameZh: "3D黏土公仔", Traits: "3D黏土、圆润立体、毛绒触感", Source: "official"},
		{Number: "FI-001", Group: "FI 写实摄影与视觉大片", GroupCode: "FI", GroupZh: "写实摄影与视觉大片", NameZh: "商业极简摄影", Traits: "科技品牌极简商业摄影、高级光影", Source: "official"},
	}

	gotGuofeng := recommendCanvasStylesLocally("做一套中秋节气茶道国风海报", styles, 3)
	if len(gotGuofeng) != 3 {
		t.Fatalf("expected 3 recommendations, got %+v", gotGuofeng)
	}
	if gotGuofeng[0].ID != "FE-006" {
		t.Fatalf("expected FE-006 top for Guofeng tea prompt, got %+v", gotGuofeng)
	}
	for _, rc := range gotGuofeng {
		if rc.ID == "FA-001" {
			t.Fatalf("expected locked style FA-001 to be skipped when not requested, got %+v", gotGuofeng)
		}
		if strings.TrimSpace(rc.Reason) == "" {
			t.Fatalf("expected non-empty reason for %+v", rc)
		}
	}

	got3D := recommendCanvasStylesLocally("设计一款可爱3D黏土盲盒小猫公仔", styles, 3)
	if len(got3D) == 0 || got3D[0].ID != "FF-001" {
		t.Fatalf("expected FF-001 top for 3D clay prompt, got %+v", got3D)
	}

	gotPhoto := recommendCanvasStylesLocally("极简数码产品商业摄影大片", styles, 3)
	if len(gotPhoto) == 0 || gotPhoto[0].ID != "FI-001" {
		t.Fatalf("expected FI-001 top for product photography prompt, got %+v", gotPhoto)
	}

	// Explicit mention of a locked style should still respect the user's direct request.
	gotExplicit := recommendCanvasStylesLocally("请用 FA-001 画风做一张职场吐槽海报", styles, 3)
	if len(gotExplicit) == 0 || gotExplicit[0].ID != "FA-001" {
		t.Fatalf("expected explicit FA-001 mention to rank first, got %+v", gotExplicit)
	}
}

func TestEnrichCanvasAssistantStylesReplacesInvalidAndSyncsRecommended(t *testing.T) {
	srv, _ := setupTestServer(t, "")
	raw := map[string]any{
		"title": "极简留白咖啡海报",
		"recommendedStyles": []any{
			map[string]any{"id": "ZZ-999", "reason": "不存在的编造编号"},
			map[string]any{"id": "FA-002", "reason": "极简留白线描，贴合海报构图"},
		},
		"nodes": []any{
			map[string]any{
				"id":   "params",
				"type": "parameters",
				"fields": map[string]any{
					"prompt": []any{"手冲咖啡馆窗边海报"},
					"style1": []any{"ZZ-999"},
				},
			},
		},
	}

	got := srv.enrichCanvasAssistantStyles(context.Background(), "帮我做一张极简留白咖啡海报", raw)
	nodes := got["nodes"].([]any)
	fields := nodes[0].(map[string]any)["fields"].(map[string]any)
	styles, ok := fields["style1"].([]string)
	if !ok || len(styles) != 1 || styles[0] != "FA-002" {
		t.Fatalf("expected invalid ZZ-999 replaced with valid FA-002, got %#v", fields["style1"])
	}
	recs, ok := got["recommendedStyles"].([]canvasStyleRecommendation)
	if !ok || len(recs) < 2 {
		t.Fatalf("expected enriched recommendedStyles slice, got %#v", got["recommendedStyles"])
	}
	if recs[0].ID != "FA-002" || !strings.Contains(recs[0].Reason, "极简留白线描") {
		t.Fatalf("expected FA-002 first with preserved LLM reason, got %+v", recs[0])
	}
}

func TestCanvasAssistantEndpointReturnsRecommendedStyles(t *testing.T) {
	srv, _ := setupTestServer(t, "")
	h := srv.Handler()

	rr := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/assistant", map[string]any{
		"prompt": "帮我做一个小红书手冲咖啡6张图工作流",
	})
	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rr.Code, rr.Body.String())
	}
	var resp struct {
		RecommendedStyles []canvasStyleRecommendation `json:"recommendedStyles"`
		Nodes             []map[string]any            `json:"nodes"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if len(resp.RecommendedStyles) == 0 {
		t.Fatalf("expected recommendedStyles in /api/canvas/assistant response, got empty")
	}
	fields, _ := resp.Nodes[0]["fields"].(map[string]any)
	styles, _ := toNonEmptyStringSlice(fields["style1"])
	if len(styles) != 1 || styles[0] != resp.RecommendedStyles[0].ID {
		t.Fatalf("expected node style1[0] (%v) to match top recommended style (%q)", styles, resp.RecommendedStyles[0].ID)
	}
}
