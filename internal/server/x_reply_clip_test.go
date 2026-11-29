package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// #222: Verify that X clips with teaser main tweets + author reply prompts
// (a) upgrade truncated Note Tweet replies via replyUrls -> FxTwitter, and
// (b) store the clean reply prompt in `prompt` while keeping both in `rawText`.
func TestInspirationClipXReplyExpansionAndCleanPrompt(t *testing.T) {
	fullReply := "Prompt:\nCreate a 9:16 editorial poster on warm ivory paper with oversized vermilion typography, fine ink lines, balanced negative space, and crisp museum print grain."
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
		"replyTexts":    []string{truncatedReply},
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
	if resp.Item.Prompt != fullReply {
		t.Fatalf("expected clean expanded reply in Prompt:\nwant: %q\ngot:  %q", fullReply, resp.Item.Prompt)
	}
	if !strings.Contains(resp.Item.RawText, "[主推文]") || !strings.Contains(resp.Item.RawText, "[作者评论区补充]") || !strings.Contains(resp.Item.RawText, fullReply) {
		t.Fatalf("expected full merged context in RawText, got: %q", resp.Item.RawText)
	}
}
