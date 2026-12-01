package server

import (
	"encoding/json"
	"sort"
	"strconv"
	"strings"
)

// rankingPlan is the website's frozen daily ranking plan (handraw-web#651,
// handraw-client#247). arrangeRankingPlan is an exact mirror of
// backend/resource_plan.py `arrange` and shared.js `arrangeRankingPlan`: the
// same plan and seed give the same order on the website and in the client.
type rankingPlan struct {
	Day          string        `json:"day"`
	Head         int           `json:"head"`
	Every        int           `json:"every"`
	ExploreCount int           `json:"exploreCount"`
	Bands        [][][2]string `json:"bands"`
	Explore      []string      `json:"explore"`
	Fresh        []string      `json:"fresh"`
}

func planHash(parts ...string) uint32 {
	h := uint32(0x811c9dc5)
	for _, b := range []byte(strings.Join(parts, "|")) {
		h ^= uint32(b)
		h *= 0x01000193
	}
	// MurmurHash3 fmix32 finalizer (same as the website's resource_plan.fmix32).
	h ^= h >> 16
	h *= 0x85ebca6b
	h ^= h >> 13
	h *= 0xc2b2ae35
	h ^= h >> 16
	return h
}

func planInterleave(band [][2]string, seed string, bandIndex int) []string {
	type subGroup struct {
		key   uint32
		sub   string
		codes []string
	}
	idx := map[string]int{}
	var groups []*subGroup
	for _, pair := range band {
		code, sub := pair[0], pair[1]
		i, ok := idx[sub]
		if !ok {
			i = len(groups)
			idx[sub] = i
			groups = append(groups, &subGroup{sub: sub})
		}
		groups[i].codes = append(groups[i].codes, code)
	}
	bi := strconv.Itoa(bandIndex)
	for _, g := range groups {
		sub := g.sub
		sort.SliceStable(g.codes, func(a, b int) bool {
			ha, hb := planHash(seed, "i", sub, g.codes[a]), planHash(seed, "i", sub, g.codes[b])
			if ha != hb {
				return ha < hb
			}
			return g.codes[a] < g.codes[b]
		})
		g.key = planHash(seed, "s", bi, sub)
	}
	sort.SliceStable(groups, func(a, b int) bool {
		if groups[a].key != groups[b].key {
			return groups[a].key < groups[b].key
		}
		return groups[a].sub < groups[b].sub
	})
	var out []string
	for {
		progressed := false
		for _, g := range groups {
			if len(g.codes) > 0 {
				out = append(out, g.codes[0])
				g.codes = g.codes[1:]
				progressed = true
			}
		}
		if !progressed {
			return out
		}
	}
}

func arrangeRankingPlan(p rankingPlan, seed string) []string {
	head := p.Head
	if head <= 0 {
		head = 6
	}
	every := p.Every
	if every <= 0 {
		every = 5
	}
	if every < 2 {
		every = 2
	}
	pool := append([]string(nil), p.Explore...)
	sort.SliceStable(pool, func(a, b int) bool {
		ha, hb := planHash(seed, "x", pool[a]), planHash(seed, "x", pool[b])
		if ha != hb {
			return ha < hb
		}
		return pool[a] < pool[b]
	})
	want := p.ExploreCount
	if len(p.Fresh) > want {
		want = len(p.Fresh)
	}
	picked := append(append([]string(nil), p.Fresh...), pool...)
	if len(picked) > want {
		picked = picked[:want]
	}
	pickedSet := map[string]bool{}
	for _, c := range picked {
		pickedSet[c] = true
	}
	var main []string
	for bi, band := range p.Bands {
		rest := make([][2]string, 0, len(band))
		for _, pair := range band {
			if !pickedSet[pair[0]] {
				rest = append(rest, pair)
			}
		}
		main = append(main, planInterleave(rest, seed, bi)...)
	}
	out := make([]string, 0, len(main)+len(picked))
	mi, ei := 0, 0
	for mi < len(main) || ei < len(picked) {
		pos := len(out)
		slot := pos >= head && (pos-head)%every == every-1
		if ei < len(picked) && (slot || mi >= len(main)) {
			out = append(out, picked[ei])
			ei++
		} else {
			out = append(out, main[mi])
			mi++
		}
	}
	return out
}

// viewerRankingOrder re-arranges the shared plan for the signed-in user
// (seed day|kind|username, same as the website). Falls back to the public order.
func (s *Server) viewerRankingOrder(rk resourceRanking) []string {
	if len(rk.Plan) == 0 || s.Site == nil || !s.Site.LoggedIn() || s.DB == nil {
		return rk.Order
	}
	var user map[string]any
	_ = s.DB.GetKV("account_user", &user)
	name, _ := user["username"].(string)
	name = strings.ToLower(strings.TrimSpace(name))
	if name == "" {
		return rk.Order
	}
	var p rankingPlan
	if json.Unmarshal(rk.Plan, &p) != nil || len(p.Bands) == 0 || p.Day == "" {
		return rk.Order
	}
	order := arrangeRankingPlan(p, p.Day+"|"+rk.Kind+"|"+name)
	if len(order) == 0 {
		return rk.Order
	}
	return order
}
