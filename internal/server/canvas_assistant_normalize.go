package server

import (
	"encoding/json"
	"regexp"
	"strings"
)

var (
	reMultiCountCN = regexp.MustCompile(`([2-9]|[1-9]\d+|[两二三四五六七八九十几多])\s*(?:张|幅|页|组|款|套|版|篇|个场景|个画面|个主题|个版本|个方案|种画风|种风格|种比例)`)
	reMultiCountEN = regexp.MustCompile(`(?i)\b([2-9]|[1-9]\d+|two|three|four|five|six|several|multiple)\s+(?:images?|pics?|pictures?|posters?|cards?|slides?|pages?|variants?|styles?)\b`)
	reSingleCN     = regexp.MustCompile(`(?:^|[^0-9一二三四五六七八九十两])(1|一|单)\s*(?:张|幅|张图|幅图|张海报|张插画|张封面|张配图|张壁纸|张主图|张卡片|图)`)
	reSingleEN     = regexp.MustCompile(`(?i)\b(?:1|one|a\s+single|single)\s+(?:image|pic|picture|poster|card|illustration|artwork)\b`)
	reSlidePrefix  = regexp.MustCompile(`^(?:封面|封底|尾页|结尾|总结|痛点|干货|亮点|步骤|场景|分镜|画面|图|页|第\s*\d+\s*[张页幅幕步]|p\s*\d+|slide\s*\d+|scene\s*\d+|\d+\s*[.、:：)\]])`)
)

func hasMultiCanvasImageIntent(userPrompt string) bool {
	s := strings.TrimSpace(userPrompt)
	if s == "" {
		return false
	}
	if reMultiCountCN.MatchString(s) || reMultiCountEN.MatchString(s) {
		return true
	}
	low := strings.ToLower(s)
	multiKeywords := []string{
		"系列", "套图", "组图", "多图", "多张", "多页", "轮播", "连环画", "分镜",
		"九宫格", "四宫格", "六宫格", "多宫格", "小红书笔记", "小红书图文", "图文笔记",
		"对比", "横评", "a/b", "ab测试", "矩阵", "批量", "全套", "分别生成",
		"各画一张", "每张", "拆成", "拆解成", "拆分为", "春夏秋冬", "四季",
		"carousel", "series", "batch", "compare", "comparison",
	}
	for _, kw := range multiKeywords {
		if strings.Contains(low, kw) {
			return true
		}
	}
	return false
}

// wantsSingleCanvasImage reports whether the user explicitly asked for a single
// image without expressing any multi-image, series, or comparison intent (#232).
func wantsSingleCanvasImage(userPrompt string) bool {
	s := strings.TrimSpace(userPrompt)
	if s == "" || hasMultiCanvasImageIntent(s) {
		return false
	}
	if reSingleCN.MatchString(s) || reSingleEN.MatchString(s) {
		return true
	}
	singlePhrases := []string{"单图", "只要一张", "只出一张", "只做一张", "只要1张", "只出1张", "只做1张"}
	for _, kw := range singlePhrases {
		if strings.Contains(s, kw) {
			return true
		}
	}
	return false
}

// isPromptModifierClause reports whether a generated prompt item reads like a
// pure style/composition/whitespace/lighting modifier rather than an independent
// scene or subject (#232).
func isPromptModifierClause(item string) bool {
	s := strings.TrimSpace(item)
	if s == "" {
		return false
	}
	if reSlidePrefix.MatchString(strings.ToLower(s)) {
		return false
	}
	modifierStarts := []string{
		"手绘", "插画风", "水彩", "油画", "彩铅", "素描", "涂鸦", "版画", "国风", "日系", "极简风", "扁平风", "赛博", "复古风",
		"画面留白", "留白", "构图", "配色", "色调", "色彩", "光影", "光线", "质感", "线条", "笔触", "氛围", "细节", "背景简洁", "整体风格", "艺术风格", "视觉风格",
	}
	for _, pref := range modifierStarts {
		if strings.HasPrefix(s, pref) {
			return true
		}
	}
	modifierTokens := []string{
		"风格", "质感", "线条", "笔触", "留白", "构图", "主次分明", "无多余装饰", "色调", "配色", "光影", "色彩柔和", "画风",
	}
	hits := 0
	for _, tok := range modifierTokens {
		if strings.Contains(s, tok) {
			hits++
		}
	}
	return hits >= 2
}

// looksLikeSplitSinglePrompt detects when an LLM split one image description
// into multiple aspect clauses (e.g. subject + style + composition/whitespace)
// instead of genuine distinct slides/scenes (#232).
func looksLikeSplitSinglePrompt(items []string) bool {
	if len(items) < 2 || len(items) > 6 {
		return false
	}
	slideMarked := 0
	modifierCount := 0
	for _, raw := range items {
		s := strings.TrimSpace(raw)
		if s == "" {
			continue
		}
		if reSlidePrefix.MatchString(strings.ToLower(s)) {
			slideMarked++
		}
		if isPromptModifierClause(s) {
			modifierCount++
		}
	}
	if slideMarked >= 2 {
		return false
	}
	return modifierCount >= 1
}

func joinPromptClauses(items []string) string {
	var parts []string
	for _, raw := range items {
		s := strings.TrimSpace(raw)
		if s == "" {
			continue
		}
		parts = append(parts, s)
	}
	if len(parts) <= 1 {
		if len(parts) == 1 {
			return parts[0]
		}
		return ""
	}
	var b strings.Builder
	for i, p := range parts {
		if i > 0 {
			prev := parts[i-1]
			if !strings.HasSuffix(prev, "。") && !strings.HasSuffix(prev, "，") &&
				!strings.HasSuffix(prev, "；") && !strings.HasSuffix(prev, "！") &&
				!strings.HasSuffix(prev, ".") && !strings.HasSuffix(prev, ",") &&
				!strings.HasSuffix(prev, ";") {
				b.WriteString("，")
			}
		}
		b.WriteString(p)
	}
	return b.String()
}

func toNonEmptyStringSlice(v any) ([]string, bool) {
	switch arr := v.(type) {
	case []string:
		var out []string
		for _, s := range arr {
			if t := strings.TrimSpace(s); t != "" {
				out = append(out, t)
			}
		}
		return out, true
	case []any:
		var out []string
		for _, el := range arr {
			if s, ok := el.(string); ok {
				if t := strings.TrimSpace(s); t != "" {
					out = append(out, t)
				}
			}
		}
		return out, true
	default:
		return nil, false
	}
}

func normalizeCanvasNodesForIntent(userPrompt string, nodes []any) {
	explicitSingle := wantsSingleCanvasImage(userPrompt)
	multiIntent := hasMultiCanvasImageIntent(userPrompt)
	if multiIntent {
		return
	}
	for _, rawNode := range nodes {
		node, ok := rawNode.(map[string]any)
		if !ok {
			continue
		}
		ntype, _ := node["type"].(string)
		switch ntype {
		case "parameters":
			fields, ok := node["fields"].(map[string]any)
			if !ok {
				continue
			}
			if prompts, ok := toNonEmptyStringSlice(fields["prompt"]); ok && len(prompts) > 1 {
				if explicitSingle || looksLikeSplitSinglePrompt(prompts) {
					fields["prompt"] = []string{joinPromptClauses(prompts)}
				}
			}
			if explicitSingle {
				for _, dim := range []string{"style1", "layout", "ratio", "mode", "colors", "tones", "moods"} {
					if vals, ok := toNonEmptyStringSlice(fields[dim]); ok && len(vals) > 1 {
						fields[dim] = []string{vals[0]}
					}
				}
			}
		case "parameter":
			paramKey, _ := node["parameter"].(string)
			if paramKey == "prompt" {
				if prompts, ok := toNonEmptyStringSlice(node["values"]); ok && len(prompts) > 1 {
					if explicitSingle || looksLikeSplitSinglePrompt(prompts) {
						node["values"] = []string{joinPromptClauses(prompts)}
					}
				}
			} else if explicitSingle {
				if vals, ok := toNonEmptyStringSlice(node["values"]); ok && len(vals) > 1 {
					node["values"] = []string{vals[0]}
				}
			}
		case "themes":
			data, ok := node["data"].(map[string]any)
			if !ok {
				continue
			}
			if prompts, ok := toNonEmptyStringSlice(data["items"]); ok && len(prompts) > 1 {
				if explicitSingle || looksLikeSplitSinglePrompt(prompts) {
					data["items"] = []string{joinPromptClauses(prompts)}
				}
			}
		case "styles":
			if !explicitSingle {
				continue
			}
			if data, ok := node["data"].(map[string]any); ok {
				if vals, ok := toNonEmptyStringSlice(data["items"]); ok && len(vals) > 1 {
					data["items"] = []string{vals[0]}
				}
			}
		case "output":
			if explicitSingle {
				node["repeat"] = 1
			}
		}
	}
}

// normalizeCanvasAssistantResponse ensures single-image user requests and
// clause-split prompt arrays are collapsed back into one intact prompt (#232).
func normalizeCanvasAssistantResponse(userPrompt string, resp map[string]any) map[string]any {
	if resp == nil {
		return resp
	}
	if nodes, ok := resp["nodes"].([]any); ok {
		normalizeCanvasNodesForIntent(userPrompt, nodes)
	}
	if rawVal, exists := resp["raw"]; exists {
		switch rv := rawVal.(type) {
		case map[string]any:
			if nodes, ok := rv["nodes"].([]any); ok {
				normalizeCanvasNodesForIntent(userPrompt, nodes)
			}
		case json.RawMessage:
			var parsed map[string]any
			if json.Unmarshal(rv, &parsed) == nil {
				if nodes, ok := parsed["nodes"].([]any); ok {
					normalizeCanvasNodesForIntent(userPrompt, nodes)
					resp["raw"] = parsed
				}
			}
		}
	}
	return resp
}
