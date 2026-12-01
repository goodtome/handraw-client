package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/yang0/handraw-client/internal/secrets"
)

type rankingVectors struct {
	Plan  json.RawMessage `json:"plan"`
	Cases []struct {
		Seed  string   `json:"seed"`
		Order []string `json:"order"`
	} `json:"cases"`
	Hashes map[string]uint32 `json:"hashes"`
}

func loadRankingVectors(t *testing.T) rankingVectors {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "ranking_plan_vectors.json"))
	if err != nil {
		t.Fatal(err)
	}
	var v rankingVectors
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	return v
}

// #247: the Go arrangement must equal the website's Python/JS one byte for byte.
func TestArrangeRankingPlanMatchesWebsiteVectors(t *testing.T) {
	v := loadRankingVectors(t)
	for text, want := range v.Hashes {
		if got := planHash(text); got != want {
			t.Fatalf("planHash(%q) = %d, want %d", text, got, want)
		}
	}
	var p rankingPlan
	if err := json.Unmarshal(v.Plan, &p); err != nil {
		t.Fatal(err)
	}
	for _, c := range v.Cases {
		if got := arrangeRankingPlan(p, c.Seed); !reflect.DeepEqual(got, c.Order) {
			t.Fatalf("seed %q:\n got  %v\n want %v", c.Seed, got, c.Order)
		}
	}
}

func TestRankingProxyArrangesPerSignedInUser(t *testing.T) {
	v := loadRankingVectors(t)
	public := v.Cases[0].Order
	fakeSite := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path != "/api/v1/resources/ranking" {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "kind": "style", "day": "2026-11-30",
			"order": public, "plan": v.Plan})
	}))
	defer fakeSite.Close()
	srv, cancel := setupTestServer(t, fakeSite.URL)
	defer cancel()
	h := srv.Handler()

	get := func() (order []string, hasPlan bool) {
		rr := doReq(t, h, srv.Token, http.MethodGet, "/api/resources/ranking?kind=style", nil)
		var body map[string]json.RawMessage
		if err := json.Unmarshal(rr.Body.Bytes(), &body); err != nil {
			t.Fatalf("%v %s", err, rr.Body.String())
		}
		_ = json.Unmarshal(body["order"], &order)
		_, hasPlan = body["plan"]
		return
	}
	// Signed out: the public order.
	if order, hasPlan := get(); !reflect.DeepEqual(order, public) || hasPlan {
		t.Fatalf("signed-out order must be public and plan not forwarded: plan=%v", hasPlan)
	}
	// Signed in: the website's order for this username, stable across refreshes.
	_ = secrets.Set(secrets.SiteToken, "tok_rank")
	t.Cleanup(func() { _ = secrets.Delete(secrets.SiteToken) })
	_ = srv.DB.SetKV("account_user", map[string]any{"username": "XiaoWang"})
	want := v.Cases[1].Order // seed 2026-11-30|style|xiaowang
	if !strings.HasSuffix(v.Cases[1].Seed, "|xiaowang") {
		t.Fatal("fixture order changed")
	}
	first, _ := get()
	second, _ := get()
	if !reflect.DeepEqual(first, want) || !reflect.DeepEqual(second, want) {
		t.Fatalf("signed-in order must equal the website's per-user order and stay stable")
	}
}
