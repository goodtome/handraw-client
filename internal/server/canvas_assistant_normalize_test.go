package server

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestNormalizeCanvasAssistantSingleImageMergesSplitPrompt(t *testing.T) {
	// Exact repro from user report (#232): user asks for 1 image, LLM splits
	// subject + style + composition/whitespace into 3 prompt entries.
	raw := map[string]any{
		"title": "旅游手绘海报",
		"nodes": []any{
			map[string]any{
				"id":   "params",
				"type": "parameters",
				"mode": "cartesian",
				"fields": map[string]any{
					"prompt": []any{
						"旅游海报主视觉：目的地风景全景，山川湖海与地标建筑",
						"手绘插画风格，柔和水彩质感与细腻线条",
						"画面留白干净，构图简洁，主次分明，无多余装饰",
					},
					"style1": []any{"FA-001", "FB-002"},
					"layout": []any{"SC-008"},
					"ratio":  []any{"3:4"},
					"mode":   []any{"graphic-text"},
				},
			},
			map[string]any{
				"id":     "output",
				"type":   "output",
				"repeat": 2,
			},
		},
	}

	got := normalizeCanvasAssistantResponse("帮我做一张旅游海报，手绘插画风格，画面留白干净", raw)
	nodes := got["nodes"].([]any)
	params := nodes[0].(map[string]any)
	fields := params["fields"].(map[string]any)

	prompts, ok := fields["prompt"].([]string)
	if !ok || len(prompts) != 1 {
		t.Fatalf("expected 1 merged prompt for single-image request, got %#v", fields["prompt"])
	}
	if !strings.Contains(prompts[0], "旅游海报主视觉") || !strings.Contains(prompts[0], "手绘插画风格") || !strings.Contains(prompts[0], "画面留白干净") {
		t.Fatalf("merged prompt lost content: %q", prompts[0])
	}
	styles, ok := fields["style1"].([]string)
	if !ok || len(styles) != 1 || styles[0] != "FA-001" {
		t.Fatalf("expected single style1 for single-image request, got %#v", fields["style1"])
	}
	out := nodes[1].(map[string]any)
	if out["repeat"] != 1 {
		t.Fatalf("expected output repeat=1, got %#v", out["repeat"])
	}
}

func TestNormalizeCanvasAssistantImplicitSingleMergesModifierClauses(t *testing.T) {
	// Even without explicitly typing "一张", splitting style/composition clauses
	// into separate prompt items should be collapsed back into 1 prompt.
	raw := map[string]any{
		"raw": json.RawMessage(`{
			"title": "咖啡馆插画",
			"nodes": [{
				"id": "params",
				"type": "parameters",
				"fields": {
					"prompt": [
						"街角咖啡馆窗边，热拿铁与翻开的笔记本",
						"手绘水彩风格，温暖细腻线条与纸面质感",
						"构图简洁留白，暖色调自然光影"
					],
					"style1": ["FA-001"]
				}
			}]
		}`),
	}

	got := normalizeCanvasAssistantResponse("街角咖啡馆窗边热拿铁与笔记本，水彩手绘构图简洁", raw)
	inner, ok := got["raw"].(map[string]any)
	if !ok {
		t.Fatalf("expected raw to be decoded & normalized, got %T", got["raw"])
	}
	nodes := inner["nodes"].([]any)
	fields := nodes[0].(map[string]any)["fields"].(map[string]any)
	prompts, ok := fields["prompt"].([]string)
	if !ok || len(prompts) != 1 {
		t.Fatalf("expected 1 merged prompt when clauses are style/composition modifiers, got %#v", fields["prompt"])
	}
}

func TestNormalizeCanvasAssistantPreservesMultiImageSeries(t *testing.T) {
	raw := map[string]any{
		"title": "小红书手冲咖啡 4 页指南",
		"nodes": []any{
			map[string]any{
				"id":   "params",
				"type": "parameters",
				"fields": map[string]any{
					"prompt": []any{
						"封面：3分钟学会手冲咖啡",
						"步骤1：磨豆与水温控制",
						"步骤2：闷蒸与分段注水",
						"总结：新手避坑清单",
					},
					"style1": []any{"FA-001"},
				},
			},
			map[string]any{
				"id":     "output",
				"type":   "output",
				"repeat": 1,
			},
		},
	}

	got := normalizeCanvasAssistantResponse("帮我做一套4张小红书图文笔记，介绍手冲咖啡教程", raw)
	nodes := got["nodes"].([]any)
	fields := nodes[0].(map[string]any)["fields"].(map[string]any)
	prompts, ok := toNonEmptyStringSlice(fields["prompt"])
	if !ok || len(prompts) != 4 {
		t.Fatalf("expected 4 prompts preserved for explicit multi-image series, got %#v", fields["prompt"])
	}
}

func TestCanvasAssistantLocalFallbackSingleImage(t *testing.T) {
	srv, _ := setupTestServer(t, "")
	h := srv.Handler()

	rr := doReq(t, h, srv.Token, http.MethodPost, "/api/canvas/assistant", map[string]any{
		"prompt": "帮我做一张海边日落的手绘明信片",
	})
	if rr.Code != 200 {
		t.Fatalf("expected 200, got %d: %s", rr.Code, rr.Body.String())
	}
	var resp struct {
		Source string           `json:"source"`
		Nodes  []map[string]any `json:"nodes"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Source != "local" {
		t.Fatalf("expected local fallback in test server, got %q", resp.Source)
	}
	if len(resp.Nodes) < 2 {
		t.Fatalf("expected parameters + output nodes, got %+v", resp.Nodes)
	}
	fields, _ := resp.Nodes[0]["fields"].(map[string]any)
	prompts, _ := toNonEmptyStringSlice(fields["prompt"])
	if len(prompts) != 1 {
		t.Fatalf("expected single prompt in local fallback for single-image request, got %#v", prompts)
	}
}
