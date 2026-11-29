package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/yang0/handraw-client/internal/jobs"
	"github.com/yang0/handraw-client/internal/settings"
	"github.com/yang0/handraw-client/internal/site"
	"github.com/yang0/handraw-client/internal/store"
)

const (
	autoShareQueueKey = "auto_share_queue_v1"
	autoShareMaxItems = 30
)

// AutoShareItem tracks one asset's opt-in automatic sharing lifecycle (#220).
type AutoShareItem struct {
	ID          string `json:"id"`
	Kind        string `json:"kind"`                 // work | inspiration | style | layout
	TargetID    string `json:"targetId"`             // runID, inspID, or docID
	TargetType  string `json:"targetType,omitempty"` // "run" when a direct-prompt run is queued as inspiration
	Title       string `json:"title"`
	Thumb       string `json:"thumb,omitempty"`
	Price       int    `json:"price"`
	Status      string `json:"status"` // pending | publishing | published | skipped | canceled | failed
	Reason      string `json:"reason,omitempty"`
	URL         string `json:"url,omitempty"`
	CreatedAt   int64  `json:"createdAt"`
	ScheduledAt int64  `json:"scheduledAt,omitempty"`
	PublishedAt int64  `json:"publishedAt,omitempty"`
}

// AutoShareSnapshot is returned by GET /api/auto-share and broadcast over SSE.
type AutoShareSnapshot struct {
	Config       settings.AutoShareConfig `json:"config"`
	LoggedIn     bool                     `json:"loggedIn"`
	PendingCount int                      `json:"pendingCount"`
	FailedCount  int                      `json:"failedCount"`
	ServerNow    int64                    `json:"serverNow"`
	Items        []AutoShareItem          `json:"items"`
}

type autoShareManager struct {
	mu     sync.Mutex
	loaded bool
	closed bool
	items  []AutoShareItem
	timers map[string]*time.Timer
}

func (s *Server) ensureAutoShare() *autoShareManager {
	if s.autoShare == nil {
		s.autoShare = &autoShareManager{timers: map[string]*time.Timer{}}
	}
	m := s.autoShare
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.loaded {
		return m
	}
	m.loaded = true
	if m.timers == nil {
		m.timers = map[string]*time.Timer{}
	}
	if s.DB != nil {
		var saved []AutoShareItem
		if err := s.DB.GetKV(autoShareQueueKey, &saved); err == nil && len(saved) > 0 {
			dirty := false
			for i := range saved {
				switch saved[i].Status {
				case "pending":
					saved[i].Status = "canceled"
					saved[i].Reason = "客户端已重启，已取消上次未完成的倒计时"
					saved[i].ScheduledAt = 0
					dirty = true
				case "publishing":
					saved[i].Status = "failed"
					saved[i].Reason = "上次退出时同步中断，可点击重试"
					saved[i].ScheduledAt = 0
					dirty = true
				}
			}
			if len(saved) > autoShareMaxItems {
				saved = saved[:autoShareMaxItems]
				dirty = true
			}
			m.items = saved
			if dirty {
				_ = s.DB.SetKV(autoShareQueueKey, m.items)
			}
		}
	}
	return m
}

// StopAutoShare cancels all pending countdown timers during server shutdown.
func (s *Server) StopAutoShare() {
	if s.autoShare == nil {
		return
	}
	m := s.autoShare
	m.mu.Lock()
	m.closed = true
	for id, t := range m.timers {
		t.Stop()
		delete(m.timers, id)
	}
	m.mu.Unlock()
}

func (s *Server) autoSharePersistLocked(m *autoShareManager) {
	if len(m.items) > autoShareMaxItems {
		m.items = m.items[:autoShareMaxItems]
	}
	if s.DB != nil {
		_ = s.DB.SetKV(autoShareQueueKey, m.items)
	}
}

func (s *Server) autoShareSnapshotLocked(m *autoShareManager) AutoShareSnapshot {
	cfg := settings.NormalizeAutoShare(settings.Get().AutoShare)
	out := make([]AutoShareItem, len(m.items))
	copy(out, m.items)
	pendingCnt := 0
	failedCnt := 0
	for _, it := range out {
		if it.Status == "pending" || it.Status == "publishing" {
			pendingCnt++
		} else if it.Status == "failed" {
			failedCnt++
		}
	}
	loggedIn := s.Site != nil && s.Site.LoggedIn()
	return AutoShareSnapshot{
		Config:       cfg,
		LoggedIn:     loggedIn,
		PendingCount: pendingCnt,
		FailedCount:  failedCnt,
		ServerNow:    time.Now().UnixMilli(),
		Items:        out,
	}
}

// EmitAutoShareSnapshot pushes the current auto-share config and activity list over SSE.
func (s *Server) EmitAutoShareSnapshot() {
	m := s.ensureAutoShare()
	m.mu.Lock()
	snap := s.autoShareSnapshotLocked(m)
	m.mu.Unlock()
	s.Emit("auto_share", snap)
}

func (s *Server) autoShareList(w http.ResponseWriter, r *http.Request) (any, error) {
	m := s.ensureAutoShare()
	m.mu.Lock()
	snap := s.autoShareSnapshotLocked(m)
	m.mu.Unlock()
	return snap, nil
}

func (s *Server) autoShareSkip(w http.ResponseWriter, r *http.Request) (any, error) {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		return nil, bad("缺少队列记录 ID")
	}
	m := s.ensureAutoShare()
	m.mu.Lock()
	idx := -1
	for i := range m.items {
		if m.items[i].ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		m.mu.Unlock()
		return nil, bad("找不到该自动分享记录")
	}
	if m.items[idx].Status != "pending" {
		snap := s.autoShareSnapshotLocked(m)
		m.mu.Unlock()
		return snap, nil
	}
	if t, ok := m.timers[id]; ok {
		t.Stop()
		delete(m.timers, id)
	}
	m.items[idx].Status = "canceled"
	m.items[idx].Reason = "已手动跳过"
	m.items[idx].ScheduledAt = 0
	s.autoSharePersistLocked(m)
	snap := s.autoShareSnapshotLocked(m)
	m.mu.Unlock()
	s.Emit("auto_share", snap)
	return snap, nil
}

func (s *Server) autoSharePublishNow(w http.ResponseWriter, r *http.Request) (any, error) {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		return nil, bad("缺少队列记录 ID")
	}
	var body struct {
		Price int `json:"price"`
	}
	_ = decode(r, &body)
	if body.Price > 0 {
		m := s.ensureAutoShare()
		m.mu.Lock()
		for i := range m.items {
			if m.items[i].ID == id && m.items[i].Status == "pending" {
				if err := validateAutoShareItemPrice(m.items[i].Kind, body.Price); err != nil {
					m.mu.Unlock()
					return nil, bad(err.Error())
				}
				m.items[i].Price = body.Price
				s.autoSharePersistLocked(m)
				break
			}
		}
		m.mu.Unlock()
	}
	if err := s.executeAutoShareItem(r.Context(), id, true); err != nil {
		return nil, err
	}
	m := s.ensureAutoShare()
	m.mu.Lock()
	snap := s.autoShareSnapshotLocked(m)
	m.mu.Unlock()
	return snap, nil
}

func (s *Server) autoShareRetry(w http.ResponseWriter, r *http.Request) (any, error) {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		return nil, bad("缺少队列记录 ID")
	}
	var body struct {
		Price int `json:"price"`
	}
	_ = decode(r, &body)
	m := s.ensureAutoShare()
	m.mu.Lock()
	idx := -1
	for i := range m.items {
		if m.items[i].ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		m.mu.Unlock()
		return nil, bad("找不到该自动分享记录")
	}
	if body.Price > 0 {
		if err := validateAutoShareItemPrice(m.items[idx].Kind, body.Price); err != nil {
			m.mu.Unlock()
			return nil, bad(err.Error())
		}
		m.items[idx].Price = body.Price
	}
	if m.items[idx].Status == "failed" || m.items[idx].Status == "canceled" || m.items[idx].Status == "skipped" {
		m.items[idx].Status = "pending"
		m.items[idx].Reason = ""
		m.items[idx].ScheduledAt = 0
		s.autoSharePersistLocked(m)
	}
	m.mu.Unlock()
	if err := s.executeAutoShareItem(r.Context(), id, true); err != nil {
		return nil, err
	}
	m.mu.Lock()
	snap := s.autoShareSnapshotLocked(m)
	m.mu.Unlock()
	return snap, nil
}

func (s *Server) autoShareClearHistory(w http.ResponseWriter, r *http.Request) (any, error) {
	m := s.ensureAutoShare()
	m.mu.Lock()
	kept := make([]AutoShareItem, 0, len(m.items))
	for _, it := range m.items {
		if it.Status == "pending" || it.Status == "publishing" {
			kept = append(kept, it)
		}
	}
	m.items = kept
	s.autoSharePersistLocked(m)
	snap := s.autoShareSnapshotLocked(m)
	m.mu.Unlock()
	s.Emit("auto_share", snap)
	return snap, nil
}

func validateAutoShareItemPrice(kind string, price int) error {
	switch kind {
	case "work":
		if !settings.ValidWorkPrice(price) {
			return errors.New("社区作品积分须为 1 / 2 / 3 / 5 / 10 / 20 之一")
		}
	case "inspiration":
		if price < 1 || price > 20 {
			return errors.New("社区灵感积分须在 1~20 之间")
		}
	case "style", "layout":
		if price < 1 || price > 500 {
			return errors.New("画风与图型积分须在 1~500 之间")
		}
	}
	return nil
}

func localThumbURL(path string) string {
	p := strings.TrimSpace(path)
	if p == "" {
		return ""
	}
	if strings.HasPrefix(p, "http://") || strings.HasPrefix(p, "https://") || strings.HasPrefix(p, "/files/") {
		return p
	}
	return "/files/local?path=" + url.QueryEscape(p)
}

func (s *Server) recordAutoShareSkipped(item AutoShareItem, reason string) {
	m := s.ensureAutoShare()
	now := time.Now().UnixMilli()
	item.ID = jobs.NewID("as")
	item.Status = "skipped"
	item.Reason = reason
	item.CreatedAt = now
	item.ScheduledAt = 0

	m.mu.Lock()
	// Avoid duplicating an identical skipped/pending record for the same target.
	for i := range m.items {
		if m.items[i].Kind == item.Kind && m.items[i].TargetID == item.TargetID &&
			(m.items[i].Status == "pending" || m.items[i].Status == "publishing" || m.items[i].Status == "published") {
			m.mu.Unlock()
			return
		}
	}
	m.items = append([]AutoShareItem{item}, m.items...)
	s.autoSharePersistLocked(m)
	snap := s.autoShareSnapshotLocked(m)
	m.mu.Unlock()
	s.Emit("auto_share", snap)
}

func (s *Server) enqueueAutoShare(item AutoShareItem, delaySec int) string {
	m := s.ensureAutoShare()
	now := time.Now()
	nowMs := now.UnixMilli()
	item.ID = jobs.NewID("as")
	item.Status = "pending"
	item.Reason = ""
	item.CreatedAt = nowMs
	if delaySec < 0 {
		delaySec = 0
	}
	if delaySec > 0 {
		item.ScheduledAt = now.Add(time.Duration(delaySec) * time.Second).UnixMilli()
	} else {
		item.ScheduledAt = nowMs
	}

	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return ""
	}
	// Replace any existing pending timer for the same (kind, targetId) instead of duplicating.
	for i := range m.items {
		if m.items[i].Kind == item.Kind && m.items[i].TargetID == item.TargetID {
			if m.items[i].Status == "published" || m.items[i].Status == "publishing" {
				m.mu.Unlock()
				return ""
			}
			if m.items[i].Status == "pending" {
				if oldT, ok := m.timers[m.items[i].ID]; ok {
					oldT.Stop()
					delete(m.timers, m.items[i].ID)
				}
				m.items = append(m.items[:i], m.items[i+1:]...)
				break
			}
		}
	}
	m.items = append([]AutoShareItem{item}, m.items...)
	s.autoSharePersistLocked(m)

	id := item.ID
	if delaySec == 0 {
		go func(itemID string) {
			ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
			defer cancel()
			_ = s.executeAutoShareItem(ctx, itemID, false)
		}(id)
	} else {
		m.timers[id] = time.AfterFunc(time.Duration(delaySec)*time.Second, func() {
			ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
			defer cancel()
			_ = s.executeAutoShareItem(ctx, id, false)
		})
	}
	snap := s.autoShareSnapshotLocked(m)
	m.mu.Unlock()
	s.Emit("auto_share", snap)
	return id
}

func (s *Server) executeAutoShareItem(ctx context.Context, id string, returnErr bool) error {
	m := s.ensureAutoShare()
	m.mu.Lock()
	idx := -1
	for i := range m.items {
		if m.items[i].ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		m.mu.Unlock()
		if returnErr {
			return bad("找不到该自动分享记录")
		}
		return nil
	}
	if m.items[idx].Status != "pending" {
		m.mu.Unlock()
		return nil
	}
	if t, ok := m.timers[id]; ok {
		t.Stop()
		delete(m.timers, id)
	}
	m.items[idx].Status = "publishing"
	m.items[idx].ScheduledAt = 0
	item := m.items[idx]
	s.autoSharePersistLocked(m)
	snapStart := s.autoShareSnapshotLocked(m)
	m.mu.Unlock()
	s.Emit("auto_share", snapStart)

	pubURL, skippedReason, err := s.publishAutoShareTarget(ctx, item)

	m.mu.Lock()
	for i := range m.items {
		if m.items[i].ID != id {
			continue
		}
		if err != nil {
			m.items[i].Status = "failed"
			m.items[i].Reason = compactAutoShareError(err)
		} else if skippedReason != "" {
			m.items[i].Status = "skipped"
			m.items[i].Reason = skippedReason
		} else {
			m.items[i].Status = "published"
			m.items[i].Reason = ""
			m.items[i].URL = pubURL
			m.items[i].PublishedAt = time.Now().UnixMilli()
		}
		break
	}
	s.autoSharePersistLocked(m)
	snapDone := s.autoShareSnapshotLocked(m)
	m.mu.Unlock()
	s.Emit("auto_share", snapDone)

	if returnErr {
		return err
	}
	return nil
}

func compactAutoShareError(err error) string {
	if err == nil {
		return ""
	}
	if errors.Is(err, site.ErrNotLoggedIn) {
		return "未登录手绘风账号"
	}
	var ae *site.APIError
	if errors.As(err, &ae) && ae.Code == "price_above_level_cap" {
		return "默认积分超出当前创作者等级上限，可在设置中调低默认定价后重试"
	}
	msg := strings.TrimSpace(err.Error())
	if len([]rune(msg)) > 120 {
		msg = string([]rune(msg)[:120]) + "…"
	}
	return msg
}

func (s *Server) publishAutoShareTarget(ctx context.Context, item AutoShareItem) (pubURL string, skippedReason string, err error) {
	if s.Site == nil || !s.Site.LoggedIn() {
		return "", "未登录手绘风账号", nil
	}
	switch item.Kind {
	case "work":
		res, pErr := s.publishWorkInternal(ctx, item.TargetID, workPublishOptions{
			Price: item.Price,
		})
		if pErr != nil {
			return "", "", pErr
		}
		u, _ := res["url"].(string)
		return u, "", nil

	case "inspiration":
		inspID := item.TargetID
		if item.TargetType == "run" {
			var prepSkip string
			inspID, prepSkip, err = s.ensureInspirationForDirectRun(item.TargetID)
			if err != nil {
				return "", "", err
			}
			if prepSkip != "" {
				return "", prepSkip, nil
			}
		}
		res, pErr := s.publishInspirationInternal(ctx, inspID, inspirationPublishOptions{
			Price: item.Price,
		})
		if pErr != nil {
			return "", "", pErr
		}
		u, _ := res["fullUrl"].(string)
		if u == "" {
			u, _ = res["url"].(string)
		}
		return u, "", nil

	case "style", "layout":
		res, pErr := s.publishMineInternal(ctx, item.Kind, item.TargetID, minePublishOptions{
			Price: item.Price,
		})
		if pErr != nil {
			return "", "", pErr
		}
		base, _ := res["siteBase"].(string)
		base = strings.TrimRight(firstStr(base, s.Site.Base()), "/")
		if raw, ok := res["published"].(json.RawMessage); ok && len(raw) > 2 {
			var p struct {
				URL  string `json:"url"`
				Code string `json:"code"`
			}
			if json.Unmarshal(raw, &p) == nil {
				if strings.HasPrefix(p.URL, "http://") || strings.HasPrefix(p.URL, "https://") {
					return p.URL, "", nil
				}
				if p.URL != "" {
					return base + p.URL, "", nil
				}
				if p.Code != "" {
					seg := "styles"
					if item.Kind == "layout" {
						seg = "layouts"
					}
					return fmt.Sprintf("%s/%s/%s", base, seg, url.PathEscape(p.Code)), "", nil
				}
			}
		}
		return base, "", nil
	default:
		return "", "", bad("未知自动分享类型：" + item.Kind)
	}
}

func (s *Server) ensureInspirationForDirectRun(runID string) (string, string, error) {
	run, err := s.DB.GetRun(runID)
	if err != nil {
		return "", "", err
	}
	if run.PublishedInspirationID != "" {
		return "", "已发布至灵感广场", nil
	}
	if run.PublishedWorkID != "" {
		return "", "已发布为社区作品", nil
	}
	// Reuse existing local inspiration linked to this run if present.
	if docs, err := s.DB.ListDocs("inspiration", false); err == nil {
		for _, d := range docs {
			var it inspirationData
			if json.Unmarshal(d.Data, &it) == nil && it.RunID == runID {
				return d.ID, "", nil
			}
		}
	}
	var firstDone *store.Image
	for i := range run.Images {
		if run.Images[i].Status == "done" && strings.TrimSpace(run.Images[i].Path) != "" {
			firstDone = &run.Images[i]
			break
		}
	}
	if firstDone == nil {
		return "", "没有已完成的图片", nil
	}
	promptTxt := strings.TrimSpace(firstStr(firstDone.Prompt, run.PromptZh, run.PromptEn, run.OriginalRequest))
	if promptTxt == "" {
		return "", "缺少提示词，无法分享到灵感库", nil
	}
	normalizeRunDisplayTitle(&run)
	id := jobs.NewID("insp")
	data := inspirationData{
		Title:     firstStr(strings.TrimSpace(run.Title), "我的创作灵感"),
		ImagePath: firstDone.Path,
		Prompt:    promptTxt,
		Source:    "local",
		RunID:     run.ID,
		Recipe:    map[string]any{},
		RefSpecs:  extractRunRefMeta(run),
	}
	item, err := s.saveInspiration(id, data)
	if err != nil {
		return "", "", err
	}
	s.Emit("inspirations", map[string]any{"updated": true, "id": item.ID})
	return item.ID, "", nil
}

// runAutoShareMeta extracts optional per-run override flags stored in run.Meta.
func runAutoShareMeta(run store.Run) (skip bool, price int) {
	if len(run.Meta) == 0 {
		return false, 0
	}
	var m struct {
		AutoShareSkip  bool `json:"autoShareSkip"`
		AutoSharePrice int  `json:"autoSharePrice"`
	}
	if json.Unmarshal(run.Meta, &m) == nil {
		return m.AutoShareSkip, m.AutoSharePrice
	}
	return false, 0
}

// runHasUploadedRefs reports whether a run used user-supplied reference images,
// edit mode, or a mask (which triggers the privacy guardrail when skipWithRefs is on).
func runHasUploadedRefs(run store.Run) bool {
	if strings.EqualFold(strings.TrimSpace(run.Mode), "edit") {
		return true
	}
	if len(extractRunRefMeta(run)) > 0 {
		return true
	}
	for _, im := range run.Images {
		if len(im.Meta) == 0 {
			continue
		}
		var spec jobs.Spec
		if json.Unmarshal(im.Meta, &spec) == nil && strings.TrimSpace(spec.Mask) != "" {
			return true
		}
	}
	return false
}

// MaybeScheduleRunAutoShare inspects a finished generation run and either
// enqueues it for buffered auto-publishing or records a transparent skip reason (#220).
func (s *Server) MaybeScheduleRunAutoShare(runID string) {
	if s.DB == nil || strings.TrimSpace(runID) == "" {
		return
	}
	cfg := settings.NormalizeAutoShare(settings.Get().AutoShare)
	if !cfg.Enabled {
		return
	}
	run, err := s.DB.GetRun(runID)
	if err != nil {
		return
	}
	if run.PublishedWorkID != "" || run.PublishedInspirationID != "" {
		return
	}
	var firstDone *store.Image
	for i := range run.Images {
		if run.Images[i].Status == "done" && strings.TrimSpace(run.Images[i].Path) != "" {
			firstDone = &run.Images[i]
			break
		}
	}
	if firstDone == nil {
		return
	}

	isDirect := isDirectPromptRun(run, s.resolveRunRecipe(run, nil))
	kind := "work"
	targetType := ""
	cat := cfg.Works
	if isDirect {
		kind = "inspiration"
		targetType = "run"
		cat = cfg.Inspirations
	}
	if !cat.Enabled {
		return
	}

	skipOverride, priceOverride := runAutoShareMeta(run)
	price := cat.DefaultPrice
	if priceOverride > 0 && validateAutoShareItemPrice(kind, priceOverride) == nil {
		price = priceOverride
	}

	normalizeRunDisplayTitle(&run)
	title := firstStr(strings.TrimSpace(run.Title), strings.TrimSpace(run.OriginalRequest), "未命名创作")
	thumb := localThumbURL(firstStr(firstDone.Thumb, firstDone.Path))
	item := AutoShareItem{
		Kind:       kind,
		TargetID:   run.ID,
		TargetType: targetType,
		Title:      title,
		Thumb:      thumb,
		Price:      price,
	}

	if skipOverride {
		s.recordAutoShareSkipped(item, "已设为仅本次私有")
		return
	}
	if cfg.SkipWithRefs && runHasUploadedRefs(run) {
		reason := "含上传参考图，已按隐私护栏自动跳过"
		if strings.EqualFold(strings.TrimSpace(run.Mode), "edit") {
			reason = "改图模式作品，已按隐私护栏自动跳过"
		}
		s.recordAutoShareSkipped(item, reason)
		return
	}
	if s.Site == nil || !s.Site.LoggedIn() {
		s.recordAutoShareSkipped(item, "未登录手绘风账号")
		return
	}
	if isDirect && strings.TrimSpace(firstStr(firstDone.Prompt, run.PromptZh, run.PromptEn, run.OriginalRequest)) == "" {
		s.recordAutoShareSkipped(item, "缺少提示词，无法分享到灵感库")
		return
	}

	s.enqueueAutoShare(item, cfg.DelaySeconds)
}

// MaybeScheduleInspirationAutoShare evaluates a newly saved local inspiration card (#220).
func (s *Server) MaybeScheduleInspirationAutoShare(insp inspirationItem, skipOverride bool, priceOverride int) {
	if s.DB == nil || strings.TrimSpace(insp.ID) == "" {
		return
	}
	cfg := settings.NormalizeAutoShare(settings.Get().AutoShare)
	if !cfg.Enabled || !cfg.Inspirations.Enabled {
		return
	}
	if insp.PublishedID != "" {
		return
	}
	// Never re-share bookmarked community works or inspirations copied from community feeds.
	if strings.TrimSpace(insp.WorkID) != "" || strings.EqualFold(strings.TrimSpace(insp.Source), "community") {
		return
	}
	if insp.RunID != "" {
		if linkedRun, err := s.DB.GetRun(insp.RunID); err == nil {
			if !isDirectPromptRun(linkedRun, s.resolveRunRecipe(linkedRun, nil)) || linkedRun.PublishedWorkID != "" || linkedRun.PublishedInspirationID != "" {
				return
			}
		}
	}

	price := cfg.Inspirations.DefaultPrice
	if priceOverride >= 1 && priceOverride <= 20 {
		price = priceOverride
	}
	thumb := localThumbURL(firstStr(insp.ImagePath, insp.ImageURL))
	item := AutoShareItem{
		Kind:     "inspiration",
		TargetID: insp.ID,
		Title:    firstStr(strings.TrimSpace(insp.Title), "新建灵感"),
		Thumb:    thumb,
		Price:    price,
	}

	if skipOverride {
		s.recordAutoShareSkipped(item, "已设为仅本次私有")
		return
	}
	if cfg.SkipWithRefs && len(insp.RefSpecs) > 0 {
		s.recordAutoShareSkipped(item, "含上传参考图，已按隐私护栏自动跳过")
		return
	}
	if s.Site == nil || !s.Site.LoggedIn() {
		s.recordAutoShareSkipped(item, "未登录手绘风账号")
		return
	}
	hasPrompt := strings.TrimSpace(firstStr(insp.Prompt, insp.PromptZh, insp.RawText)) != ""
	hasImage := strings.TrimSpace(firstStr(insp.ImagePath, insp.ImageURL)) != ""
	if !hasPrompt || !hasImage {
		s.recordAutoShareSkipped(item, "缺少图片或提示词，补充后可手动发布")
		return
	}

	s.enqueueAutoShare(item, cfg.DelaySeconds)
}

// MaybeScheduleMineAutoShare evaluates a newly saved personal style or layout (#220).
func (s *Server) MaybeScheduleMineAutoShare(kind, docID, title, coverPath string, skipOverride bool, priceOverride int) {
	if s.DB == nil || strings.TrimSpace(docID) == "" {
		return
	}
	kind = normMineKind(kind)
	if kind != "style" && kind != "layout" {
		return
	}
	cfg := settings.NormalizeAutoShare(settings.Get().AutoShare)
	if !cfg.Enabled {
		return
	}
	cat := cfg.Styles
	if kind == "layout" {
		cat = cfg.Layouts
	}
	if !cat.Enabled {
		return
	}
	if s.publishedState(docID) != nil {
		return
	}

	price := cat.DefaultPrice
	if priceOverride >= 1 && priceOverride <= 500 {
		price = priceOverride
	}
	item := AutoShareItem{
		Kind:     kind,
		TargetID: docID,
		Title:    firstStr(strings.TrimSpace(title), "未命名资源"),
		Thumb:    localThumbURL(coverPath),
		Price:    price,
	}

	if skipOverride {
		s.recordAutoShareSkipped(item, "已设为仅本次私有")
		return
	}
	if s.Site == nil || !s.Site.LoggedIn() {
		s.recordAutoShareSkipped(item, "未登录手绘风账号")
		return
	}
	if strings.TrimSpace(coverPath) == "" {
		s.recordAutoShareSkipped(item, "尚未设置封面图，补充封面后可自动分享")
		return
	}

	s.enqueueAutoShare(item, cfg.DelaySeconds)
}
