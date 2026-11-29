package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// #222 + #229: Verify that X clips with teaser main tweets + author reply prompts
// (a) upgrade truncated Note Tweet replies via replyUrls -> FxTwitter,
// (b) store ONLY the clean reply prompt in `prompt` (stripping "Prompt:\n" & teaser hype), and
// (c) drop stranger @mention chatter replies from both `prompt` and `rawText`.
func TestInspirationClipXReplyExpansionAndCleanPrompt(t *testing.T) {
	cleanBody := "Create a 9:16 editorial poster on warm ivory paper with oversized vermilion typography, fine ink lines, balanced negative space, and crisp museum print grain."
	fullReply := "Prompt:\n" + cleanBody
	fxSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"code": 200,
			"tweet": map[string]any{
				"id":   "2109999999999999999",
				"url":  "https://x.com/MrLarus/status/2109999999999999999",
				"text": fullReply,
				"author": map[string]any{
					"name":        "MrLarus",
					"screen_name": "MrLarus",
				},
			},
		})
	}))
	defer fxSrv.Close()

	prevBase := fxTwitterAPIBase
	prevAllow := allowPrivateURLFetchForTest
	fxTwitterAPIBase = fxSrv.URL
	allowPrivateURLFetchForTest = true
	defer func() {
		fxTwitterAPIBase = prevBase
		allowPrivateURLFetchForTest = prevAllow
	}()

	srv, _ := setupTestServer(t, "")
	h := srv.Handler()

	mainTeaser := "GPT-Image 2.5 东方诗意海报！\n1. 西湖雨\n2. 白露初凝\n提示词在评论区👇"
	truncatedReply := "Prompt:\nCreate a 9:16 editorial poster on warm ivory paper…\n显示更多"
	rr := doReq(t, h, srv.Token, http.MethodPost, "/api/inspirations/clip", map[string]any{
		"title":         "东方诗意海报",
		"rawText":       "[主推文]\n" + mainTeaser + "\n\n[作者评论区补充]\n" + truncatedReply,
		"prompt":        "[主推文]\n" + mainTeaser + "\n\n[作者评论区补充]\n" + truncatedReply,
		"replyTexts":    []string{truncatedReply, "@Sirilee2026 谢谢兄弟，再点个关注吧😄"},
		"replyUrls":     []string{"https://x.com/MrLarus/status/2109999999999999999"},
		"sourceUrl":     "https://x.com/MrLarus/status/2108888888888888888",
		"sourceAuthor":  "@MrLarus",
		"sourceChannel": "x",
		"autoOrganize":  false,
	})
	if rr.Code != 200 {
		t.Fatalf("clip failed: %d %s", rr.Code, rr.Body.String())
	}
	var resp struct {
		OK   bool            `json:"ok"`
		Item inspirationItem `json:"item"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Item.Prompt != cleanBody {
		t.Fatalf("expected clean expanded reply body in Prompt:\nwant: %q\ngot:  %q", cleanBody, resp.Item.Prompt)
	}
	if strings.Contains(resp.Item.Prompt, "Sirilee2026") || strings.Contains(resp.Item.RawText, "Sirilee2026") {
		t.Fatalf("expected stranger chatter stripped from Prompt & RawText, got prompt=%q raw=%q", resp.Item.Prompt, resp.Item.RawText)
	}
}

// #229: When main tweet already contains "Prompt ⬇️\n<prompt>" or "👇\n\n<prompt>" and comments only
// contain casual author replies to strangers ("@AIwithkhan Thanks"), keep ONLY the clean main prompt.
func TestXClipMainInlinePromptNotDroppedForChatterReplies(t *testing.T) {
	// Stub FxTwitter so this unit test stays offline and deterministic.
	fxSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	defer fxSrv.Close()
	prevBase := fxTwitterAPIBase
	prevAllow := allowPrivateURLFetchForTest
	fxTwitterAPIBase = fxSrv.URL
	allowPrivateURLFetchForTest = true
	defer func() {
		fxTwitterAPIBase = prevBase
		allowPrivateURLFetchForTest = prevAllow
	}()

	srv, _ := setupTestServer(t, "")
	h := srv.Handler()

	cases := []struct {
		name         string
		author       string
		mainText     string
		replies      []string
		wantContains string
		wantAbsent   []string
	}{
		{
			name:   "English Prompt DownArrow with Thanks replies",
			author: "@RizwanAly07",
			mainText: "GPT images 2 on fire 🔥 \n\nPrompt ⬇️ \n> Ultra-detailed 3D souvenir fridge magnet in the exact shape of the map outline of [country], featuring a premium glossy ceramic and enamel finish with raised embossed edges trimmed in metallic gold.",
			replies: []string{
				"@AIwithkhan Thanks",
				"@ChillaiKalan__ Thanks man",
				"@ayzalnooor24521 Thanks",
			},
			wantContains: "Ultra-detailed 3D souvenir fridge magnet",
			wantAbsent:   []string{"GPT images 2 on fire", "@AIwithkhan", "Thanks man", "[主推文]"},
		},
		{
			name:   "Chinese Arrow Newline with 是的呢 reply",
			author: "@imeilin0520",
			mainText: "大明风华，岁华纪丽，/新雪祈福。\n\n希望您喜欢😘👇\n\n一幅极具中式古典美学、9:16竖向对角构图的古风摄影照片，展现冬日节日礼仪的庄重与典雅。一位20岁左右、容貌温婉典雅的古典女子位于画面左侧，身着明制红梅刺绣披风，柔和冬日自然光影。",
			replies:  []string{"@Alexvhyn 是的呢"},
			wantContains: "一幅极具中式古典美学、9:16竖向对角构图的古风摄影照片",
			wantAbsent:   []string{"希望您喜欢", "@Alexvhyn", "是的呢"},
		},
		{
			name:   "Chinese 提示词 header with multiple stranger replies",
			author: "@yyyole",
			mainText: "再次惊叹于GPT image2的审美！\n我太喜欢这个插画风格了！\n\n提示词：\n一张极简主义现代杂志风格插画，主体为[xxx]。画面以干净流畅的线条塑造形象，造型简洁但富有美感，柔和暖白底色与克制留白排版。",
			replies: []string{
				"@MrLarus GPT审美确实很6",
				"@dougtung 多谢关注~~",
				"@XiaoKooeye 很舒服对不对",
			},
			wantContains: "一张极简主义现代杂志风格插画，主体为[xxx]",
			wantAbsent:   []string{"再次惊叹于", "@MrLarus", "多谢关注", "[作者评论区补充]"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rr := doReq(t, h, srv.Token, http.MethodPost, "/api/inspirations/clip", map[string]any{
				"title":         tc.name,
				"imageDataUrl":  "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg==",
				"rawText":       tc.mainText,
				"prompt":        tc.mainText,
				"replyTexts":    tc.replies,
				"sourceUrl":     "https://x.com/" + strings.TrimPrefix(tc.author, "@") + "/status/9999999999999999901",
				"sourceAuthor":  tc.author,
				"sourceChannel": "x",
				"autoOrganize":  false,
			})
			if rr.Code != 200 {
				t.Fatalf("clip failed: %d %s", rr.Code, rr.Body.String())
			}
			var resp struct {
				OK   bool            `json:"ok"`
				Item inspirationItem `json:"item"`
			}
			if err := json.Unmarshal(rr.Body.Bytes(), &resp); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(resp.Item.Prompt, tc.wantContains) {
				t.Fatalf("expected prompt to contain %q, got %q", tc.wantContains, resp.Item.Prompt)
			}
			for _, bad := range tc.wantAbsent {
				if strings.Contains(resp.Item.Prompt, bad) {
					t.Fatalf("expected prompt NOT to contain %q, got %q", bad, resp.Item.Prompt)
				}
			}
		})
	}
}

// #229: When an X post has NO real image-generation prompt (only showcase text + chatter replies),
// Prompt MUST be stored as "" (empty), never forced with chatter or hype.
func TestXClipNoPromptReturnsEmptyPrompt(t *testing.T) {
	fxSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	defer fxSrv.Close()
	prevBase := fxTwitterAPIBase
	prevAllow := allowPrivateURLFetchForTest
	fxTwitterAPIBase = fxSrv.URL
	allowPrivateURLFetchForTest = true
	defer func() {
		fxTwitterAPIBase = prevBase
		allowPrivateURLFetchForTest = prevAllow
	}()

	srv, _ := setupTestServer(t, "")
	h := srv.Handler()

	rr := doReq(t, h, srv.Token, http.MethodPost, "/api/inspirations/clip", map[string]any{
		"title":         "Food ads showcase",
		"imageDataUrl":  "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg==",
		"rawText":       "This prompt controls the whole vibe for these food ads. Here's another variation 🔥",
		"prompt":        "This prompt controls the whole vibe for these food ads. Here's another variation 🔥",
		"replyTexts":    []string{"@azed_ai Thanks Amira ☺️", "@Gdgtify Haha mission accomplished then😂", "@rovvmut_ Glad you liked it bro"},
		"sourceUrl":     "https://x.com/Arminn_Ai/status/9999999999999999902",
		"sourceAuthor":  "@Arminn_Ai",
		"sourceChannel": "x",
		"autoOrganize":  false,
	})
	if rr.Code != 200 {
		t.Fatalf("clip failed: %d %s", rr.Code, rr.Body.String())
	}
	var resp struct {
		OK   bool            `json:"ok"`
		Item inspirationItem `json:"item"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Item.Prompt != "" {
		t.Fatalf("expected empty Prompt when post contains no real prompt, got: %q", resp.Item.Prompt)
	}
}
