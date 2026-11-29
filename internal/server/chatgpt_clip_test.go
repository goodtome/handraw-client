package server

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"os"
	"testing"
)

// #221: ChatGPT clipper batch imports send sourceChannel="chatgpt" (or auto-detected
// from chatgpt.com sourceUrl), optional custom folder, tags, and in-page lossless
// imageDataUrl. Verify storage, folder registration, and web_clip/chatgpt filters.
func TestInspirationClipChatGPTSourceAndFolder(t *testing.T) {
	pngBytes := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0, 0, 0, 1, 0, 0, 0, 1, 8, 2, 0, 0, 0}
	dataURL := "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngBytes)

	srv, _ := setupTestServer(t, "")
	h := srv.Handler()

	// 1. Explicit chatgpt channel + custom folder + imageDataUrl
	rr1 := doReq(t, h, srv.Token, http.MethodPost, "/api/inspirations/clip", map[string]any{
		"title":         "手绘信息图灵感 #1",
		"imageDataUrl":  dataURL,
		"imageUrl":      "https://chatgpt.com/backend-api/estuary/content?id=file_001",
		"prompt":        "Warm paper sketchnote diagram of AI workflow, vermilion highlights",
		"rawText":       "Warm paper sketchnote diagram of AI workflow, vermilion highlights",
		"sourceUrl":     "https://chatgpt.com/c/demo-conv-1",
		"sourceChannel": "chatgpt",
		"tags":          []string{"ChatGPT", "信息图"},
		"folder":        "ChatGPT 精选",
		"autoOrganize":  false,
	})
	if rr1.Code != 200 {
		t.Fatalf("clip chatgpt item failed: %d %s", rr1.Code, rr1.Body.String())
	}
	var res1 struct {
		OK   bool            `json:"ok"`
		Item inspirationItem `json:"item"`
	}
	if err := json.Unmarshal(rr1.Body.Bytes(), &res1); err != nil {
		t.Fatal(err)
	}
	if !res1.OK || res1.Item.Source != "chatgpt" || res1.Item.Folder != "ChatGPT 精选" {
		t.Fatalf("unexpected clip item: %+v", res1.Item)
	}
	if res1.Item.ImagePath == "" {
		t.Fatalf("expected imageDataUrl to be persisted locally")
	}
	if _, err := os.Stat(res1.Item.ImagePath); err != nil {
		t.Fatalf("persisted image file missing: %v", err)
	}

	// 2. Auto-detect chatgpt source when sourceChannel is omitted
	rr2 := doReq(t, h, srv.Token, http.MethodPost, "/api/inspirations/clip", map[string]any{
		"title":        "纯提示词模板",
		"prompt":       "Isometric cutaway illustration of a cozy studio desk, ink outlines",
		"sourceUrl":    "https://chat.openai.com/c/demo-conv-2",
		"autoOrganize": false,
	})
	if rr2.Code != 200 {
		t.Fatalf("clip prompt-only chatgpt item failed: %d %s", rr2.Code, rr2.Body.String())
	}
	var res2 struct {
		OK   bool            `json:"ok"`
		Item inspirationItem `json:"item"`
	}
	if err := json.Unmarshal(rr2.Body.Bytes(), &res2); err != nil {
		t.Fatal(err)
	}
	if !res2.OK || res2.Item.Source != "chatgpt" {
		t.Fatalf("expected auto-detected source=chatgpt, got %+v", res2.Item)
	}

	// 3. Verify web_clip filter and custom folder list include ChatGPT items
	rrList := doReq(t, h, srv.Token, http.MethodGet, "/api/inspirations?source=web_clip", nil)
	if rrList.Code != 200 {
		t.Fatalf("list web_clip failed: %d %s", rrList.Code, rrList.Body.String())
	}
	var listResp struct {
		Items       []inspirationItem `json:"items"`
		Folders     []string          `json:"folders"`
		FolderItems []struct {
			Name  string `json:"name"`
			Count int    `json:"count"`
		} `json:"folderItems"`
	}
	if err := json.Unmarshal(rrList.Body.Bytes(), &listResp); err != nil {
		t.Fatal(err)
	}
	if len(listResp.Items) != 2 {
		t.Fatalf("expected 2 chatgpt items under source=web_clip, got %d", len(listResp.Items))
	}
	foundFolder := false
	for _, f := range listResp.FolderItems {
		if f.Name == "ChatGPT 精选" && f.Count == 1 {
			foundFolder = true
		}
	}
	if !foundFolder {
		t.Fatalf("expected saved folder 'ChatGPT 精选' with count=1, got folderItems=%+v folders=%+v", listResp.FolderItems, listResp.Folders)
	}
}
