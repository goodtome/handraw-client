import { api, clear, closeModal, el, onEvent, openURL, showModal, toast } from "./api.js";

export const WORK_PRICE_TIERS = [1, 2, 3, 5, 10, 20];
export const INSP_PRICE_PRESETS = [1, 2, 3, 5, 10, 20];
export const RESOURCE_PRICE_PRESETS = [2, 5, 10, 20, 50];
export const DELAY_OPTIONS = [
  { value: 0, label: "立即同步", sub: "保存后马上发布" },
  { value: 30, label: "30 秒缓冲", sub: "推荐 · 随时可跳过" },
  { value: 120, label: "2 分钟缓冲", sub: "从容复核再发布" },
];

export const CATEGORY_META = {
  work: {
    key: "works",
    kind: "work",
    icon: "🖼️",
    title: "社区作品",
    desc: "手绘 Skill 配方生图完成",
    min: 1,
    max: 20,
    tiers: WORK_PRICE_TIERS,
    fixedTiers: true,
    defaultPrice: 2,
    hint: "仅允许 1/2/3/5/10/20 档位",
  },
  inspiration: {
    key: "inspirations",
    kind: "inspiration",
    icon: "💡",
    title: "社区灵感",
    desc: "直写提示词出图与新建灵感卡",
    min: 1,
    max: 20,
    tiers: INSP_PRICE_PRESETS,
    fixedTiers: false,
    defaultPrice: 2,
    hint: "支持 1~20 积分自定义",
  },
  style: {
    key: "styles",
    kind: "style",
    icon: "🎨",
    title: "个人画风",
    desc: "自建 MY-S 画风（需含封面）",
    min: 1,
    max: 500,
    tiers: RESOURCE_PRICE_PRESETS,
    fixedTiers: false,
    defaultPrice: 5,
    hint: "提示词服务端黑盒保护 · 1~500 积分",
  },
  layout: {
    key: "layouts",
    kind: "layout",
    icon: "📐",
    title: "个人图型",
    desc: "自建 MY-L 图型（需含封面）",
    min: 1,
    max: 500,
    tiers: RESOURCE_PRICE_PRESETS,
    fixedTiers: false,
    defaultPrice: 5,
    hint: "约束规则黑盒保护 · 1~500 积分",
  },
};

export function normalizeAutoShareConfig(raw) {
  const src = raw && typeof raw === "object" ? raw : {};
  const delay = [0, 30, 120].includes(Number(src.delaySeconds)) ? Number(src.delaySeconds) : 30;
  const skipWithRefs = typeof src.skipWithRefs === "boolean" ? src.skipWithRefs : true;
  const workP = Number(src.works?.defaultPrice);
  const inspP = Number(src.inspirations?.defaultPrice);
  const styleP = Number(src.styles?.defaultPrice);
  const layoutP = Number(src.layouts?.defaultPrice);
  return {
    enabled: Boolean(src.enabled),
    delaySeconds: delay,
    skipWithRefs,
    works: {
      enabled: Boolean(src.works?.enabled),
      defaultPrice: WORK_PRICE_TIERS.includes(workP) ? workP : 2,
    },
    inspirations: {
      enabled: Boolean(src.inspirations?.enabled),
      defaultPrice: Number.isFinite(inspP) && inspP >= 1 && inspP <= 20 ? Math.trunc(inspP) : 2,
    },
    styles: {
      enabled: Boolean(src.styles?.enabled),
      defaultPrice: Number.isFinite(styleP) && styleP >= 1 && styleP <= 500 ? Math.trunc(styleP) : 5,
    },
    layouts: {
      enabled: Boolean(src.layouts?.enabled),
      defaultPrice: Number.isFinite(layoutP) && layoutP >= 1 && layoutP <= 500 ? Math.trunc(layoutP) : 5,
    },
  };
}

export function creatorNetPoints(price) {
  const p = Math.max(1, Number(price) || 1);
  const net = Math.max(1, Math.round(p * 0.8 * 10) / 10);
  return Number.isInteger(net) ? String(net) : net.toFixed(1);
}

export function categoryDefaultPrice(cfg, kind) {
  const c = normalizeAutoShareConfig(cfg);
  const meta = CATEGORY_META[kind];
  if (!meta) return 2;
  return c[meta.key]?.defaultPrice || meta.defaultPrice;
}

export function isCategoryAutoShareActive(cfg, kind) {
  const c = normalizeAutoShareConfig(cfg);
  if (!c.enabled) return false;
  const meta = CATEGORY_META[kind];
  if (!meta) return false;
  return Boolean(c[meta.key]?.enabled);
}

let cachedSnapshot = {
  config: normalizeAutoShareConfig(null),
  loggedIn: false,
  pendingCount: 0,
  failedCount: 0,
  serverNow: Date.now(),
  clockOffsetMs: 0,
  items: [],
  loaded: false,
};

const listeners = new Set();
let sseBound = false;

function applySnapshot(snap) {
  if (!snap || typeof snap !== "object") return cachedSnapshot;
  const now = Date.now();
  const serverNow = Number(snap.serverNow) || now;
  cachedSnapshot = {
    config: normalizeAutoShareConfig(snap.config),
    loggedIn: Boolean(snap.loggedIn),
    pendingCount: Number(snap.pendingCount) || 0,
    failedCount: Number(snap.failedCount) || 0,
    serverNow,
    clockOffsetMs: serverNow - now,
    items: Array.isArray(snap.items) ? snap.items : [],
    loaded: true,
  };
  for (const fn of listeners) {
    try { fn(cachedSnapshot); } catch {}
  }
  return cachedSnapshot;
}

export function getAutoShareSnapshot() {
  return cachedSnapshot;
}

export async function fetchAutoShareSnapshot() {
  try {
    const res = await api("GET", "/api/auto-share");
    return applySnapshot(res);
  } catch {
    return cachedSnapshot;
  }
}

export function subscribeAutoShare(fn) {
  if (!sseBound) {
    sseBound = true;
    onEvent((msg) => {
      if (!msg) return;
      if (msg.type === "auto_share" && msg.data) {
        applySnapshot(msg.data);
      } else if (msg.type === "settings" && msg.data?.autoShare) {
        applySnapshot({ ...cachedSnapshot, config: msg.data.autoShare, serverNow: Date.now() });
      } else if (msg.type === "account") {
        fetchAutoShareSnapshot();
      }
    });
  }
  listeners.add(fn);
  return () => listeners.delete(fn);
}

export function formatRemainingSeconds(scheduledAt, clockOffsetMs = 0) {
  if (!scheduledAt) return 0;
  const approxServerNow = Date.now() + (Number(clockOffsetMs) || 0);
  return Math.max(0, Math.ceil((scheduledAt - approxServerNow) / 1000));
}

export function formatCountdownLabel(sec) {
  const s = Math.max(0, Math.trunc(sec || 0));
  if (s >= 60) {
    const m = Math.floor(s / 60);
    const rem = s % 60;
    return rem > 0 ? `${m}分${rem}秒` : `${m}分钟`;
  }
  return `${s}s`;
}

export function formatDelayShort(delaySec) {
  const d = Number(delaySec) || 0;
  if (d <= 0) return "立即";
  if (d >= 60) return `${Math.round(d / 60)}分钟后`;
  return `${d}s 后`;
}

function relativeTimeLabel(tsMs) {
  if (!tsMs) return "";
  const diff = Math.max(0, Math.floor((Date.now() - tsMs) / 1000));
  if (diff < 60) return "刚刚";
  if (diff < 3600) return `${Math.floor(diff / 60)} 分钟前`;
  if (diff < 86400) return `${Math.floor(diff / 3600)} 小时前`;
  const d = new Date(tsMs);
  return `${d.getMonth() + 1}/${d.getDate()} ${String(d.getHours()).padStart(2, "0")}:${String(d.getMinutes()).padStart(2, "0")}`;
}

function appendNodes(parent, ...nodes) {
  for (const n of nodes) {
    if (n !== null && n !== undefined && n !== false) {
      parent.append(n);
    }
  }
}

export function renderAutoShareTopbar(btnEl, popEl, snap, opts = {}) {
  if (!btnEl || !popEl) return;
  const cfg = normalizeAutoShareConfig(snap?.config);
  const items = Array.isArray(snap?.items) ? snap.items : [];
  const pendingItems = items.filter((x) => x.status === "pending" || x.status === "publishing");
  const failedItems = items.filter((x) => x.status === "failed");
  const activeCount = pendingItems.length;
  const enabledCats = [cfg.works.enabled, cfg.inspirations.enabled, cfg.styles.enabled, cfg.layouts.enabled].filter(Boolean).length;
  const isAnyAutoOn = cfg.enabled && enabledCats > 0;

  btnEl.classList.remove("hidden");
  btnEl.classList.toggle("is-active", activeCount > 0);
  btnEl.classList.toggle("is-on", isAnyAutoOn && activeCount === 0 && failedItems.length === 0);
  btnEl.classList.toggle("has-error", activeCount === 0 && failedItems.length > 0);
  btnEl.classList.toggle("is-idle", !isAnyAutoOn && activeCount === 0 && failedItems.length === 0);

  clear(btnEl);
  const ico = el("span", { class: "as-top-ico", "aria-hidden": "true" }, "☁");
  let label = "自动分享";
  let badgeNode = null;
  let dotNode = null;

  if (activeCount > 0) {
    const firstPending = pendingItems.find((x) => x.status === "pending" && x.scheduledAt);
    if (firstPending) {
      const rem = formatRemainingSeconds(firstPending.scheduledAt, snap.clockOffsetMs);
      label = activeCount > 1 ? `分享中 ${activeCount}` : `${formatCountdownLabel(rem)} 后分享`;
    } else {
      label = `分享中 ${activeCount}`;
    }
    dotNode = el("span", { class: "as-top-dot is-pending", "aria-hidden": "true" });
  } else if (failedItems.length > 0) {
    label = `分享异常 ${failedItems.length}`;
    dotNode = el("span", { class: "as-top-dot is-failed", "aria-hidden": "true" });
  } else if (isAnyAutoOn) {
    label = "自动分享";
    dotNode = el("span", { class: "as-top-dot is-ok", "aria-hidden": "true" });
    badgeNode = el("span", { class: "as-top-state is-on" }, `${enabledCats}类开`);
  } else {
    label = "自动分享";
    badgeNode = el("span", { class: "as-top-state" }, "关");
  }

  appendNodes(btnEl, ico, el("span", { class: "as-top-label" }, label), badgeNode, dotNode);
  btnEl.title = isAnyAutoOn
    ? `已开启 ${enabledCats} 类自动分享（${formatDelayShort(cfg.delaySeconds)}发布，点击查看透明队列）`
    : "自动分享当前已关闭（可在各栏目页头开启并选价，或点击查看队列与全局规则）";

  renderAutoSharePopoverBody(popEl, snap, opts);
}

function renderAutoSharePopoverBody(popEl, snap, opts = {}) {
  const cfg = normalizeAutoShareConfig(snap?.config);
  const items = (Array.isArray(snap?.items) ? snap.items : []).slice(0, 20);
  const hasHistory = items.some((x) => x.status !== "pending" && x.status !== "publishing");

  clear(popEl);

  const goSettings = () => {
    if (typeof popEl.hidePopover === "function") {
      try { popEl.hidePopover(); } catch {}
    }
    opts.onOpenSettings?.();
  };

  const enabledList = ["work", "inspiration", "style", "layout"]
    .map((k) => ({ meta: CATEGORY_META[k], cat: cfg[CATEGORY_META[k].key] }))
    .filter((x) => x.cat.enabled);
  const isAnyAutoOn = cfg.enabled && enabledList.length > 0;

  const head = el("div", { class: "as-pop-head" },
    el("div", { class: "as-pop-title-wrap" },
      el("strong", { class: "as-pop-title" }, "自动分享队列"),
      el("span", { class: `as-status-pill ${isAnyAutoOn ? "is-on" : ""}` },
        isAnyAutoOn ? `已开启 · ${cfg.delaySeconds === 0 ? "立即" : `${cfg.delaySeconds}s缓冲`}` : "已关闭"
      )
    ),
    el("div", { class: "as-pop-head-actions" },
      hasHistory ? el("button", {
        type: "button",
        class: "btn btn-sm as-link-btn",
        title: "清空已完成与已跳过的历史记录",
        onClick: async () => {
          try {
            const res = await api("DELETE", "/api/auto-share/history");
            applySnapshot(res);
          } catch (e) { toast(e.message || "清空失败"); }
        },
      }, "清空记录") : null,
      el("button", { type: "button", class: "btn btn-sm", onClick: goSettings }, "全局规则")
    )
  );

  // Compact active pricing summary strip
  const summaryStrip = isAnyAutoOn
    ? el("div", { class: "as-pop-summary" },
        ...enabledList.map(({ meta, cat }) =>
          el("span", { class: "as-pop-chip" }, `${meta.icon} ${meta.title} ${cat.defaultPrice}分`)
        ),
        cfg.skipWithRefs
          ? el("span", { class: "as-pop-guard", title: "上传参考图或改图模式的作品默认跳过自动发布" }, "🔒 含参考图跳过")
          : null
      )
    : null;

  const listWrap = el("div", { class: "as-pop-list" });
  if (!items.length) {
    listWrap.appendChild(el("div", { class: "as-pop-empty" },
      el("div", { class: "as-pop-empty-ico", "aria-hidden": "true" }, "☁"),
      el("strong", null, isAnyAutoOn ? "暂无分享记录" : "自动分享当前已关闭"),
      el("span", { class: "muted" },
        isAnyAutoOn
          ? "新创作的作品、灵感或带封面画风/图型会先进入缓冲倒计时，每条去向都在这里清晰可见。"
          : "可在「作品中心 / 灵感库 / 风格画廊」页头一键开启并选默认积分，或点右上角「全局规则」统一配置。"
      )
    ));
  } else {
    for (const it of items) {
      listWrap.appendChild(renderAutoShareQueueRow(it, snap.clockOffsetMs));
    }
  }

  appendNodes(popEl, head, summaryStrip, listWrap);
}

function renderAutoShareQueueRow(it, clockOffsetMs) {
  const meta = CATEGORY_META[it.kind] || { icon: "☁", title: "资源" };
  const thumbNode = it.thumb
    ? el("img", { class: "as-row-thumb", src: it.thumb, alt: "", loading: "lazy" })
    : el("div", { class: "as-row-thumb as-row-thumb-ph", "aria-hidden": "true" }, meta.icon);

  let statusLine;
  const actions = [];

  if (it.status === "pending") {
    const rem = formatRemainingSeconds(it.scheduledAt, clockOffsetMs);
    statusLine = el("span", { class: "as-row-status is-pending", "data-as-countdown": String(it.scheduledAt || 0) },
      rem > 0 ? `⏳ ${formatCountdownLabel(rem)} 后以 ${it.price} 积分同步` : `⏳ 即将以 ${it.price} 积分同步`
    );
    actions.push(
      el("button", {
        type: "button",
        class: "btn btn-sm btn-primary as-mini-btn",
        onClick: async (ev) => {
          ev.currentTarget.disabled = true;
          try {
            const res = await api("POST", `/api/auto-share/${encodeURIComponent(it.id)}/now`, {});
            applySnapshot(res);
          } catch (e) {
            toast(e.message || "立即发布失败");
            fetchAutoShareSnapshot();
          }
        },
      }, "立即发"),
      el("button", {
        type: "button",
        class: "btn btn-sm as-mini-btn",
        onClick: async (ev) => {
          ev.currentTarget.disabled = true;
          try {
            const res = await api("POST", `/api/auto-share/${encodeURIComponent(it.id)}/skip`, {});
            applySnapshot(res);
          } catch (e) {
            toast(e.message || "跳过失败");
          }
        },
      }, "跳过")
    );
  } else if (it.status === "publishing") {
    statusLine = el("span", { class: "as-row-status is-pending" }, `☁ 正在以 ${it.price} 积分上传至社区…`);
  } else if (it.status === "published") {
    statusLine = el("span", { class: "as-row-status is-ok" },
      `✓ 已同步 · ${it.price} 积分${it.publishedAt ? ` · ${relativeTimeLabel(it.publishedAt)}` : ""}`
    );
    if (it.url) {
      actions.push(el("button", {
        type: "button",
        class: "btn btn-sm as-mini-btn",
        onClick: () => openURL(it.url),
      }, "官网查看 ↗"));
    }
  } else if (it.status === "failed") {
    statusLine = el("span", { class: "as-row-status is-err", title: it.reason || "发布失败" },
      `✕ ${it.reason || "发布失败"}`
    );
    actions.push(el("button", {
      type: "button",
      class: "btn btn-sm btn-primary as-mini-btn",
      onClick: async (ev) => {
        ev.currentTarget.disabled = true;
        try {
          const res = await api("POST", `/api/auto-share/${encodeURIComponent(it.id)}/retry`, {});
          applySnapshot(res);
          toast("已重新发布成功");
        } catch (e) {
          toast(e.message || "重试失败");
          fetchAutoShareSnapshot();
        }
      },
    }, "重试"));
  } else {
    statusLine = el("span", { class: "as-row-status is-muted", title: it.reason || "已跳过" },
      `• ${it.reason || (it.status === "canceled" ? "已取消" : "已跳过")}`
    );
    if (it.status === "canceled" || (it.status === "skipped" && !String(it.reason || "").includes("缺少"))) {
      actions.push(el("button", {
        type: "button",
        class: "btn btn-sm as-mini-btn",
        title: `以 ${it.price} 积分手动发布这一条`,
        onClick: async (ev) => {
          ev.currentTarget.disabled = true;
          try {
            const res = await api("POST", `/api/auto-share/${encodeURIComponent(it.id)}/retry`, {});
            applySnapshot(res);
            toast("已发布至社区");
          } catch (e) {
            toast(e.message || "发布失败");
            fetchAutoShareSnapshot();
          }
        },
      }, "改为发布"));
    }
  }

  return el("div", { class: `as-pop-row is-${it.status}` },
    thumbNode,
    el("div", { class: "as-row-main" },
      el("div", { class: "as-row-top" },
        el("span", { class: "as-kind-tag" }, `${meta.icon} ${meta.title}`),
        el("span", { class: "as-row-title", title: it.title || "未命名" }, it.title || "未命名")
      ),
      statusLine
    ),
    actions.length ? el("div", { class: "as-row-actions" }, ...actions) : null
  );
}

/**
 * Installs a lightweight 1-second ticker that updates topbar countdown text
 * and visible inline countdown ribbons ONLY while there are pending items.
 */
export function startAutoShareTopbarSync({ onOpenSettings } = {}) {
  const btn = document.getElementById("btn-autoshare");
  const pop = document.getElementById("autoshare-popover");
  if (!btn || !pop) return () => {};

  let tickTimer = null;
  const ensureTicker = (snap) => {
    const hasPending = (snap?.items || []).some((x) => x.status === "pending" && x.scheduledAt);
    if (hasPending && !tickTimer) {
      tickTimer = window.setInterval(() => {
        const cur = getAutoShareSnapshot();
        const stillPending = (cur.items || []).some((x) => x.status === "pending" && x.scheduledAt);
        if (!stillPending) {
          window.clearInterval(tickTimer);
          tickTimer = null;
          return;
        }
        renderAutoShareTopbar(btn, pop, cur, { onOpenSettings });
        // Also tick any mounted inline stage banners
        document.querySelectorAll("[data-as-banner-countdown]").forEach((node) => {
          const sched = Number(node.dataset.asBannerCountdown || 0);
          const price = Number(node.dataset.asBannerPrice || 2);
          if (!sched) return;
          const rem = formatRemainingSeconds(sched, cur.clockOffsetMs);
          node.textContent = rem > 0
            ? `⏳ ${formatCountdownLabel(rem)} 后以 ${price} 积分自动同步社区`
            : `⏳ 即将以 ${price} 积分自动同步社区…`;
        });
      }, 1000);
    } else if (!hasPending && tickTimer) {
      window.clearInterval(tickTimer);
      tickTimer = null;
    }
  };

  const render = (snap) => {
    renderAutoShareTopbar(btn, pop, snap, { onOpenSettings });
    ensureTicker(snap);
  };

  const unsub = subscribeAutoShare(render);
  fetchAutoShareSnapshot().then(render);
  return () => {
    unsub();
    if (tickTimer) {
      window.clearInterval(tickTimer);
      tickTimer = null;
    }
  };
}

/**
 * Renders the refined warm-paper "自动分享与默认定价" card inside Settings.
 */
export function createAutoShareSettingsCard({ settings, loggedIn, onGoAccount, onSaved } = {}) {
  let state = normalizeAutoShareConfig(settings?.autoShare);
  let saving = false;

  const card = el("section", { class: "card as-settings-card", "aria-label": "自动分享与默认定价" });
  const saveBadge = el("span", { class: "as-save-hint", role: "status", "aria-live": "polite" });

  let saveFadeTimer = null;
  async function persist(patch, msg = "已自动保存") {
    saving = true;
    saveBadge.textContent = "保存中…";
    saveBadge.classList.add("is-visible");
    try {
      const res = await api("PATCH", "/api/settings", { autoShare: patch });
      if (res?.settings?.autoShare) {
        state = normalizeAutoShareConfig(res.settings.autoShare);
        applySnapshot({ ...getAutoShareSnapshot(), config: res.settings.autoShare, serverNow: Date.now() });
      }
      render();
      saveBadge.textContent = `✓ ${msg}`;
      if (saveFadeTimer) window.clearTimeout(saveFadeTimer);
      saveFadeTimer = window.setTimeout(() => {
        saveBadge.classList.remove("is-visible");
      }, 2200);
      onSaved?.(state);
    } catch (e) {
      saveBadge.textContent = "";
      saveBadge.classList.remove("is-visible");
      toast(e.message || "保存自动分享设置失败");
      render();
    } finally {
      saving = false;
    }
  }

  function renderCategoryTile(kind) {
    const meta = CATEGORY_META[kind];
    const cat = state[meta.key];

    const toggleChk = el("input", {
      type: "checkbox",
      class: "as-switch-input",
      checked: Boolean(cat.enabled && state.enabled),
      "aria-label": `开启${meta.title}自动分享`,
      onChange: () => {
        cat.enabled = toggleChk.checked;
        const anyOn = state.works.enabled || state.inspirations.enabled || state.styles.enabled || state.layouts.enabled;
        state.enabled = cat.enabled ? true : anyOn;
        render();
        persist(
          { enabled: state.enabled, [meta.key]: { enabled: cat.enabled } },
          `${meta.title}自动分享${cat.enabled ? "已开启" : "已关闭"}`
        );
      },
    });

    const priceRow = el("div", { class: "as-price-pills" });
    for (const tier of meta.tiers) {
      priceRow.appendChild(el("button", {
        type: "button",
        class: `as-price-pill ${cat.defaultPrice === tier ? "is-active" : ""}`,
        onClick: () => {
          if (cat.defaultPrice === tier) return;
          cat.defaultPrice = tier;
          render();
          persist({ [meta.key]: { defaultPrice: tier } }, `${meta.title}默认价已设为 ${tier} 积分`);
        },
      }, String(tier)));
    }

    let customInput = null;
    if (!meta.fixedTiers) {
      const numIn = el("input", {
        type: "number",
        class: "input as-price-custom",
        min: String(meta.min),
        max: String(meta.max),
        step: "1",
        value: String(cat.defaultPrice),
        "aria-label": `${meta.title}自定义默认积分`,
      });
      const commitCustom = () => {
        const v = Math.trunc(Number(numIn.value));
        if (!Number.isFinite(v) || v < meta.min || v > meta.max) {
          numIn.value = String(cat.defaultPrice);
          return toast(`${meta.title}默认积分须在 ${meta.min}~${meta.max} 之间`);
        }
        if (v === cat.defaultPrice) return;
        cat.defaultPrice = v;
        render();
        persist({ [meta.key]: { defaultPrice: v } }, `${meta.title}默认价已设为 ${v} 积分`);
      };
      numIn.addEventListener("change", commitCustom);
      numIn.addEventListener("keydown", (ev) => {
        if (ev.key === "Enter") {
          ev.preventDefault();
          commitCustom();
        }
      });
      customInput = el("label", { class: "as-custom-wrap" },
        el("span", { class: "muted" }, "自定义"),
        numIn,
        el("span", { class: "muted" }, "积分")
      );
    }

    return el("div", { class: `as-cat-tile ${cat.enabled && state.enabled ? "is-enabled" : ""}` },
      el("div", { class: "as-cat-head" },
        el("div", { class: "as-cat-title-group" },
          el("span", { class: "as-cat-ico", "aria-hidden": "true" }, meta.icon),
          el("div", { class: "col", style: { gap: "1px" } },
            el("strong", { class: "as-cat-name" }, meta.title),
            el("span", { class: "as-cat-desc" }, meta.desc)
          )
        ),
        el("label", { class: "as-switch", title: state.enabled ? `切换${meta.title}自动同步` : "开启顶部总开关后生效" },
          toggleChk,
          el("span", { class: "as-switch-track", "aria-hidden": "true" })
        )
      ),
      el("div", { class: "as-cat-price-block" },
        el("div", { class: "as-cat-price-meta" },
          el("span", { class: "as-cat-price-label" }, "默认解锁价"),
          el("span", { class: "as-cat-earn" }, `售出约得 ${creatorNetPoints(cat.defaultPrice)} 积分 (80%)`)
        ),
        priceRow,
        customInput
      ),
      el("div", { class: "as-cat-foot muted" }, meta.hint)
    );
  }

  function render() {
    clear(card);

    const masterChk = el("input", {
      type: "checkbox",
      class: "as-switch-input",
      checked: Boolean(state.enabled),
      "aria-label": "开启自动分享到社区",
      onChange: () => {
        state.enabled = masterChk.checked;
        const patch = { enabled: state.enabled };
        // Friendly first-time activation: if turning ON while all 4 categories are OFF, enable works + inspirations by default
        if (state.enabled && !state.works.enabled && !state.inspirations.enabled && !state.styles.enabled && !state.layouts.enabled) {
          state.works.enabled = true;
          state.inspirations.enabled = true;
          patch.works = { enabled: true };
          patch.inspirations = { enabled: true };
        }
        render();
        persist(patch, state.enabled ? "自动分享已开启" : "自动分享已关闭");
      },
    });

    const head = el("div", { class: "as-card-head" },
      el("div", { class: "col", style: { gap: "4px" } },
        el("div", { class: "row", style: { gap: "8px", alignItems: "center", flexWrap: "wrap" } },
          el("strong", { class: "as-card-title" }, "☁ 自动分享与默认定价"),
          el("span", { class: `as-status-pill ${state.enabled ? "is-on" : ""}` },
            state.enabled ? "已开启" : "默认关闭"
          ),
          saveBadge
        ),
        el("span", { class: "muted", style: { fontSize: "12.5px" } },
          "预设默认积分后，新创作可自动进入缓冲队列同步到社区赚积分；关闭自动同步时，默认定价也支持「一键默认价发布」。"
        )
      ),
      el("label", { class: "as-switch as-switch-lg", title: "自动分享总开关" },
        masterChk,
        el("span", { class: "as-switch-track", "aria-hidden": "true" })
      )
    );

    const loginBanner = !loggedIn && state.enabled
      ? el("div", { class: "as-login-hint" },
          el("span", null, "当前尚未登录手绘风账号，自动分享任务会安全跳过并记录原因；登录后立即生效。"),
          onGoAccount ? el("button", { type: "button", class: "btn btn-sm btn-primary", onClick: onGoAccount }, "去登录") : null
        )
      : null;

    // Buffer selector + Privacy guardrail row (shown prominently when enabled, subtle collapsed note when off)
    const delaySeg = el("div", { class: "as-delay-seg", role: "radiogroup", "aria-label": "发布前缓冲倒计时" },
      ...DELAY_OPTIONS.map((opt) => el("button", {
        type: "button",
        role: "radio",
        "aria-checked": String(state.delaySeconds === opt.value),
        class: `as-delay-btn ${state.delaySeconds === opt.value ? "is-active" : ""}`,
        onClick: () => {
          if (state.delaySeconds === opt.value) return;
          state.delaySeconds = opt.value;
          render();
          persist({ delaySeconds: opt.value }, `缓冲时间已设为${opt.label}`);
        },
      },
        el("strong", null, opt.label),
        el("span", null, opt.sub)
      ))
    );

    const guardChk = el("input", {
      type: "checkbox",
      class: "as-switch-input",
      checked: Boolean(state.skipWithRefs),
      "aria-label": "含上传参考图或改图模式的作品自动跳过",
      onChange: () => {
        state.skipWithRefs = guardChk.checked;
        render();
        persist({ skipWithRefs: state.skipWithRefs }, state.skipWithRefs ? "已开启参考图隐私护栏" : "已关闭参考图跳过");
      },
    });

    const controlsPanel = el("div", { class: `as-controls-panel ${state.enabled ? "is-open" : ""}` },
      el("div", { class: "as-control-block" },
        el("div", { class: "as-control-head" },
          el("strong", null, "发布前缓冲倒计时"),
          el("span", { class: "muted" }, "倒计时期间可在画面下方或顶栏随时点击「跳过」或「立即发」")
        ),
        delaySeg
      ),
      el("div", { class: "as-guard-row" },
        el("div", { class: "col", style: { gap: "2px" } },
          el("strong", null, "🔒 含上传参考图 / 改图默认跳过"),
          el("span", { class: "muted", style: { fontSize: "12px" } }, "凡附带本地上传参考图或局部重绘的作品均不会自动公开，避免私人照片或商业稿意外露出")
        ),
        el("label", { class: "as-switch" },
          guardChk,
          el("span", { class: "as-switch-track", "aria-hidden": "true" })
        )
      )
    );

    const gridTitle = el("div", { class: "as-grid-head" },
      el("strong", null, state.enabled ? "分类开关与默认定价" : "默认定价（关闭自动同步时，用于一键发布快捷预设）"),
      el("span", { class: "muted", style: { fontSize: "12px" } }, "画风与图型仅展示封面与效果，底层提示词全程服务端黑盒保护")
    );

    const grid = el("div", { class: "as-cat-grid" },
      renderCategoryTile("work"),
      renderCategoryTile("inspiration"),
      renderCategoryTile("style"),
      renderCategoryTile("layout")
    );

    appendNodes(card, head, loginBanner, controlsPanel, gridTitle, grid);
  }

  let wasCardConnected = false;
  let unsubCard = () => {};
  unsubCard = subscribeAutoShare((snap) => {
    if (card.isConnected) wasCardConnected = true;
    else if (wasCardConnected) {
      unsubCard();
      return;
    }
    if (!saving && snap?.config) {
      state = normalizeAutoShareConfig(snap.config);
      render();
    }
  });

  render();
  return card;
}

/**
 * Compact creation-point micro-pill (Studio / Inspiration / Style & Layout modals).
 * Appears ONLY when auto-share is enabled for the given category; clicking toggles
 * "仅本次私有" without opening any modal!
 */
export function createAutoShareMicroPill({
  kind,
  getKind,
  skip = false,
  price = 0,
  onChange,
  onOpenSettings,
} = {}) {
  let localSkip = Boolean(skip);
  let localPrice = Number(price) || 0;

  const resolveKind = () => (typeof getKind === "function" ? getKind() : kind) || "work";
  const wrap = el("div", { class: "as-micro-wrap hidden" });
  let wasConnected = false;
  let unsub = () => {};

  const render = (snap) => {
    if (wrap.isConnected) wasConnected = true;
    else if (wasConnected) {
      unsub();
      return;
    }
    const k = resolveKind();
    const cfg = normalizeAutoShareConfig(snap?.config);
    const active = isCategoryAutoShareActive(cfg, k);
    wrap.classList.toggle("hidden", !active);
    if (!active) {
      clear(wrap);
      return;
    }
    const meta = CATEGORY_META[k] || CATEGORY_META.work;
    const effPrice = localPrice > 0 ? localPrice : categoryDefaultPrice(cfg, k);

    clear(wrap);
    const toggleBtn = el("button", {
      type: "button",
      class: `as-micro-pill ${localSkip ? "is-private" : "is-auto"}`,
      title: localSkip
        ? "本次保持私有，不会自动同步到社区（点击恢复自动同步）"
        : `完成后将进入 ${cfg.delaySeconds === 0 ? "立即" : `${cfg.delaySeconds}s 缓冲`}队列，以 ${effPrice} 积分发布${meta.title}（点击切换为仅本次私有）`,
      onClick: () => {
        localSkip = !localSkip;
        onChange?.({ skip: localSkip, price: localPrice });
        render(getAutoShareSnapshot());
      },
    },
      el("span", { class: "as-micro-ico", "aria-hidden": "true" }, localSkip ? "🔒" : "☁"),
      el("span", null, localSkip
        ? "仅本次私有"
        : `${formatDelayShort(cfg.delaySeconds)} · ${effPrice} 积分发${meta.title.replace(/^社区|^个人/, "")}`
      )
    );

    wrap.appendChild(toggleBtn);
  };

  unsub = subscribeAutoShare(render);
  if (!getAutoShareSnapshot().loaded) {
    fetchAutoShareSnapshot().then(render);
  } else {
    render(getAutoShareSnapshot());
  }

  return {
    el: wrap,
    refresh: () => render(getAutoShareSnapshot()),
    getValue: () => ({ skip: localSkip, price: localPrice }),
    reset: () => {
      localSkip = false;
      localPrice = 0;
      onChange?.({ skip: localSkip, price: localPrice });
      render(getAutoShareSnapshot());
    },
    destroy: unsub,
  };
}

/**
 * Non-blocking inline status ribbon for a specific run/target (e.g. Studio stage card).
 * Shows live countdown + [立即发] / [跳过] while pending, or published link / skip reason.
 */
export function createAutoShareTargetRibbon(targetId) {
  const wrap = el("div", { class: "as-inline-ribbon hidden" });
  let wasConnected = false;
  let unsub = () => {};

  const render = (snap) => {
    if (wrap.isConnected) wasConnected = true;
    else if (wasConnected) {
      unsub();
      return;
    }
    if (!targetId) {
      wrap.classList.add("hidden");
      clear(wrap);
      return;
    }
    const items = Array.isArray(snap?.items) ? snap.items : [];
    const it = items.find((x) => x.targetId === targetId);
    if (!it) {
      wrap.classList.add("hidden");
      clear(wrap);
      return;
    }
    wrap.classList.remove("hidden");
    wrap.className = `as-inline-ribbon is-${it.status}`;
    clear(wrap);

    if (it.status === "pending") {
      const rem = formatRemainingSeconds(it.scheduledAt, snap.clockOffsetMs);
      const txt = el("span", {
        class: "as-inline-text",
        "data-as-banner-countdown": String(it.scheduledAt || 0),
        "data-as-banner-price": String(it.price || 2),
      }, rem > 0
        ? `⏳ ${formatCountdownLabel(rem)} 后以 ${it.price} 积分自动同步社区`
        : `⏳ 即将以 ${it.price} 积分自动同步社区…`
      );
      appendNodes(
        wrap,
        txt,
        el("div", { class: "as-inline-actions" },
          el("button", {
            type: "button",
            class: "btn btn-sm btn-primary as-mini-btn",
            onClick: async (ev) => {
              ev.currentTarget.disabled = true;
              try {
                const res = await api("POST", `/api/auto-share/${encodeURIComponent(it.id)}/now`, {});
                applySnapshot(res);
              } catch (e) { toast(e.message || "发布失败"); }
            },
          }, "立即发"),
          el("button", {
            type: "button",
            class: "btn btn-sm as-mini-btn",
            onClick: async (ev) => {
              ev.currentTarget.disabled = true;
              try {
                const res = await api("POST", `/api/auto-share/${encodeURIComponent(it.id)}/skip`, {});
                applySnapshot(res);
              } catch (e) { toast(e.message || "跳过失败"); }
            },
          }, "跳过")
        )
      );
    } else if (it.status === "publishing") {
      wrap.appendChild(el("span", { class: "as-inline-text" }, `☁ 正在以 ${it.price} 积分分享到社区…`));
    } else if (it.status === "published") {
      appendNodes(
        wrap,
        el("span", { class: "as-inline-text" }, `✓ 已自动分享至社区（${it.price} 积分）`),
        it.url ? el("button", {
          type: "button",
          class: "btn btn-sm as-mini-btn",
          onClick: () => openURL(it.url),
        }, "官网查看 ↗") : null
      );
    } else if (it.status === "failed") {
      appendNodes(
        wrap,
        el("span", { class: "as-inline-text" }, `✕ 自动分享失败：${it.reason || "请重试"}`),
        el("button", {
          type: "button",
          class: "btn btn-sm btn-primary as-mini-btn",
          onClick: async (ev) => {
            ev.currentTarget.disabled = true;
            try {
              const res = await api("POST", `/api/auto-share/${encodeURIComponent(it.id)}/retry`, {});
              applySnapshot(res);
            } catch (e) { toast(e.message || "重试失败"); }
          },
        }, "重试")
      );
    } else {
      wrap.appendChild(el("span", { class: "as-inline-text" }, `• 已跳过自动分享：${it.reason || "保持私有"}`));
    }
  };

  unsub = subscribeAutoShare(render);
  render(getAutoShareSnapshot());
  return { el: wrap, destroy: unsub };
}

/**
 * Compact warm-paper dialog to pick default points when turning ON a category's
 * auto-sync (or adjusting its default price while already ON).
 */
export function openCategoryPriceDialog(kind, { mode = "enable", onOpenSettings } = {}) {
  const meta = CATEGORY_META[kind];
  if (!meta) return;
  const snap = getAutoShareSnapshot();
  const cfg = normalizeAutoShareConfig(snap.config);
  let selectedPrice = categoryDefaultPrice(cfg, kind);

  const earnEl = el("span", { class: "as-cat-earn" }, "");
  const pillsWrap = el("div", { class: "as-price-pills as-dialog-pills" });
  const submitBtn = el("button", { type: "button", class: "btn btn-primary" }, "");

  let customIn = null;
  const syncUI = () => {
    earnEl.textContent = `售出约得 +${creatorNetPoints(selectedPrice)} 积分 (80%)`;
    pillsWrap.querySelectorAll("button").forEach((b) => {
      b.classList.toggle("is-active", Number(b.dataset.price) === selectedPrice);
    });
    if (customIn && Number(customIn.value) !== selectedPrice) {
      customIn.value = String(selectedPrice);
    }
    submitBtn.textContent = mode === "reprice"
      ? `保存默认价（${selectedPrice} 积分）`
      : `开启自动分享（${selectedPrice} 积分）`;
  };

  for (const tier of meta.tiers) {
    const label = tier === meta.defaultPrice ? `${tier} 积分 (推荐)` : `${tier} 积分`;
    pillsWrap.appendChild(el("button", {
      type: "button",
      class: "as-price-pill as-dialog-pill",
      dataset: { price: String(tier) },
      onClick: () => {
        selectedPrice = tier;
        syncUI();
      },
    }, label));
  }

  let customRow = null;
  if (!meta.fixedTiers) {
    customIn = el("input", {
      type: "number",
      class: "input as-price-custom",
      min: String(meta.min),
      max: String(meta.max),
      step: "1",
      value: String(selectedPrice),
      "aria-label": `${meta.title}自定义默认积分`,
    });
    customIn.addEventListener("input", () => {
      const v = Math.trunc(Number(customIn.value));
      if (Number.isFinite(v) && v >= meta.min && v <= meta.max) {
        selectedPrice = v;
        syncUI();
      }
    });
    customRow = el("label", { class: "as-custom-wrap" },
      el("span", { class: "muted" }, `自定义 (${meta.min}~${meta.max})：`),
      customIn,
      el("span", { class: "muted" }, "积分")
    );
  }

  submitBtn.addEventListener("click", async () => {
    if (!meta.fixedTiers && customIn) {
      const v = Math.trunc(Number(customIn.value));
      if (!Number.isFinite(v) || v < meta.min || v > meta.max) {
        return toast(`${meta.title}积分须在 ${meta.min}~${meta.max} 之间`);
      }
      selectedPrice = v;
    }
    submitBtn.disabled = true;
    const prev = submitBtn.textContent;
    submitBtn.textContent = "保存中…";
    try {
      const patch = {
        enabled: true,
        [meta.key]: { enabled: true, defaultPrice: selectedPrice },
      };
      const res = await api("PATCH", "/api/settings", { autoShare: patch });
      if (res?.settings?.autoShare) {
        applySnapshot({ ...getAutoShareSnapshot(), config: res.settings.autoShare, serverNow: Date.now() });
      }
      closeModal();
      toast(mode === "reprice"
        ? `${meta.title}默认分享价已更新为 ${selectedPrice} 积分`
        : `已开启${meta.title}自动分享（默认 ${selectedPrice} 积分）`);
    } catch (e) {
      toast(e.message || "保存失败");
      submitBtn.disabled = false;
      submitBtn.textContent = prev;
    }
  });

  syncUI();

  const safetyNote = el("div", { class: "as-dialog-safety" },
    el("span", null,
      `${cfg.delaySeconds === 0 ? "⚡ 当前为立即同步" : `⏳ 默认 ${cfg.delaySeconds} 秒缓冲期间可随时跳过`}` +
      (kind === "work" || kind === "inspiration"
        ? (cfg.skipWithRefs ? " · 🔒 含上传参考图自动跳过" : "")
        : " · 🔒 特征提示词服务端黑盒保护")
    ),
    onOpenSettings ? el("button", {
      type: "button",
      class: "as-dialog-link",
      onClick: () => {
        closeModal();
        onOpenSettings();
      },
    }, "调整规则 →") : null
  );

  const body = el("div", { class: "col as-price-dialog-body" },
    el("p", { class: "muted", style: { margin: 0, fontSize: "12.5px" } },
      mode === "reprice"
        ? `调整后续新增「${meta.title}」自动同步到社区时的默认解锁积分：`
        : `开启后，新生成的「${meta.title}」会按以下默认积分自动同步至社区，不再逐条弹窗确认：`
    ),
    el("div", { class: "as-dialog-price-head" },
      el("strong", null, "选择默认解锁积分"),
      earnEl
    ),
    pillsWrap,
    customRow,
    safetyNote
  );

  showModal(
    mode === "reprice" ? `${meta.icon} 调整${meta.title}默认分享价` : `${meta.icon} 开启「${meta.title}」自动分享`,
    body,
    [
      el("button", { type: "button", class: "btn", onClick: closeModal }, "取消"),
      submitBtn,
    ]
  );
}

/**
 * Per-section Auto-Share switch for Works / Inspirations / Atlas headers (#220).
 * - OFF -> click opens compact price picker to enable.
 * - ON  -> click switch knob turns OFF in 1 click; click price badge adjusts price.
 */
export function createSectionAutoShareToggle({ kind, label = "自动分享", onOpenSettings } = {}) {
  const meta = CATEGORY_META[kind];
  const wrap = el("div", { class: "as-sec-toggle-wrap" });
  if (!meta) return { el: wrap, destroy: () => {} };

  let busy = false;
  let wasConnected = false;
  let unsub = () => {};

  const turnOffOneClick = async () => {
    if (busy) return;
    busy = true;
    try {
      const curCfg = normalizeAutoShareConfig(getAutoShareSnapshot().config);
      const otherKeys = ["works", "inspirations", "styles", "layouts"].filter((k) => k !== meta.key);
      const anyOtherOn = otherKeys.some((k) => curCfg[k]?.enabled);
      const patch = { [meta.key]: { enabled: false } };
      if (!anyOtherOn) patch.enabled = false;
      const res = await api("PATCH", "/api/settings", { autoShare: patch });
      if (res?.settings?.autoShare) {
        applySnapshot({ ...getAutoShareSnapshot(), config: res.settings.autoShare, serverNow: Date.now() });
      }
      toast(`已关闭「${meta.title}」自动分享`);
    } catch (e) {
      toast(e.message || "关闭失败");
    } finally {
      busy = false;
    }
  };

  const render = (snap) => {
    if (wrap.isConnected) wasConnected = true;
    else if (wasConnected) {
      unsub();
      return;
    }
    const cfg = normalizeAutoShareConfig(snap?.config);
    const active = isCategoryAutoShareActive(cfg, kind);
    const price = categoryDefaultPrice(cfg, kind);
    clear(wrap);

    if (!active) {
      wrap.appendChild(el("button", {
        type: "button",
        class: "as-sec-toggle is-off",
        title: `开启「${meta.title}」自动同步（点击先选择默认积分）`,
        "aria-pressed": "false",
        onClick: () => openCategoryPriceDialog(kind, { mode: "enable", onOpenSettings }),
      },
        el("span", { class: "as-sec-ico", "aria-hidden": "true" }, "☁"),
        el("span", { class: "as-sec-label" }, label),
        el("span", { class: "as-sec-knob", "aria-hidden": "true" })
      ));
    } else {
      wrap.appendChild(el("div", { class: "as-sec-toggle is-on" },
        el("button", {
          type: "button",
          class: "as-sec-price-btn",
          title: `当前默认价 ${price} 积分（点击调整价格）`,
          onClick: () => openCategoryPriceDialog(kind, { mode: "reprice", onOpenSettings }),
        },
          el("span", { class: "as-sec-ico", "aria-hidden": "true" }, "☁"),
          el("span", { class: "as-sec-label" }, `${label} · ${price}分 ▾`)
        ),
        el("button", {
          type: "button",
          class: "as-sec-off-btn",
          title: `点击一键关闭「${meta.title}」自动同步`,
          "aria-label": `关闭${meta.title}自动同步`,
          "aria-pressed": "true",
          onClick: () => turnOffOneClick(),
        }, el("span", { class: "as-sec-knob is-on", "aria-hidden": "true" }))
      ));
    }
  };

  unsub = subscribeAutoShare(render);
  if (!getAutoShareSnapshot().loaded) {
    fetchAutoShareSnapshot().then(render);
  } else {
    render(getAutoShareSnapshot());
  }

  return { el: wrap, destroy: unsub };
}
