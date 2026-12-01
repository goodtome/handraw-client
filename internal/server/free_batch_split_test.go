package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/yang0/handraw-client/internal/secrets"
)

// #248: a free batch larger than the website's free concurrency cap must not be
// sent as one quote, because reserve_quote rejects all of its free lines at once.
func TestSiteFreeBatchOverCapQuotesFirstGroupOnly(t *testing.T) {
	cases := []struct {
		name      string
		capField  string // raw JSON fragment for freeMaxConcurrent, "" = field absent
		wantGroup int    // items sharing the reserved quote; 6 = whole batch
	}{
		{"cap from quote", `,"freeMaxConcurrent":4`, 4},
		{"older site falls back to 5", ``, 5},
		{"no cap (paid)", `,"freeMaxConcurrent":0`, 6},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var mu sync.Mutex
			var quoteSizes []int
			mockSite := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch r.URL.Path {
				case "/api/studio/quote":
					var body struct {
						Items []map[string]any `json:"items"`
					}
					_ = json.NewDecoder(r.Body).Decode(&body)
					n := len(body.Items)
					mu.Lock()
					quoteSizes = append(quoteSizes, n)
					mu.Unlock()
					_, _ = fmt.Fprintf(w, `{"ok":true,"quoteId":"q_%d","count":%d,"freeCount":%d,"totalCents":0,"balanceCents":0,"affordable":true%s}`, n, n, n, tc.capField)
				case "/api/studio/generate":
					w.WriteHeader(http.StatusServiceUnavailable)
					_, _ = w.Write([]byte(`{"error":"test: not generating"}`))
				default:
					http.NotFound(w, r)
				}
			}))
			defer mockSite.Close()

			srv, _ := setupTestServer(t, mockSite.URL)
			t.Setenv("HANDRAW_SECRETS", "memory")
			_ = secrets.Set(secrets.SiteToken, "hwt_test_free_split")
			t.Cleanup(func() { _ = secrets.Delete(secrets.SiteToken) })

			items := make([]map[string]any, 6)
			for i := range items {
				items[i] = map[string]any{"theme": fmt.Sprintf("第%d张", i+1), "style": "FA-001", "ratio": "3:4", "mode": "pure-image"}
			}
			rr := doReq(t, srv.Handler(), srv.Token, "POST", "/api/generate", map[string]any{
				"mode": "series", "title": "小红书笔记", "modelRef": "site:gpt-image-2.5", "confirmed": true,
				"items": items,
			})
			if rr.Code != 200 {
				t.Fatalf("generate: %d %s", rr.Code, rr.Body.String())
			}
			var out struct {
				Images []struct {
					Meta json.RawMessage `json:"meta"`
				} `json:"images"`
			}
			if err := json.Unmarshal(rr.Body.Bytes(), &out); err != nil || len(out.Images) != 6 {
				t.Fatalf("expected 6 images, err=%v body=%s", err, rr.Body.String())
			}
			wantQuote := fmt.Sprintf("q_%d", tc.wantGroup)
			for i, im := range out.Images {
				var spec struct {
					QuoteID    string `json:"quoteId"`
					QuoteIndex int    `json:"quoteIndex"`
				}
				_ = json.Unmarshal(im.Meta, &spec)
				if i < tc.wantGroup {
					if spec.QuoteID != wantQuote || spec.QuoteIndex != i {
						t.Fatalf("image %d: want quote %s/%d, got %s/%d", i, wantQuote, i, spec.QuoteID, spec.QuoteIndex)
					}
				} else if spec.QuoteID != "" {
					t.Fatalf("image %d beyond the free cap must be quoted when it runs, got quote %q", i, spec.QuoteID)
				}
			}
			mu.Lock()
			defer mu.Unlock()
			if quoteSizes[0] != 6 {
				t.Fatalf("first quote must price the whole batch, got sizes %v", quoteSizes)
			}
			if tc.wantGroup < 6 && (len(quoteSizes) < 2 || quoteSizes[1] != tc.wantGroup) {
				t.Fatalf("expected a second quote for the first %d items, got sizes %v", tc.wantGroup, quoteSizes)
			}
		})
	}
}
