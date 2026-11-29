(() => {
  if (window.__HANDRAW_CHATGPT_CLIPPER_INIT__) return;
  window.__HANDRAW_CHATGPT_CLIPPER_INIT__ = true;

  const TURN_MARK = "data-handraw-cgpt-bound";
  const HOST_ID = "handraw-cgpt-root";
  const MAX_DATAURL_BYTES = 10 * 1024 * 1024;

  const GENERIC_ALT_RE = /^(generated\s*(image|by\s*dall[·.\-\s]?e)?|dall[·.\-\s]?e\s*image|uploaded\s*image|image|picture|photo|已生成的?图像|已创建图像|生成的?图片|图片|图像|上传的图片)$/i;
  const AVATAR_ALT_RE = /^(user|chatgpt|assistant|avatar|profile|icon|logo|用户|头像)$/i;
  const SHORT_FOLLOWUP_RE = /^(画出来|画吧|开始画|生成|生成吧|出图|再来一张|再画一张|换一张|重画|重新生成|继续|好的|可以|行|按这个画|就按这个|生成图\d*|画图\d*|ok|okay|yes|go|go ahead|draw it|generate|generate it|create it|try again|regenerate|more|next|continue)[!！。.,，?？\s]*$/i;
  const CHATTER_ONLY_RE = /^(好的|没问题|当然|已经为你生成|已为你生成|这是为你生成的|图像已生成|图片已生成|here('?s| is)|i('ve| have) created|sure|done|created the image)[，,。.!！:\s\w\u4e00-\u9fa5]{0,40}$/i;
  const PROMPT_HINT_RE = /(prompt|提示词|咒语|画风|构图|画面|色调|配色|光影|材质|风格|插画|信息图|海报|镜头|景深|手绘|watercolor|illustration|sketchnote|infographic|cinematic|lighting|composition|aspect ratio|--ar\b)/i;

  function normalizeFileId(raw) {
    const s = String(raw || "").trim();
    if (!s) return "";
    const stripped = s.replace(/^(?:sediment|file-service):\/\//i, "").trim();
    if (!stripped) return "";
    // Raw 36-char UUID (e.g. oaiusercontent.com/files/<uuid>/raw) -> canonical sediment file_<32hex>
    const uuidMatch = stripped.match(/^([0-9a-f]{8})-([0-9a-f]{4})-([0-9a-f]{4})-([0-9a-f]{4})-([0-9a-f]{12})$/i);
    if (uuidMatch) {
      return "file_" + (uuidMatch[1] + uuidMatch[2] + uuidMatch[3] + uuidMatch[4] + uuidMatch[5]).toLowerCase();
    }
    // Sediment file_<32hex> (with or without hyphens) -> lowercase canonical file_<32hex>
    const fileUuid = stripped.match(/^file_([0-9a-f]{8})-?([0-9a-f]{4})-?([0-9a-f]{4})-?([0-9a-f]{4})-?([0-9a-f]{12})$/i);
    if (fileUuid) {
      return "file_" + (fileUuid[1] + fileUuid[2] + fileUuid[3] + fileUuid[4] + fileUuid[5]).toLowerCase();
    }
    // DALL-E blob filename img-XXXX.png -> img-XXXX
    const imgMatch = stripped.match(/^(img-[a-zA-Z0-9_-]{6,})(?:\.[a-z0-9]+)?$/i);
    if (imgMatch) {
      return imgMatch[1];
    }
    return stripped;
  }

  function fileIdToUuid(fid) {
    const m = String(fid || "").match(/^file_([0-9a-f]{8})([0-9a-f]{4})([0-9a-f]{4})([0-9a-f]{4})([0-9a-f]{12})$/i);
    if (!m) return "";
    return `${m[1]}-${m[2]}-${m[3]}-${m[4]}-${m[5]}`.toLowerCase();
  }

  function extractFileIdFromUrl(rawUrl) {
    const s = String(rawUrl || "").trim();
    if (!s) return "";
    // Support sediment://file_... or file-service://file-...
    const ptr = s.match(/^(?:sediment|file-service):\/\/([a-zA-Z0-9_-]+)/i);
    if (ptr) return normalizeFileId(ptr[1]);
    try {
      const u = new URL(s, location.href);
      const qid = u.searchParams.get("id") || u.searchParams.get("file_id") || "";
      if (qid) return normalizeFileId(qid);
      const pm = u.pathname.match(/\/(file[_-][a-zA-Z0-9_-]+)/i);
      if (pm) return normalizeFileId(pm[1]);
      // OpenAI Sediment CDN URLs: https://sdmntpr*.oaiusercontent.com/files/<uuid>/raw?...
      const um = u.pathname.match(/\/([0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12})(?:\/|$)/i);
      if (um) return normalizeFileId(um[1]);
      // DALL-E Azure blob URLs: .../img-XXXX.png?...
      const im = u.pathname.match(/\/(img-[a-zA-Z0-9_-]{6,})(?:\.[a-z0-9]+)?(?:\/|$)/i);
      if (im) return normalizeFileId(im[1]);
    } catch {}
    return "";
  }

  function canonicalImageKey(rawUrl) {
    const s = String(rawUrl || "").trim();
    if (!s) return "";
    if (s.startsWith("data:image/")) {
      return "data:" + s.slice(0, 48) + ":" + s.length;
    }
    const fid = extractFileIdFromUrl(s);
    if (fid) return "file:" + fid;
    try {
      const u = new URL(s, location.href);
      if (u.pathname.includes("/files/") || u.hostname.includes("oaiusercontent.com") || u.hostname.includes("blob.core.windows.net")) {
        // Strip volatile SAS signature params so refreshed/duplicate URLs dedup cleanly
        return u.origin + u.pathname;
      }
      return u.origin + u.pathname + (u.searchParams.get("id") ? "?id=" + u.searchParams.get("id") : "");
    } catch {
      return s;
    }
  }

  function isLikelyBlurOrHiddenLayer(img) {
    const cls = String(img.className || "");
    if (/\bblur(-\w+)?\b/i.test(cls)) return true;
    if (img.getAttribute("aria-hidden") === "true") return true;
    try {
      const cs = window.getComputedStyle(img);
      if (cs.display === "none" || cs.visibility === "hidden") return true;
      if (parseFloat(cs.opacity || "1") < 0.2) return true;
      if (cs.filter && /blur\(/i.test(cs.filter)) return true;
    } catch {}
    return false;
  }

  function isGeneratedImageEl(img) {
    if (!img || img.tagName !== "IMG") return false;
    const src = String(img.currentSrc || img.getAttribute("src") || "").trim();
    if (!src || src.startsWith("data:image/svg")) return false;
    if (/googleusercontent\.com|gravatar\.com|auth0\.com|avatars\.githubusercontent|\/avatar/i.test(src)) return false;

    const alt = String(img.getAttribute("alt") || "").trim();
    if (AVATAR_ALT_RE.test(alt)) return false;
    if (img.closest('[data-testid*="profile"], [data-testid*="avatar"], header, nav')) return false;

    const isKnownCgptAsset = /\/backend-api\/(?:estuary|files)\/|oaiusercontent\.com|videos\.openai\.com|blob\.core\.windows\.net/i.test(src) || src.startsWith("blob:") || src.startsWith("data:image/");
    const nw = Number(img.naturalWidth || 0);
    const nh = Number(img.naturalHeight || 0);
    const rect = img.getBoundingClientRect ? img.getBoundingClientRect() : { width: 0, height: 0 };

    if (nw > 0 && nh > 0) {
      if (nw < 160 || nh < 160) return false;
    } else if (!isKnownCgptAsset) {
      if (rect.width > 0 && rect.height > 0 && (rect.width < 120 || rect.height < 120)) return false;
    }
    return isKnownCgptAsset || (nw >= 240 && nh >= 240) || (rect.width >= 180 && rect.height >= 180);
  }

  function extractDeduplicatedImages(container) {
    const imgs = Array.from(container.querySelectorAll("img"));
    const byKey = new Map();
    let order = 0;

    for (const img of imgs) {
      if (!isGeneratedImageEl(img)) continue;
      const src = String(img.currentSrc || img.getAttribute("src") || "").trim();
      const key = canonicalImageKey(src);
      if (!key) continue;

      const blur = isLikelyBlurOrHiddenLayer(img);
      const nw = Number(img.naturalWidth || 0);
      const nh = Number(img.naturalHeight || 0);
      const rect = img.getBoundingClientRect ? img.getBoundingClientRect() : { width: 0, height: 0 };
      const alt = String(img.getAttribute("alt") || "").trim();
      const score = (blur ? 0 : 1000) + (nw * nh) / 1000 + (rect.width * rect.height) / 100 + (alt && !GENERIC_ALT_RE.test(alt) ? 50 : 0);

      const prev = byKey.get(key);
      if (!prev) {
        byKey.set(key, {
          key,
          fileId: extractFileIdFromUrl(src),
          url: src,
          alt,
          width: nw || Math.round(rect.width || 0),
          height: nh || Math.round(rect.height || 0),
          el: img,
          score,
          order: order++,
          checked: true,
        });
      } else {
        // Keep the crisp / higher-res DOM element while preserving non-generic alt text
        const bestAlt = (!GENERIC_ALT_RE.test(alt) && alt.length > (prev.alt || "").length) ? alt : prev.alt;
        if (score > prev.score) {
          byKey.set(key, {
            ...prev,
            fileId: prev.fileId || extractFileIdFromUrl(src),
            url: src,
            alt: bestAlt,
            width: nw || Math.round(rect.width || 0) || prev.width,
            height: nh || Math.round(rect.height || 0) || prev.height,
            el: img,
            score,
          });
        } else if (bestAlt !== prev.alt) {
          prev.alt = bestAlt;
        }
      }
    }

    return Array.from(byKey.values()).sort((a, b) => a.order - b.order);
  }

  function cleanText(raw) {
    return String(raw || "")
      .replace(/^\s*(你说：|You said:|ChatGPT 说：|ChatGPT said:)\s*/i, "")
      .replace(/\b(Copy code|复制代码|已复制|Copied!?)\b/gi, "")
      .replace(/\r\n/g, "\n")
      .replace(/[ \t]+\n/g, "\n")
      .replace(/\n{3,}/g, "\n\n")
      .trim();
  }

  function readElementCleanText(el) {
    if (!el) return "";
    // Prefer ChatGPT's explicit user message bubble container when present
    const bubble = el.querySelector?.(".whitespace-pre-wrap");
    const target = (bubble && (bubble.textContent || "").trim().length >= 4 && el.querySelectorAll?.(".whitespace-pre-wrap").length === 1)
      ? bubble
      : el;

    const clone = target.cloneNode(true);
    // Remove strictly UI chrome, NEVER strip large [role="button"] containers that wrap user prompts
    clone.querySelectorAll("button, .sr-only, [data-handraw-cgpt-ui], svg, style, script").forEach((n) => n.remove());
    clone.querySelectorAll('[role="button"]').forEach((n) => {
      const txt = (n.textContent || "").trim();
      if (txt.length <= 28 && !n.querySelector("p, pre, code, ul, ol, .whitespace-pre-wrap")) {
        n.remove();
      }
    });
    // Detached clones can lose visual newlines in textContent; preserve block breaks cleanly
    clone.querySelectorAll("br").forEach((br) => br.replaceWith("\n"));
    clone.querySelectorAll("p, div, li, h1, h2, h3, h4, h5, h6, pre, blockquote").forEach((blk) => {
      blk.appendChild(document.createTextNode("\n"));
    });
    return cleanText(clone.textContent || "");
  }

  function extractCodeBlocks(container) {
    const blocks = [];
    const seen = new Set();
    const pres = Array.from(container.querySelectorAll("pre"));
    for (const pre of pres) {
      const codeEl = pre.querySelector("code") || pre;
      const txt = cleanText(codeEl.innerText || codeEl.textContent || "");
      if (txt.length < 24) continue;
      if (seen.has(txt)) continue;
      seen.add(txt);
      // Capture nearest preceding heading/paragraph as optional block title hint
      let heading = "";
      let prev = pre.previousElementSibling;
      for (let step = 0; step < 2 && prev; step++) {
        const t = cleanText(prev.innerText || prev.textContent || "");
        if (t && t.length <= 60 && !prev.querySelector("pre")) {
          heading = t.replace(/[:：]\s*$/, "");
          break;
        }
        prev = prev.previousElementSibling;
      }
      blocks.push({ text: txt, heading });
    }
    return blocks;
  }

  function isGenericAlt(alt) {
    const s = String(alt || "").trim();
    if (!s || s.length < 18) return true;
    return GENERIC_ALT_RE.test(s);
  }

  function isShortFollowup(text) {
    const s = cleanText(text);
    if (!s) return true;
    if (s.length <= 24 && SHORT_FOLLOWUP_RE.test(s)) return true;
    return s.length < 8;
  }

  function deriveTitle(prompt, fallback) {
    const lines = String(prompt || "")
      .split(/\n+/)
      .map((l) => l.replace(/^[#>*\-\s]+/, "").replace(/^\d+[.、)]\s*/, "").trim())
      .filter((l) => l.length >= 2);
    const first = lines[0] || "";
    if (first) {
      return first.length > 34 ? first.slice(0, 34) + "…" : first;
    }
    return fallback || "ChatGPT 灵感";
  }

  function buildMergedPrompt(userPrompt, assistantPrompt) {
    const u = cleanText(userPrompt);
    const a = cleanText(assistantPrompt);
    if (u && a && u !== a && !a.includes(u) && !u.includes(a)) {
      return `[用户要求]\n${u}\n\n[助手提示词]\n${a}`;
    }
    return a || u;
  }

  function pickAssistantPromptCandidate(turnEl, images) {
    const codeBlocks = extractCodeBlocks(turnEl);
    if (codeBlocks.length === 1) {
      return codeBlocks[0].text;
    }
    if (codeBlocks.length > 1) {
      return codeBlocks.map((b, idx) => (b.heading ? `${b.heading}\n${b.text}` : `[提示词 ${idx + 1}]\n${b.text}`)).join("\n\n");
    }
    const richAlts = images
      .map((im) => String(im.alt || "").trim())
      .filter((a) => !isGenericAlt(a));
    if (richAlts.length) {
      return Array.from(new Set(richAlts)).join("\n\n");
    }
    const prose = readElementCleanText(turnEl);
    if (prose.length >= 24 && !CHATTER_ONLY_RE.test(prose)) {
      return prose;
    }
    return "";
  }

  function filterTopLevelNodes(nodes) {
    const out = [];
    for (const node of nodes) {
      if (!node) continue;
      if (node.closest?.(`#${HOST_ID}`)) continue;
      if (out.some((prev) => prev.contains(node))) continue;
      out.push(node);
    }
    return out;
  }

  function getTurnNodes(root) {
    // Match any element tag (article, section, div) used by ChatGPT across UI versions
    const turnEls = filterTopLevelNodes(Array.from(root.querySelectorAll('[data-testid^="conversation-turn-"]')));
    if (turnEls.length) {
      return turnEls.map((turnEl) => {
        const roleEl = turnEl.querySelector("[data-message-author-role]");
        const role = roleEl
          ? roleEl.getAttribute("data-message-author-role")
          : (turnEl.getAttribute("data-turn") || turnEl.querySelector("[data-turn]")?.getAttribute("data-turn") || "");
        // Keep full turnEl as contentEl so images rendered outside [data-message-author-role]
        // (e.g. tool output sibling blocks) are still captured inside the same turn.
        return {
          el: turnEl,
          contentEl: turnEl,
          textEl: roleEl || turnEl,
          role: String(role || "").toLowerCase(),
        };
      });
    }
    const dataTurns = filterTopLevelNodes(Array.from(root.querySelectorAll('[data-turn="user"], [data-turn="assistant"]')));
    if (dataTurns.length) {
      return dataTurns.map((node) => ({
        el: node,
        contentEl: node,
        textEl: node.querySelector("[data-message-author-role]") || node,
        role: String(node.getAttribute("data-turn") || "").toLowerCase(),
      }));
    }
    const roleNodes = filterTopLevelNodes(Array.from(root.querySelectorAll("[data-message-author-role]")));
    return roleNodes.map((node) => ({
      el: node,
      contentEl: node,
      textEl: node,
      role: String(node.getAttribute("data-message-author-role") || "").toLowerCase(),
    }));
  }

  function scanLibraryGrid(root) {
    const scope = root.querySelector("main") || root.body || root;
    const images = extractDeduplicatedImages(scope);
    if (!images.length) return [];

    // Group images that share an enclosing card/link, or emit 1 group per image
    const groups = [];
    const pageTitle = cleanText((document.title || "").replace(/\s*[-|–]\s*ChatGPT$/i, "")) || "ChatGPT 图片库";
    images.forEach((im, idx) => {
      const card = im.el.closest("a[href], figure, [role='listitem'], [data-testid]");
      const linkHref = card && card.tagName === "A" ? card.href : (card?.querySelector?.("a[href]")?.href || "");
      const richAlt = !isGenericAlt(im.alt) ? im.alt : "";
      const captionEl = card?.querySelector?.("figcaption, p");
      const caption = captionEl ? readElementCleanText(captionEl) : "";
      const prompt = richAlt || caption || "";
      groups.push({
        id: `cgpt-lib-${idx + 1}`,
        kind: "image_group",
        turnIndex: idx + 1,
        turnEl: card || im.el,
        title: deriveTitle(prompt, `${pageTitle} #${idx + 1}`),
        userPrompt: "",
        assistantPrompt: prompt,
        promptMode: "assistant",
        prompt,
        images: [{ ...im, checked: true }],
        sourceUrl: linkHref || location.href,
        checked: true,
        status: "idle",
        statusText: "",
      });
    });
    return groups;
  }

  function scanChatGPTPage(root = document) {
    const turns = getTurnNodes(root);
    if (!turns.length) {
      return scanLibraryGrid(root);
    }

    const groups = [];
    const seenDomImageKeys = new Set();
    let lastUserPrompt = "";
    let lastDetailedPrompt = "";
    let groupSeq = 0;

    for (let i = 0; i < turns.length; i++) {
      const t = turns[i];
      if (t.role === "user") {
        const txt = readElementCleanText(t.textEl || t.contentEl);
        if (txt) {
          lastUserPrompt = txt;
          if (!isShortFollowup(txt) && txt.length >= 16) {
            lastDetailedPrompt = txt;
          }
        }
        continue;
      }

      if (t.role === "assistant" || t.role === "tool" || !t.role) {
        const rawImages = extractDeduplicatedImages(t.contentEl);
        const images = rawImages.filter((im) => {
          const k = im.key || canonicalImageKey(im.url);
          if (!k || seenDomImageKeys.has(k)) return false;
          seenDomImageKeys.add(k);
          return true;
        });
        if (images.length > 0) {
          groupSeq++;
          let userPrompt = lastUserPrompt;
          if (isShortFollowup(userPrompt) && lastDetailedPrompt) {
            userPrompt = lastDetailedPrompt;
          }
          const assistantPrompt = pickAssistantPromptCandidate(t.contentEl, images);

          let promptMode = "user";
          let prompt = userPrompt;
          if (!userPrompt && assistantPrompt) {
            promptMode = "assistant";
            prompt = assistantPrompt;
          } else if (userPrompt && assistantPrompt && userPrompt.length < 28 && assistantPrompt.length > userPrompt.length * 1.6) {
            promptMode = "assistant";
            prompt = assistantPrompt;
          }

          groups.push({
            id: `cgpt-g-${groupSeq}`,
            kind: "image_group",
            turnIndex: i + 1,
            turnEl: t.el,
            title: deriveTitle(prompt, `ChatGPT 灵感组 #${groupSeq}`),
            userPrompt,
            assistantPrompt,
            promptMode,
            prompt,
            images,
            sourceUrl: location.href,
            checked: true,
            status: "idle",
            statusText: "",
          });

          if (assistantPrompt.length >= 24) {
            lastDetailedPrompt = assistantPrompt;
          }
          continue;
        }

        // No generated images in this assistant turn -> detect reusable prompt blocks
        const codeBlocks = extractCodeBlocks(t.contentEl);
        if (codeBlocks.length > 0) {
          for (const blk of codeBlocks) {
            groupSeq++;
            const fallbackTitle = blk.heading || deriveTitle(blk.text, `提示词模板 #${groupSeq}`);
            groups.push({
              id: `cgpt-p-${groupSeq}`,
              kind: "prompt_only",
              turnIndex: i + 1,
              turnEl: t.el,
              title: blk.heading ? blk.heading.slice(0, 34) : fallbackTitle,
              userPrompt: lastUserPrompt,
              assistantPrompt: blk.text,
              promptMode: "assistant",
              prompt: blk.text,
              images: [],
              sourceUrl: location.href,
              checked: false,
              status: "idle",
              statusText: "",
            });
          }
          if (codeBlocks[codeBlocks.length - 1].text.length >= 24) {
            lastDetailedPrompt = codeBlocks[codeBlocks.length - 1].text;
          }
        } else {
          const prose = readElementCleanText(t.contentEl);
          if (prose.length >= 48 && PROMPT_HINT_RE.test(prose)) {
            groupSeq++;
            groups.push({
              id: `cgpt-p-${groupSeq}`,
              kind: "prompt_only",
              turnIndex: i + 1,
              turnEl: t.el,
              title: deriveTitle(prose, `提示词灵感 #${groupSeq}`),
              userPrompt: lastUserPrompt,
              assistantPrompt: prose,
              promptMode: "assistant",
              prompt: prose,
              images: [],
              sourceUrl: location.href,
              checked: false,
              status: "idle",
              statusText: "",
            });
            lastDetailedPrompt = prose;
          }
        }
      }
    }

    // If walking turn containers missed generated images rendered in a sibling/portal/canvas container,
    // fall back to scanning <main> for any generated images and pair them with the latest prompt.
    if (!groups.some((g) => g.kind === "image_group")) {
      const gridFallback = scanLibraryGrid(root);
      if (gridFallback.length > 0) {
        const fallbackPrompt = lastDetailedPrompt || lastUserPrompt;
        gridFallback.forEach((g) => {
          if (!g.userPrompt && fallbackPrompt) {
            g.userPrompt = fallbackPrompt;
            if (!g.prompt) {
              g.promptMode = "user";
              g.prompt = fallbackPrompt;
              g.title = deriveTitle(fallbackPrompt, g.title);
            }
          }
        });
        groups.unshift(...gridFallback);
      }
    }

    // If the conversation contains ONLY text prompts (zero images), check them by default
    const hasImageGroups = groups.some((g) => g.kind === "image_group");
    if (!hasImageGroups) {
      groups.forEach((g) => {
        g.checked = true;
      });
    }
    return groups;
  }

  // ---------- In-Page ChatGPT Session API Enrichment (#221) ----------
  // Reads the logged-in user's own conversation / library JSON from ChatGPT so
  // images & prompts are ALWAYS captured even after SPA navigation from empty `/`,
  // DOM virtualization, changed turn tags, hidden `image_gen` prompts, or `/library`.

  let cachedSession = { token: "", accountId: "", at: 0 };

  function readCookieValue(name) {
    try {
      const m = document.cookie.match(new RegExp(`(?:^|;\\s*)${name}=([^;]+)`));
      return m ? decodeURIComponent(m[1]).trim() : "";
    } catch {
      return "";
    }
  }

  async function getChatGPTSession() {
    if (cachedSession.token && Date.now() - cachedSession.at < 5 * 60 * 1000) {
      return cachedSession;
    }
    const cookieAcct = readCookieValue("_account");
    try {
      const resp = await fetch("/api/auth/session", { credentials: "include", cache: "no-store" });
      if (!resp.ok) return { token: "", accountId: cookieAcct, at: 0 };
      const data = await resp.json();
      const token = String(data?.accessToken || "").trim();
      const accountId = String(data?.account?.id || cookieAcct || "").trim();
      if (token) {
        cachedSession = { token, accountId, at: Date.now() };
      }
      return { token, accountId, at: Date.now() };
    } catch {
      return { token: "", accountId: cookieAcct, at: 0 };
    }
  }

  async function fetchChatGPTJson(path, session) {
    const headers = { Accept: "application/json" };
    if (session?.token) headers.Authorization = `Bearer ${session.token}`;
    if (session?.accountId) headers["ChatGPT-Account-Id"] = session.accountId;
    const ctrl = new AbortController();
    const timer = setTimeout(() => ctrl.abort(), 12000);
    try {
      const resp = await fetch(path, {
        method: "GET",
        credentials: "include",
        headers,
        signal: ctrl.signal,
      });
      if (!resp.ok) return { __httpStatus: resp.status };
      return await resp.json();
    } catch {
      return null;
    } finally {
      clearTimeout(timer);
    }
  }

  function extractPromptFromToolString(raw) {
    const s = String(raw || "").trim();
    if (!s) return "";
    // Strip markdown code fence if wrapped
    const unfenced = s.replace(/^```(?:json)?\s*/i, "").replace(/\s*```$/i, "").trim();
    try {
      const obj = JSON.parse(unfenced);
      if (obj && typeof obj === "object") {
        if (typeof obj.prompt === "string" && obj.prompt.trim()) return cleanText(obj.prompt);
        if (Array.isArray(obj.prompts) && obj.prompts.length) {
          const joined = obj.prompts.map((x) => (typeof x === "string" ? x : x?.prompt || "")).filter(Boolean).join("\n\n");
          if (joined) return cleanText(joined);
        }
        if (obj.args && typeof obj.args.prompt === "string" && obj.args.prompt.trim()) {
          return cleanText(obj.args.prompt);
        }
      }
    } catch {}
    // Fallback regex for truncated/non-strict JSON tool call text
    const m = unfenced.match(/"prompt"\s*:\s*"((?:\\.|[^"\\]){8,})"/);
    if (m) {
      try {
        return cleanText(JSON.parse(`"${m[1]}"`));
      } catch {
        return cleanText(m[1].replace(/\\n/g, "\n"));
      }
    }
    return "";
  }

  function extractMessageTextParts(msg) {
    const content = msg?.content;
    if (!content) return "";
    const parts = Array.isArray(content.parts) ? content.parts : [];
    const texts = [];
    for (const p of parts) {
      if (typeof p === "string" && p.trim()) {
        texts.push(p.trim());
      } else if (p && typeof p === "object") {
        if (typeof p.text === "string" && p.text.trim()) texts.push(p.text.trim());
      }
    }
    if (!texts.length && typeof content.text === "string" && content.text.trim()) {
      texts.push(content.text.trim());
    }
    return cleanText(texts.join("\n\n"));
  }

  const NON_IMAGE_CONTENT_TYPE_RE = /^(?:audio|video|real_time_user_audio_video|code|text|execution_output)/i;

  function isPartialOrIncompleteImageMsg(msg) {
    const md = msg?.metadata;
    if (!md || typeof md !== "object") return false;
    if (md.partial_image === true || md.is_complete === false) return true;
    const asyncSt = String(md.image_gen_async?.status || md.async_task_result?.status || "").toLowerCase();
    if (asyncSt === "in_progress" || asyncSt === "pending" || asyncSt === "streaming") return true;
    return false;
  }

  function extractMessageImageParts(msg) {
    if (isPartialOrIncompleteImageMsg(msg)) return [];
    const out = [];
    const seen = new Set();
    const addPointer = (ptr, promptHint = "", directUrl = "") => {
      const s = String(ptr || "").trim();
      const fid = extractFileIdFromUrl(s) || extractFileIdFromUrl(directUrl) || normalizeFileId(s);
      if (!fid || !/^(?:file[_-]|img-)/i.test(fid) || seen.has(fid)) return;
      seen.add(fid);
      const isSediment = /^sediment:\/\//i.test(s) || /^file_[0-9a-f]/i.test(fid);
      const url = directUrl && /^https?:\/\//i.test(directUrl)
        ? directUrl
        : (isSediment ? `${location.origin}/backend-api/estuary/content?id=${encodeURIComponent(fid)}` : "");
      out.push({
        fileId: fid,
        pointer: s,
        isSediment,
        url,
        prompt: cleanText(promptHint || ""),
      });
    };

    const content = msg?.content;
    const parts = Array.isArray(content?.parts) ? content.parts : [];
    for (const p of parts) {
      if (typeof p === "string") {
        const matches = p.match(/(?:sediment|file-service):\/\/[a-zA-Z0-9_-]+/gi) || [];
        for (const m of matches) addPointer(m);
        continue;
      }
      if (!p || typeof p !== "object") continue;
      if (p.metadata?.partial_image === true) continue;
      if (typeof p.content_type === "string" && NON_IMAGE_CONTENT_TYPE_RE.test(p.content_type)) continue;
      const ptr = String(p.asset_pointer || p.image_url || p.url || "").trim();
      const fid = extractFileIdFromUrl(ptr) || normalizeFileId(p.file_id || "");
      const metaPrompt =
        p.metadata?.dalle?.prompt ||
        p.metadata?.image_gen?.prompt ||
        p.metadata?.generation?.prompt ||
        p.metadata?.prompt ||
        "";
      if (fid) {
        addPointer(ptr || fid, metaPrompt, typeof p.url === "string" ? p.url : "");
      }
    }

    // Recursively scan metadata/async_task_result for sediment:// or file-service:// pointers
    // used by newer gpt-image-1 / gpt-image-2 turns when parts is empty or nested.
    const walk = (obj, depth) => {
      if (!obj || depth > 5) return;
      if (typeof obj === "string") {
        const matches = obj.match(/(?:sediment|file-service):\/\/[a-zA-Z0-9_-]+/gi) || [];
        for (const m of matches) addPointer(m);
        return;
      }
      if (Array.isArray(obj)) {
        for (const item of obj) walk(item, depth + 1);
        return;
      }
      if (typeof obj === "object") {
        if (obj.partial_image === true) return;
        if (typeof obj.content_type === "string" && NON_IMAGE_CONTENT_TYPE_RE.test(obj.content_type)) return;
        if (typeof obj.asset_pointer === "string") {
          const mp = obj.metadata?.dalle?.prompt || obj.metadata?.image_gen?.prompt || obj.metadata?.prompt || obj.prompt || "";
          addPointer(obj.asset_pointer, mp, typeof obj.url === "string" ? obj.url : "");
        }
        for (const val of Object.values(obj)) walk(val, depth + 1);
      }
    };
    if (out.length === 0) {
      walk(msg?.metadata, 0);
    }
    return out;
  }

  function parseConversationMapping(data) {
    const mapping = data?.mapping;
    if (!mapping || typeof mapping !== "object") {
      return { byFileId: new Map(), orderedGroups: [], promptTurns: [] };
    }

    // Walk ONLY the active conversation branch (current_node -> root, reversed chronologically)
    // so discarded/regenerated sibling branches never create ghost duplicate cards (#225).
    const orderedIds = [];
    const visited = new Set();
    let cur = data.current_node;
    while (cur && mapping[cur] && !visited.has(cur)) {
      visited.add(cur);
      orderedIds.push(cur);
      cur = mapping[cur].parent;
    }
    orderedIds.reverse();

    // Only if current_node is missing/unlinked, fall back to chronological node order.
    const activeIds = orderedIds.length
      ? orderedIds
      : Object.keys(mapping).sort(
          (a, b) => Number(mapping[a]?.message?.create_time || 0) - Number(mapping[b]?.message?.create_time || 0)
        );

    const byFileId = new Map();
    const seenFileIds = new Set();
    const orderedGroups = [];
    const groupIndexByCallKey = new Map();
    const promptTurns = [];
    let curUserTurnId = "root";
    let curToolCallSeq = 0;
    let curUserPrompt = "";
    let lastDetailedUser = "";
    let curGenPrompt = "";
    let curTitle = cleanText(data.title || "");

    for (const nodeId of activeIds) {
      const msg = mapping[nodeId]?.message;
      if (!msg) continue;
      const role = String(msg.author?.role || "").toLowerCase();
      const recipient = String(msg.recipient || "").toLowerCase();
      const authorName = String(msg.author?.name || "").toLowerCase();

      if (role === "user") {
        curUserTurnId = nodeId;
        curToolCallSeq = 0;
        const txt = extractMessageTextParts(msg);
        if (txt) {
          curUserPrompt = txt;
          if (!isShortFollowup(txt) && txt.length >= 16) {
            lastDetailedUser = txt;
          }
          curGenPrompt = "";
        }
        continue;
      }

      // Capture hidden image_gen / dalle.text2im tool call prompt
      const isImageToolCall =
        recipient.includes("dalle") ||
        recipient.includes("image_gen") ||
        recipient.includes("t2i") ||
        authorName.includes("dalle") ||
        authorName.includes("image_gen") ||
        msg.content?.content_type === "code";

      if (role === "assistant" && isImageToolCall) {
        curToolCallSeq++;
        const raw = extractMessageTextParts(msg);
        const extracted = extractPromptFromToolString(raw);
        if (extracted) {
          curGenPrompt = extracted;
        }
      }

      const metaPrompt = cleanText(
        msg.metadata?.dalle?.prompt ||
        msg.metadata?.image_gen?.prompt ||
        msg.metadata?.generation?.prompt ||
        ""
      );
      if (metaPrompt) {
        curGenPrompt = metaPrompt;
      }

      const imgParts = extractMessageImageParts(msg).filter((ip) => {
        if (!ip.fileId || seenFileIds.has(ip.fileId)) return false;
        seenFileIds.add(ip.fileId);
        return true;
      });
      if (imgParts.length > 0) {
        const effectiveUser = (isShortFollowup(curUserPrompt) && lastDetailedUser) ? lastDetailedUser : curUserPrompt;
        const genPrompt = imgParts.find((x) => x.prompt)?.prompt || curGenPrompt;
        const callKey = `${curUserTurnId}#${curToolCallSeq}`;
        const entry = {
          userTurnId: curUserTurnId,
          callKey,
          fileIds: imgParts.map((x) => x.fileId),
          images: imgParts,
          userPrompt: effectiveUser,
          genPrompt,
          title: curTitle,
        };
        for (const ip of imgParts) {
          byFileId.set(ip.fileId, {
            userPrompt: effectiveUser,
            genPrompt: ip.prompt || curGenPrompt,
            title: curTitle,
          });
        }
        // Multiple image nodes under the exact same (userTurnId, toolCallSeq) represent
        // progressive/streaming frames or tool+assistant echoes of ONE generation; keep the final one (#225).
        if (groupIndexByCallKey.has(callKey)) {
          const prevIdx = groupIndexByCallKey.get(callKey);
          const prevEntry = orderedGroups[prevIdx];
          if (imgParts.length >= (prevEntry?.images?.length || 0)) {
            orderedGroups[prevIdx] = {
              ...entry,
              userPrompt: entry.userPrompt || prevEntry?.userPrompt || "",
              genPrompt: entry.genPrompt || prevEntry?.genPrompt || "",
            };
          }
        } else {
          groupIndexByCallKey.set(callKey, orderedGroups.length);
          orderedGroups.push(entry);
        }
      } else if (role === "assistant" && (!recipient || recipient === "all")) {
        const prose = extractMessageTextParts(msg);
        if (prose.length >= 40 && !CHATTER_ONLY_RE.test(prose)) {
          promptTurns.push({
            userPrompt: curUserPrompt,
            assistantPrompt: prose,
            title: curTitle,
          });
        }
      }
    }

    return { byFileId, orderedGroups, promptTurns };
  }

  function extractConversationIdFromUrl(url) {
    const m = String(url || "").match(/\/c\/([a-zA-Z0-9_-]+)/);
    return m ? m[1] : "";
  }

  function normalizePromptForMatch(text) {
    return cleanText(text)
      .replace(/\s+/g, " ")
      .trim()
      .toLowerCase();
  }

  function promptsMatchForDedup(group, entry) {
    const gTexts = [group.prompt, group.userPrompt, group.assistantPrompt]
      .map(normalizePromptForMatch)
      .filter((s) => s.length >= 8);
    const eTexts = [entry.userPrompt, entry.genPrompt]
      .map(normalizePromptForMatch)
      .filter((s) => s.length >= 8);
    if (!gTexts.length || !eTexts.length) return false;
    for (const gt of gTexts) {
      for (const et of eTexts) {
        if (gt === et) return true;
        if (gt.length >= 24 && et.length >= 24 && (gt.includes(et) || et.includes(gt))) {
          return true;
        }
      }
    }
    return false;
  }

  function applySingleMatchToGroup(g, match) {
    const nextUser = cleanText(match.userPrompt || "");
    const nextGen = cleanText(match.genPrompt || "");
    let changed = false;

    if (nextUser && (!g.userPrompt || nextUser.length > g.userPrompt.length)) {
      g.userPrompt = nextUser;
      changed = true;
    }
    if (nextGen && (!g.assistantPrompt || nextGen.length > g.assistantPrompt.length)) {
      g.assistantPrompt = nextGen;
      changed = true;
    }
    if (match.conversationUrl && (!g.sourceUrl || g.sourceUrl === location.href)) {
      g.sourceUrl = match.conversationUrl;
    }

    // Backfill normalized fileIds from matched API entry onto DOM images (e.g. blob:/CDN URLs)
    if (Array.isArray(match.images) && match.images.length === (g.images || []).length) {
      g.images.forEach((im, idx) => {
        const apiFid = normalizeFileId(match.images[idx]?.fileId || "");
        if (apiFid && !im.fileId) {
          im.fileId = apiFid;
        }
      });
    }

    if (changed && !g.userEdited) {
      if (!cleanText(g.prompt)) {
        if (g.assistantPrompt && (!g.userPrompt || g.assistantPrompt.length > g.userPrompt.length * 1.4)) {
          g.promptMode = "assistant";
          g.prompt = g.assistantPrompt;
        } else if (g.userPrompt) {
          g.promptMode = "user";
          g.prompt = g.userPrompt;
        } else if (g.assistantPrompt) {
          g.promptMode = "assistant";
          g.prompt = g.assistantPrompt;
        }
      } else if (g.promptMode === "user" && g.userPrompt && g.userPrompt.length > g.prompt.length) {
        g.prompt = g.userPrompt;
      } else if (g.promptMode === "assistant" && g.assistantPrompt && g.assistantPrompt.length > g.prompt.length) {
        g.prompt = g.assistantPrompt;
      }
      if (!g.titleEdited && cleanText(g.prompt)) {
        g.title = deriveTitle(g.prompt, g.title);
      }
      return true;
    }
    return changed;
  }

  function applyEnrichedPrompts(groups, apiData, matchedApiEntries = null) {
    if (!apiData) return 0;
    const byFileId = apiData.byFileId || new Map();
    const orderedGroups = apiData.orderedGroups || [];
    const usedEntries = matchedApiEntries instanceof Set ? matchedApiEntries : new Set();
    const domImgGroups = groups.filter((g) => g.kind === "image_group");
    const paired = new Map();

    // Pass 1: exact normalized fileId / canonical image key match against orderedGroups
    if (orderedGroups.length > 0) {
      for (const g of domImgGroups) {
        const gFids = new Set();
        const gKeys = new Set();
        for (const im of g.images || []) {
          const fid = normalizeFileId(im.fileId || extractFileIdFromUrl(im.url));
          if (fid) gFids.add(fid);
          const k = canonicalImageKey(im.url);
          if (k) gKeys.add(k);
        }
        const hits = orderedGroups.filter((entry) => {
          if (usedEntries.has(entry)) return false;
          return (entry.images || []).some((ip) => {
            const efid = normalizeFileId(ip.fileId || extractFileIdFromUrl(ip.url));
            if (efid && gFids.has(efid)) return true;
            const ek = ip.url ? canonicalImageKey(ip.url) : "";
            return Boolean(ek && gKeys.has(ek));
          });
        });
        if (hits.length > 0) {
          hits.forEach((h) => usedEntries.add(h));
          paired.set(g, hits[0]);
        }
      }

      // Pass 2: match remaining DOM groups by normalized prompt (handles blob:/opaque CDN URLs)
      for (const g of domImgGroups) {
        if (paired.has(g)) continue;
        const hit = orderedGroups.find((entry) => !usedEntries.has(entry) && promptsMatchForDedup(g, entry));
        if (hit) {
          usedEntries.add(hit);
          paired.set(g, hit);
        }
      }

      // Pass 3: positional alignment for remaining unmatched DOM groups with empty/short prompts
      const unmatchedDom = domImgGroups.filter((g) => !paired.has(g));
      const unmatchedApi = orderedGroups.filter((e) => !usedEntries.has(e));
      if (unmatchedDom.length > 0 && unmatchedApi.length > 0) {
        // When DOM virtualized older turns, visible turns correspond to the tail of API turns.
        const startOffset = unmatchedApi.length > unmatchedDom.length
          ? unmatchedApi.length - unmatchedDom.length
          : 0;
        for (let i = 0; i < unmatchedDom.length && startOffset + i < unmatchedApi.length; i++) {
          const g = unmatchedDom[i];
          const entry = unmatchedApi[startOffset + i];
          usedEntries.add(entry);
          paired.set(g, entry);
        }
      }
    }

    let updated = 0;
    for (const g of domImgGroups) {
      let match = paired.get(g) || null;
      if (!match && byFileId.size > 0) {
        for (const im of g.images || []) {
          const fid = normalizeFileId(im.fileId || extractFileIdFromUrl(im.url));
          if (fid && byFileId.has(fid)) {
            match = byFileId.get(fid);
            break;
          }
        }
      }
      if (!match) continue;
      if (applySingleMatchToGroup(g, match)) {
        updated++;
      }
    }
    return updated;
  }

  function isUnsignedEstuaryUrl(rawUrl) {
    const s = String(rawUrl || "").trim();
    if (!/\/backend-api\/estuary\/content/i.test(s)) return false;
    try {
      const u = new URL(s, location.href);
      return !u.searchParams.get("sig") && !u.searchParams.get("p");
    } catch {
      return true;
    }
  }

  function findLiveDomImageByFileId(fileId) {
    const fid = normalizeFileId(fileId);
    if (!fid) return null;
    const uuid = fileIdToUuid(fid);
    const imgs = Array.from(document.querySelectorAll("img"));
    let best = null;
    let bestScore = -1;
    for (const img of imgs) {
      if (img.closest(`#${HOST_ID}`)) continue;
      const src = String(img.currentSrc || img.getAttribute("src") || "").trim();
      if (!src) continue;
      const srcFid = extractFileIdFromUrl(src);
      const hit = srcFid === fid || src.includes(fid) || (uuid && src.toLowerCase().includes(uuid));
      if (!hit) continue;
      const blur = isLikelyBlurOrHiddenLayer(img);
      const nw = Number(img.naturalWidth || 0);
      const nh = Number(img.naturalHeight || 0);
      const signed = !isUnsignedEstuaryUrl(src);
      let score = 0;
      if (!blur) score += 1000;
      if (signed) score += 500;
      if (img.complete && nw > 0 && nh > 0) score += 300;
      score += Math.min(200, Math.round((nw * nh) / 10000));
      if (score > bestScore) {
        bestScore = score;
        best = { el: img, url: src, width: nw, height: nh };
      }
    }
    return best;
  }

  async function resolveApiImageUrl(ip, session) {
    // 1. Prefer an already-rendered live DOM <img> matching this fileId (carries valid signed params & allows instant canvas capture).
    if (ip.fileId) {
      const live = findLiveDomImageByFileId(ip.fileId);
      if (live && live.url && !isUnsignedEstuaryUrl(live.url)) {
        return live;
      }
    }
    // 2. Use pre-signed URL directly if present.
    if (ip.url && /^https?:\/\//i.test(ip.url) && !isUnsignedEstuaryUrl(ip.url)) {
      return { url: ip.url, el: null, width: 0, height: 0 };
    }
    // 3. Ask ChatGPT's files download endpoint for a signed download_url (works for both file-service and sediment IDs).
    if (ip.fileId) {
      const dl = await fetchChatGPTJson(`/backend-api/files/${encodeURIComponent(ip.fileId)}/download`, session);
      if (dl && typeof dl.download_url === "string" && /^https?:\/\//i.test(dl.download_url)) {
        return { url: dl.download_url, el: null, width: 0, height: 0 };
      }
      const live = findLiveDomImageByFileId(ip.fileId);
      if (live && live.url) return live;
      return {
        url: `${location.origin}/backend-api/estuary/content?id=${encodeURIComponent(ip.fileId)}`,
        el: null,
        width: 0,
        height: 0,
      };
    }
    return { url: "", el: null, width: 0, height: 0 };
  }

  async function synthesizeMissingApiGroups(groups, orderedGroups, session, sourceUrl, matchedApiEntries = null) {
    if (!orderedGroups || !orderedGroups.length) return 0;
    const existingFileIds = new Set();
    const existingImageKeys = new Set();
    for (const g of groups) {
      for (const im of g.images || []) {
        const fid = normalizeFileId(im.fileId || extractFileIdFromUrl(im.url));
        if (fid) existingFileIds.add(fid);
        const k = canonicalImageKey(im.url);
        if (k) existingImageKeys.add(k);
      }
    }

    let added = 0;
    let seq = groups.length;
    for (const entry of orderedGroups) {
      // Skip API entries already paired with an existing DOM group (#225)
      if (matchedApiEntries && matchedApiEntries.has(entry)) continue;

      const missingParts = (entry.images || []).filter((ip) => {
        const fid = normalizeFileId(ip.fileId || extractFileIdFromUrl(ip.url));
        if (!fid || existingFileIds.has(fid)) return false;
        const ipKey = ip.url ? canonicalImageKey(ip.url) : "";
        if (ipKey && existingImageKeys.has(ipKey)) return false;
        return true;
      });
      if (!missingParts.length) continue;

      const resolvedImages = [];
      for (const ip of missingParts) {
        const fid = normalizeFileId(ip.fileId || extractFileIdFromUrl(ip.url));
        const resolved = await resolveApiImageUrl(ip, session);
        if (!resolved || !resolved.url) continue;
        const resolvedFid = extractFileIdFromUrl(resolved.url);
        const resolvedKey = canonicalImageKey(resolved.url);
        // Double-check after resolving download_url so CDN URL duplicates never slip through
        if ((fid && existingFileIds.has(fid)) || (resolvedFid && existingFileIds.has(resolvedFid)) || (resolvedKey && existingImageKeys.has(resolvedKey))) {
          continue;
        }
        if (fid) existingFileIds.add(fid);
        if (resolvedFid) existingFileIds.add(resolvedFid);
        if (resolvedKey) existingImageKeys.add(resolvedKey);
        resolvedImages.push({
          key: resolvedKey || ("file:" + fid),
          fileId: fid || resolvedFid,
          url: resolved.url,
          alt: ip.prompt || "",
          width: resolved.width || 0,
          height: resolved.height || 0,
          el: resolved.el || null,
          checked: true,
        });
      }
      if (!resolvedImages.length) continue;

      seq++;
      const userPrompt = cleanText(entry.userPrompt || "");
      const assistantPrompt = cleanText(entry.genPrompt || "");
      let promptMode = "user";
      let prompt = userPrompt;
      if (!userPrompt && assistantPrompt) {
        promptMode = "assistant";
        prompt = assistantPrompt;
      } else if (userPrompt && assistantPrompt && assistantPrompt.length > userPrompt.length * 1.4) {
        promptMode = "assistant";
        prompt = assistantPrompt;
      }
      groups.push({
        id: `cgpt-api-${seq}`,
        kind: "image_group",
        turnIndex: seq,
        turnEl: null,
        title: deriveTitle(prompt, entry.title || `ChatGPT 灵感组 #${seq}`),
        userPrompt,
        assistantPrompt,
        promptMode,
        prompt,
        images: resolvedImages,
        sourceUrl: sourceUrl || location.href,
        checked: true,
        status: "idle",
        statusText: "",
      });
      added++;
    }
    return added;
  }

  function dedupeGroups(groups) {
    if (!Array.isArray(groups) || groups.length === 0) return 0;
    const seenFids = new Set();
    const seenKeys = new Set();
    const kept = [];
    let removed = 0;

    for (const g of groups) {
      if (g.kind !== "image_group") {
        kept.push(g);
        continue;
      }
      const uniqueImgs = [];
      for (const im of g.images || []) {
        const fid = normalizeFileId(im.fileId || extractFileIdFromUrl(im.url));
        const key = canonicalImageKey(im.url) || (fid ? "file:" + fid : "");
        if ((fid && seenFids.has(fid)) || (key && seenKeys.has(key))) {
          continue;
        }
        if (fid) {
          im.fileId = fid;
          seenFids.add(fid);
        }
        if (key) {
          im.key = key;
          seenKeys.add(key);
        }
        uniqueImgs.push(im);
      }
      if (uniqueImgs.length === 0) {
        removed++;
        continue;
      }
      g.images = uniqueImgs;
      kept.push(g);
    }

    if (removed > 0) {
      groups.length = 0;
      groups.push(...kept);
    }
    return removed;
  }

  async function enrichGroupsFromChatGPTAPI(groups, seqToken) {
    const convId = extractConversationIdFromUrl(location.href);
    const isLibraryPath = /\/(?:library|images)(?:\/|$|\?)/i.test(location.pathname || "");
    const hasImgGroups = groups.some((g) => g.kind === "image_group");
    if (!convId && !isLibraryPath && !hasImgGroups) {
      state.lastDiag = `turns=${getTurnNodes(document).length}, imgs=${document.querySelectorAll("main img").length}, url=${location.pathname}`;
      return;
    }

    const session = await getChatGPTSession();
    if (seqToken !== enrichSeq) return;

    if (convId) {
      const convData = await fetchChatGPTJson(`/backend-api/conversation/${encodeURIComponent(convId)}`, session);
      if (seqToken !== enrichSeq) return;
      if (!convData || convData.__httpStatus) {
        state.lastDiag = `conv=${convId.slice(0, 8)}, api=${convData?.__httpStatus || "err"}, turns=${getTurnNodes(document).length}, imgs=${document.querySelectorAll("main img").length}`;
        return;
      }
      const parsed = parseConversationMapping(convData);
      const matchedApiEntries = new Set();
      const changed = applyEnrichedPrompts(groups, parsed, matchedApiEntries);
      let added = await synthesizeMissingApiGroups(groups, parsed.orderedGroups, session, location.href, matchedApiEntries);
      if (seqToken !== enrichSeq) return;
      if (groups.length === 0 && parsed.promptTurns && parsed.promptTurns.length > 0) {
        parsed.promptTurns.forEach((pt, idx) => {
          groups.push({
            id: `cgpt-apip-${idx + 1}`,
            kind: "prompt_only",
            turnIndex: idx + 1,
            turnEl: null,
            title: deriveTitle(pt.assistantPrompt, pt.title || `提示词灵感 #${idx + 1}`),
            userPrompt: pt.userPrompt || "",
            assistantPrompt: pt.assistantPrompt,
            promptMode: "assistant",
            prompt: pt.assistantPrompt,
            images: [],
            sourceUrl: location.href,
            checked: true,
            status: "idle",
            statusText: "",
          });
          added++;
        });
      }
      const deduped = dedupeGroups(groups);
      state.lastDiag = `conv=${convId.slice(0, 8)}, apiImgs=${parsed.orderedGroups.length}, domTurns=${getTurnNodes(document).length}`;
      if (changed > 0 || added > 0 || deduped > 0) {
        updateHeaderStats();
        updateFilterButtons();
        renderGroupList();
        updateFooterSummary();
      }
      return;
    }

    // Library / Images grid page: query ChatGPT recent generated images API
    const candidates = [
      "/backend-api/my/recent/image_gen?limit=60",
      "/backend-api/my/gen_images?limit=60",
    ];
    let libItems = [];
    let lastStatus = "";
    for (const ep of candidates) {
      const res = await fetchChatGPTJson(ep, session);
      if (seqToken !== enrichSeq) return;
      if (res?.__httpStatus) {
        lastStatus = String(res.__httpStatus);
        continue;
      }
      const arr = Array.isArray(res?.items) ? res.items : (Array.isArray(res?.images) ? res.images : (Array.isArray(res?.data) ? res.data : []));
      if (arr.length > 0) {
        libItems = arr;
        break;
      }
    }
    if (!libItems.length) {
      state.lastDiag = `path=${location.pathname}, libApi=${lastStatus || "empty"}, imgs=${document.querySelectorAll("main img").length}`;
      return;
    }

    const byFileId = new Map();
    const convIdsToFetch = new Set();
    const visibleFileIds = new Set();
    groups.forEach((g) => g.images.forEach((im) => {
      const fid = normalizeFileId(im.fileId || extractFileIdFromUrl(im.url));
      if (fid) visibleFileIds.add(fid);
    }));

    const apiSyntheticEntries = [];
    for (const it of libItems) {
      const urlFid = extractFileIdFromUrl(it.url || it.image_url || it.asset_pointer || "");
      const rawFid = normalizeFileId(it.file_id || it.id || "");
      const fid = urlFid || rawFid;
      if (!fid) continue;
      const prompt = cleanText(it.prompt || it.caption || it.description || it.metadata?.prompt || "");
      const title = cleanText(it.title || "");
      const cid = String(it.conversation_id || "").trim();
      const directUrl = String(it.url || it.image_url || "").trim();
      const entry = {
        userPrompt: "",
        genPrompt: prompt || title,
        title,
        conversationUrl: cid ? `${location.origin}/c/${cid}` : "",
      };
      byFileId.set(fid, entry);
      if (rawFid && rawFid !== fid) byFileId.set(rawFid, entry);
      if (cid && (!prompt || prompt.length < 24) && (!visibleFileIds.size || visibleFileIds.has(fid) || visibleFileIds.has(rawFid))) {
        convIdsToFetch.add(cid);
      }
      if (!visibleFileIds.size) {
        apiSyntheticEntries.push({
          images: [{ fileId: fid, url: directUrl, isSediment: /^file_[0-9a-f]/i.test(fid), prompt }],
          userPrompt: "",
          genPrompt: prompt || title,
          title,
        });
      }
    }

    let addedFromLib = 0;
    if (!groups.length && apiSyntheticEntries.length) {
      addedFromLib = await synthesizeMissingApiGroups(groups, apiSyntheticEntries, session, location.href);
    }

    // Apply immediate library metadata first
    let changed = applyEnrichedPrompts(groups, { byFileId, orderedGroups: [] });
    dedupeGroups(groups);
    if ((changed > 0 || addedFromLib > 0) && seqToken === enrichSeq) {
      updateHeaderStats();
      updateFilterButtons();
      renderGroupList();
      updateFooterSummary();
    }

    // Then fetch up to 12 referenced conversations (3 concurrent) for exact full prompts
    const cids = Array.from(convIdsToFetch).slice(0, 12);
    for (let i = 0; i < cids.length; i += 3) {
      if (seqToken !== enrichSeq) return;
      const slice = cids.slice(i, i + 3);
      const results = await Promise.all(
        slice.map((cid) => fetchChatGPTJson(`/backend-api/conversation/${encodeURIComponent(cid)}`, session))
      );
      if (seqToken !== enrichSeq) return;
      const batchMap = new Map();
      results.forEach((convData, idx) => {
        if (!convData || convData.__httpStatus) return;
        const parsed = parseConversationMapping(convData);
        const convUrl = `${location.origin}/c/${slice[idx]}`;
        parsed.byFileId.forEach((info, fid) => {
          batchMap.set(fid, { ...info, conversationUrl: convUrl });
        });
      });
      if (batchMap.size > 0) {
        const delta = applyEnrichedPrompts(groups, { byFileId: batchMap, orderedGroups: [] });
        if (delta > 0) {
          updateHeaderStats();
          renderGroupList();
          updateFooterSummary();
        }
      }
    }
  }

  function blobToDataUrl(blob) {
    return new Promise((resolve, reject) => {
      const reader = new FileReader();
      reader.onload = () => resolve(String(reader.result || ""));
      reader.onerror = () => reject(new Error("read blob failed"));
      reader.readAsDataURL(blob);
    });
  }

  function tryCanvasCapture(imgEl) {
    if (!imgEl || !imgEl.complete || !imgEl.naturalWidth || !imgEl.naturalHeight) return "";
    try {
      const canvas = document.createElement("canvas");
      canvas.width = imgEl.naturalWidth;
      canvas.height = imgEl.naturalHeight;
      const ctx = canvas.getContext("2d");
      if (!ctx) return "";
      ctx.drawImage(imgEl, 0, 0);
      const png = canvas.toDataURL("image/png");
      if (png.length <= MAX_DATAURL_BYTES * 1.37) return png;
      return canvas.toDataURL("image/jpeg", 0.92);
    } catch {
      return "";
    }
  }

  async function fetchBlobDirect(url, session) {
    if (!url || (!/^https?:\/\//i.test(url) && !url.startsWith("blob:"))) return null;
    const ctrl = new AbortController();
    const timer = setTimeout(() => ctrl.abort(), 12000);
    try {
      const opts = { method: "GET", signal: ctrl.signal };
      let sameOrigin = false;
      try {
        sameOrigin = new URL(url, location.href).origin === location.origin;
      } catch {}
      if (sameOrigin || url.startsWith("blob:")) {
        opts.credentials = "include";
        if (sameOrigin && session?.token) {
          opts.headers = { Authorization: `Bearer ${session.token}` };
          if (session.accountId) opts.headers["ChatGPT-Account-Id"] = session.accountId;
        }
      }
      const resp = await fetch(url, opts);
      if (!resp.ok) return null;
      const blob = await resp.blob();
      const mime = String(blob.type || "").toLowerCase();
      if (blob.size >= 16 && blob.size <= MAX_DATAURL_BYTES && (!mime || mime.startsWith("image/") || mime === "application/octet-stream")) {
        return blob;
      }
    } catch {
      // Cross-origin without CORS -> caller falls back to canvas / signed download_url
    } finally {
      clearTimeout(timer);
    }
    return null;
  }

  async function fetchImageViaServiceWorker(url, session) {
    if (!url || !/^https?:\/\//i.test(url)) return "";
    if (typeof chrome === "undefined" || !chrome.runtime?.sendMessage) return "";
    try {
      const headers = {};
      if (session?.token) headers.Authorization = `Bearer ${session.token}`;
      if (session?.accountId) headers["ChatGPT-Account-Id"] = session.accountId;
      const res = await chrome.runtime.sendMessage({
        type: "fetchImage",
        url,
        headers: Object.keys(headers).length ? headers : null,
      });
      if (res?.ok && typeof res.dataUrl === "string" && res.dataUrl.startsWith("data:image/")) {
        return res.dataUrl;
      }
    } catch {}
    return "";
  }

  // Hydrate broken or unsigned Estuary modal thumbnails using live DOM <img>,
  // authenticated fetch, /backend-api/files/{id}/download, or service-worker fetch (#221).
  async function hydrateImagePreview(im, imgEl) {
    if (!im || im._previewHydrating) return;
    im._previewHydrating = true;
    try {
      const fid = im.fileId || extractFileIdFromUrl(im.url);
      if (fid) {
        const live = findLiveDomImageByFileId(fid);
        if (live) {
          im.el = live.el;
          if (live.width > 0 && live.height > 0) {
            im.width = live.width;
            im.height = live.height;
          }
          if (live.url && live.url !== im.url && !isUnsignedEstuaryUrl(live.url)) {
            im.url = live.url;
            if (imgEl && imgEl.isConnected) imgEl.src = live.url;
            return;
          }
          const canvasUrl = tryCanvasCapture(live.el);
          if (canvasUrl) {
            im.previewUrl = canvasUrl;
            im.cachedDataUrl = canvasUrl;
            if (imgEl && imgEl.isConnected) imgEl.src = canvasUrl;
            return;
          }
        }
      }

      const session = await getChatGPTSession();
      let blob = await fetchBlobDirect(im.url, session);
      let resolvedUrl = im.url;
      if (!blob && fid) {
        const dl = await fetchChatGPTJson(`/backend-api/files/${encodeURIComponent(fid)}/download`, session);
        if (dl && typeof dl.download_url === "string" && /^https?:\/\//i.test(dl.download_url)) {
          resolvedUrl = dl.download_url;
          im.url = dl.download_url;
          if (imgEl && imgEl.isConnected) imgEl.src = dl.download_url;
          blob = await fetchBlobDirect(dl.download_url, session);
        }
      }
      if (blob) {
        const objUrl = URL.createObjectURL(blob);
        im.previewUrl = objUrl;
        let dataUrl = await blobToDataUrl(blob);
        if (dataUrl.startsWith("data:application/octet-stream;")) {
          dataUrl = dataUrl.replace("data:application/octet-stream;", "data:image/png;");
        }
        if (dataUrl.startsWith("data:image/")) {
          im.cachedDataUrl = dataUrl;
        }
        if (imgEl && imgEl.isConnected) imgEl.src = objUrl;
        return;
      }
      const swDataUrl = await fetchImageViaServiceWorker(resolvedUrl, session);
      if (swDataUrl) {
        im.previewUrl = swDataUrl;
        im.cachedDataUrl = swDataUrl;
        if (imgEl && imgEl.isConnected) imgEl.src = swDataUrl;
      }
    } catch {
      // ignore preview hydration failure
    } finally {
      im._previewHydrating = false;
    }
  }

  // Capture lossless image bytes right inside ChatGPT's authenticated session to
  // bypass Estuary 403 and short-lived signed URLs (#221).
  async function captureImageDataUrl(imgInfo) {
    if (imgInfo?.cachedDataUrl && imgInfo.cachedDataUrl.startsWith("data:image/")) {
      return imgInfo.cachedDataUrl;
    }
    const url = String(imgInfo?.url || "").trim();
    if (!url) return "";
    if (url.startsWith("data:image/")) return url;

    const fid = imgInfo?.fileId || extractFileIdFromUrl(url);
    const live = fid ? findLiveDomImageByFileId(fid) : null;
    const candidateEl = imgInfo?.el || live?.el || null;
    let candidateUrl = (live?.url && !isUnsignedEstuaryUrl(live.url)) ? live.url : url;

    const session = await getChatGPTSession();
    let blob = await fetchBlobDirect(candidateUrl, session);
    if (!blob && fid) {
      const dl = await fetchChatGPTJson(`/backend-api/files/${encodeURIComponent(fid)}/download`, session);
      if (dl && typeof dl.download_url === "string" && /^https?:\/\//i.test(dl.download_url)) {
        candidateUrl = dl.download_url;
        blob = await fetchBlobDirect(dl.download_url, session);
      }
    }
    if (blob) {
      let dataUrl = await blobToDataUrl(blob);
      if (dataUrl.startsWith("data:application/octet-stream;")) {
        dataUrl = dataUrl.replace("data:application/octet-stream;", "data:image/png;");
      }
      if (dataUrl.startsWith("data:image/")) {
        if (imgInfo) imgInfo.cachedDataUrl = dataUrl;
        return dataUrl;
      }
    }

    const canvasUrl = tryCanvasCapture(candidateEl);
    if (canvasUrl) {
      if (imgInfo) imgInfo.cachedDataUrl = canvasUrl;
      return canvasUrl;
    }

    const swDataUrl = await fetchImageViaServiceWorker(candidateUrl, session);
    if (swDataUrl) {
      if (imgInfo) imgInfo.cachedDataUrl = swDataUrl;
      return swDataUrl;
    }
    return "";
  }

  async function sendClipPayload(payload) {
    if (typeof window.__HANDRAW_CGPT_MOCK_SEND__ === "function") {
      return await window.__HANDRAW_CGPT_MOCK_SEND__(payload);
    }
    return await chrome.runtime.sendMessage({
      type: "clip",
      payload,
      showToast: false,
    });
  }

  function parseTagInput(raw) {
    return Array.from(new Set(
      String(raw || "")
        .split(/[,，\s]+/)
        .map((s) => s.replace(/^#+/, "").trim())
        .filter(Boolean)
    )).slice(0, 12);
  }

  // ---------- Shadow DOM UI (FAB + Batch Selection Modal) ----------

  const SHADOW_CSS = `
    :host {
      all: initial;
      font-family: "PingFang SC", "Microsoft YaHei", system-ui, -apple-system, sans-serif;
      color: #1E1B18;
    }
    * { box-sizing: border-box; }

    .fab {
      position: fixed;
      right: 22px;
      bottom: 84px;
      z-index: 2147483640;
      display: inline-flex;
      align-items: center;
      gap: 7px;
      padding: 8px 14px 8px 10px;
      border-radius: 999px;
      border: 1px solid rgba(183, 66, 39, 0.36);
      background: #FFFDF9;
      color: #1E1B18;
      font-family: inherit;
      font-size: 13px;
      font-weight: 600;
      box-shadow: 0 8px 24px rgba(30, 27, 24, 0.16);
      cursor: pointer;
      transition: transform 0.14s ease, border-color 0.14s ease, background 0.14s ease;
    }
    .fab:hover {
      border-color: #B74227;
      background: #F6F3EC;
      transform: translateY(-1px);
    }
    .fab-ico,
    .head-ico {
      width: 20px;
      height: 20px;
      border-radius: 5px;
      display: block;
      flex-shrink: 0;
    }
    .head-title-row {
      display: flex;
      align-items: center;
      gap: 8px;
    }

    .toast {
      position: fixed;
      right: 22px;
      bottom: 24px;
      z-index: 2147483647;
      padding: 10px 16px;
      border-radius: 10px;
      background: #1E1B18;
      color: #FFFDF9;
      font-size: 13px;
      font-weight: 600;
      box-shadow: 0 8px 24px rgba(0,0,0,0.28);
      border: 1px solid rgba(255,253,249,0.14);
      max-width: 380px;
    }
    .toast.is-err { background: #B8332A; }

    .backdrop {
      position: fixed;
      inset: 0;
      z-index: 2147483645;
      background: rgba(30, 27, 24, 0.48);
      backdrop-filter: blur(2px);
      display: flex;
      align-items: center;
      justify-content: center;
      padding: 20px;
    }
    .backdrop[hidden] { display: none; }

    .modal {
      width: min(880px, 96vw);
      max-height: 90vh;
      background: #F6F3EC;
      color: #1E1B18;
      border: 1px solid rgba(30, 27, 24, 0.14);
      border-radius: 14px;
      box-shadow: 0 24px 64px rgba(0, 0, 0, 0.28);
      display: flex;
      flex-direction: column;
      overflow: hidden;
    }

    .head {
      padding: 14px 18px;
      background: #FFFDF9;
      border-bottom: 1px solid rgba(30, 27, 24, 0.1);
      display: flex;
      align-items: center;
      justify-content: space-between;
      gap: 12px;
    }
    .head-title {
      display: flex;
      flex-direction: column;
      gap: 2px;
    }
    .head-title h2 {
      margin: 0;
      font-size: 16px;
      font-weight: 700;
      color: #1E1B18;
    }
    .head-sub {
      font-size: 12px;
      color: #766D62;
    }
    .head-actions {
      display: flex;
      align-items: center;
      gap: 8px;
    }

    .toolbar {
      padding: 10px 18px;
      background: #FAF7F1;
      border-bottom: 1px solid rgba(30, 27, 24, 0.08);
      display: flex;
      flex-direction: column;
      gap: 8px;
    }
    .toolbar-row {
      display: flex;
      align-items: center;
      justify-content: space-between;
      flex-wrap: wrap;
      gap: 8px;
    }
    .pills {
      display: flex;
      align-items: center;
      gap: 6px;
      flex-wrap: wrap;
    }
    .pill-btn {
      padding: 4px 10px;
      border-radius: 999px;
      border: 1px solid rgba(30, 27, 24, 0.14);
      background: #FFFDF9;
      color: #5C544B;
      font-family: inherit;
      font-size: 12px;
      font-weight: 600;
      cursor: pointer;
    }
    .pill-btn:hover { border-color: #B74227; color: #B74227; }
    .pill-btn.is-active {
      background: #B74227;
      border-color: #B74227;
      color: #FFFDF9;
    }

    .meta-inputs {
      display: flex;
      align-items: center;
      gap: 10px;
      flex-wrap: wrap;
      font-size: 12px;
      color: #5C544B;
    }
    .meta-inputs label {
      display: inline-flex;
      align-items: center;
      gap: 5px;
    }
    .meta-inputs input[type="text"] {
      padding: 4px 8px;
      border-radius: 7px;
      border: 1px solid rgba(30, 27, 24, 0.16);
      background: #FFFDF9;
      color: #1E1B18;
      font-family: inherit;
      font-size: 12px;
      width: 150px;
    }
    .meta-inputs input[type="text"]:focus,
    .group-title-in:focus,
    .group-prompt-ta:focus {
      outline: 2px solid rgba(183, 66, 39, 0.24);
      border-color: #B74227;
    }

    .list {
      flex: 1;
      overflow-y: auto;
      padding: 14px 18px;
      display: flex;
      flex-direction: column;
      gap: 12px;
    }
    .empty {
      padding: 42px 20px;
      text-align: center;
      color: #766D62;
      background: #FFFDF9;
      border: 1px dashed rgba(30, 27, 24, 0.18);
      border-radius: 12px;
      font-size: 13px;
      line-height: 1.6;
    }

    .card {
      background: #FFFDF9;
      border: 1px solid rgba(30, 27, 24, 0.12);
      border-radius: 11px;
      padding: 12px 14px;
      display: flex;
      flex-direction: column;
      gap: 10px;
      transition: border-color 0.15s ease;
    }
    .card.is-checked {
      border-color: rgba(183, 66, 39, 0.45);
      box-shadow: 0 2px 10px rgba(183, 66, 39, 0.06);
    }
    .card.is-focus {
      outline: 2px solid #B74227;
    }
    .card-head {
      display: flex;
      align-items: center;
      gap: 9px;
      flex-wrap: wrap;
    }
    .card-head input[type="checkbox"],
    .img-check input[type="checkbox"],
    .meta-inputs input[type="checkbox"] {
      accent-color: #B74227;
      width: 15px;
      height: 15px;
      cursor: pointer;
    }
    .kind-badge {
      padding: 2px 8px;
      border-radius: 999px;
      font-size: 11px;
      font-weight: 700;
      background: #EFEAE0;
      color: #5C544B;
      white-space: nowrap;
    }
    .kind-badge.is-img {
      background: rgba(183, 66, 39, 0.12);
      color: #B74227;
    }
    .group-title-in {
      flex: 1;
      min-width: 180px;
      padding: 4px 8px;
      border-radius: 7px;
      border: 1px solid rgba(30, 27, 24, 0.14);
      background: #FAF7F1;
      color: #1E1B18;
      font-family: inherit;
      font-size: 13px;
      font-weight: 600;
    }
    .status-pill {
      font-size: 11.5px;
      font-weight: 600;
      padding: 2px 8px;
      border-radius: 999px;
      white-space: nowrap;
    }
    .status-pill.is-busy { background: rgba(154, 100, 18, 0.14); color: #9A6412; }
    .status-pill.is-ok { background: rgba(40, 110, 73, 0.14); color: #286E49; }
    .status-pill.is-err { background: rgba(184, 51, 42, 0.14); color: #B8332A; }

    .img-grid {
      display: grid;
      grid-template-columns: repeat(auto-fill, minmax(126px, 1fr));
      gap: 8px;
    }
    .img-tile {
      position: relative;
      border-radius: 9px;
      overflow: hidden;
      border: 2px solid transparent;
      background: #EFEAE0;
      aspect-ratio: 1 / 1;
      cursor: pointer;
    }
    .img-tile.is-checked {
      border-color: #B74227;
    }
    .img-tile img {
      width: 100%;
      height: 100%;
      object-fit: cover;
      display: block;
    }
    .img-check {
      position: absolute;
      top: 6px;
      left: 6px;
      background: rgba(255, 253, 249, 0.92);
      border-radius: 6px;
      padding: 2px 4px;
      display: inline-flex;
      align-items: center;
      box-shadow: 0 2px 6px rgba(0, 0, 0, 0.18);
    }
    .img-dim {
      position: absolute;
      right: 6px;
      bottom: 6px;
      background: rgba(30, 27, 24, 0.72);
      color: #FFFDF9;
      font-size: 10px;
      padding: 1px 5px;
      border-radius: 5px;
    }

    .prompt-bar {
      display: flex;
      align-items: center;
      justify-content: space-between;
      gap: 8px;
      flex-wrap: wrap;
      font-size: 11.5px;
      color: #766D62;
    }
    .mode-switch {
      display: inline-flex;
      gap: 4px;
    }
    .mode-btn {
      padding: 2px 8px;
      border-radius: 6px;
      border: 1px solid rgba(30, 27, 24, 0.14);
      background: #FAF7F1;
      color: #5C544B;
      font-family: inherit;
      font-size: 11px;
      cursor: pointer;
    }
    .mode-btn.is-active {
      background: rgba(183, 66, 39, 0.12);
      border-color: #B74227;
      color: #B74227;
      font-weight: 700;
    }

    .group-prompt-ta {
      width: 100%;
      min-height: 68px;
      max-height: 180px;
      resize: vertical;
      padding: 8px 10px;
      border-radius: 8px;
      border: 1px solid rgba(30, 27, 24, 0.14);
      background: #FAF7F1;
      color: #1E1B18;
      font-family: inherit;
      font-size: 12.5px;
      line-height: 1.5;
    }

    .foot {
      padding: 12px 18px;
      background: #FFFDF9;
      border-top: 1px solid rgba(30, 27, 24, 0.1);
      display: flex;
      align-items: center;
      justify-content: space-between;
      gap: 12px;
      flex-wrap: wrap;
    }
    .foot-info {
      display: flex;
      flex-direction: column;
      gap: 4px;
      flex: 1;
      min-width: 200px;
    }
    .foot-summary {
      font-size: 12.5px;
      color: #5C544B;
    }
    .foot-summary.is-ok {
      color: #286E49;
      font-weight: 600;
    }
    .progress-track {
      height: 6px;
      border-radius: 999px;
      background: #EFEAE0;
      overflow: hidden;
      width: 100%;
      max-width: 320px;
    }
    .progress-track[hidden] { display: none; }
    .progress-bar {
      height: 100%;
      background: #B74227;
      width: 0%;
      transition: width 0.2s ease;
    }

    .btn {
      padding: 7px 13px;
      border-radius: 8px;
      border: 1px solid rgba(30, 27, 24, 0.16);
      background: #FFFDF9;
      color: #1E1B18;
      font-family: inherit;
      font-size: 12.5px;
      font-weight: 600;
      cursor: pointer;
    }
    .btn:hover:not(:disabled) { border-color: #B74227; color: #B74227; }
    .btn-primary {
      background: #B74227;
      border-color: #B74227;
      color: #FFFDF9;
    }
    .btn-primary:hover:not(:disabled) {
      background: #99331B;
      border-color: #99331B;
      color: #FFFDF9;
    }
    .btn:disabled { opacity: 0.55; cursor: default; }
    .btn-sm { padding: 4px 10px; font-size: 12px; }

    @media (prefers-reduced-motion: reduce) {
      .fab, .card, .progress-bar { transition: none; }
    }
  `;

  const FALLBACK_ICON_DATA_URL = "data:image/svg+xml;charset=utf-8," + encodeURIComponent(
    '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 32 32"><rect width="32" height="32" rx="8" fill="#B74227"/><path d="M10 22l2.6-7.2L20.5 7l4.5 4.5-7.8 7.9L10 22z" fill="#FFFDF9"/><circle cx="22.5" cy="9.5" r="1.8" fill="#F6F3EC"/></svg>'
  );

  function getClipperIconUrl() {
    try {
      if (typeof chrome !== "undefined" && chrome.runtime?.getURL) {
        return chrome.runtime.getURL("icons/icon-48.png");
      }
    } catch {}
    return FALLBACK_ICON_DATA_URL;
  }

  function createClipperIconEl(className) {
    const img = document.createElement("img");
    img.className = className;
    img.alt = "";
    img.src = getClipperIconUrl();
    img.addEventListener("error", () => {
      if (img.src !== FALLBACK_ICON_DATA_URL) img.src = FALLBACK_ICON_DATA_URL;
    });
    return img;
  }

  const state = {
    groups: [],
    filter: "all", // all | image_group | prompt_only
    importing: false,
    syncing: false,
    lastDiag: "",
    commonTags: "ChatGPT",
    folder: "",
    autoOrganize: false,
    focusGroupId: null,
  };

  let shadowRoot = null;
  let fabBtn = null;
  let backdropEl = null;
  let listEl = null;
  let subEl = null;
  let summaryEl = null;
  let progressTrackEl = null;
  let progressBarEl = null;
  let importBtn = null;
  let retryBtn = null;
  let filterButtons = {};

  function ensureShadowUI() {
    if (shadowRoot) {
      if (document.body && !document.body.contains(shadowRoot.host)) {
        document.body.appendChild(shadowRoot.host);
      }
      return shadowRoot;
    }
    let host = document.getElementById(HOST_ID);
    if (!host) {
      host = document.createElement("div");
      host.id = HOST_ID;
      host.setAttribute("data-handraw-cgpt-ui", "1");
      document.body.appendChild(host);
    }
    shadowRoot = host.shadowRoot || host.attachShadow({ mode: "open" });
    shadowRoot.innerHTML = "";

    const style = document.createElement("style");
    style.textContent = SHADOW_CSS;
    shadowRoot.appendChild(style);

    fabBtn = document.createElement("button");
    fabBtn.type = "button";
    fabBtn.className = "fab";
    fabBtn.title = "解析当前 ChatGPT 页面的提示词与图片组，勾选后批量收入灵感库";
    const fabLabel = document.createElement("span");
    fabLabel.textContent = "收入灵感库";
    fabBtn.append(createClipperIconEl("fab-ico"), fabLabel);
    fabBtn.addEventListener("click", () => openBatchPicker());
    shadowRoot.appendChild(fabBtn);

    backdropEl = document.createElement("div");
    backdropEl.className = "backdrop";
    backdropEl.hidden = true;
    backdropEl.addEventListener("click", (ev) => {
      if (ev.target === backdropEl && !state.importing) closeBatchPicker();
    });

    const modal = document.createElement("div");
    modal.className = "modal";
    modal.setAttribute("role", "dialog");
    modal.setAttribute("aria-modal", "true");
    modal.setAttribute("aria-label", "收入灵感库");

    // Header
    const head = document.createElement("div");
    head.className = "head";
    const headTitle = document.createElement("div");
    headTitle.className = "head-title";
    const h2Row = document.createElement("div");
    h2Row.className = "head-title-row";
    const h2 = document.createElement("h2");
    h2.textContent = "收入灵感库 · ChatGPT 批量录入";
    h2Row.append(createClipperIconEl("head-ico"), h2);
    subEl = document.createElement("div");
    subEl.className = "head-sub";
    headTitle.append(h2Row, subEl);

    const headActions = document.createElement("div");
    headActions.className = "head-actions";
    const rescanBtn = document.createElement("button");
    rescanBtn.type = "button";
    rescanBtn.className = "btn btn-sm";
    rescanBtn.textContent = "↻ 重新扫描页面";
    rescanBtn.addEventListener("click", () => {
      if (state.importing) return;
      rescanAndRender();
      showToast("已重新扫描当前页面");
    });
    const closeBtn = document.createElement("button");
    closeBtn.type = "button";
    closeBtn.className = "btn btn-sm";
    closeBtn.textContent = "✕ 关闭";
    closeBtn.addEventListener("click", () => {
      if (!state.importing) closeBatchPicker();
    });
    headActions.append(rescanBtn, closeBtn);
    head.append(headTitle, headActions);

    // Toolbar
    const toolbar = document.createElement("div");
    toolbar.className = "toolbar";

    const row1 = document.createElement("div");
    row1.className = "toolbar-row";
    const filterPills = document.createElement("div");
    filterPills.className = "pills";
    [
      { id: "all", label: "全部" },
      { id: "image_group", label: "含图片组" },
      { id: "prompt_only", label: "纯提示词" },
    ].forEach((f) => {
      const b = document.createElement("button");
      b.type = "button";
      b.className = "pill-btn" + (state.filter === f.id ? " is-active" : "");
      b.textContent = f.label;
      b.dataset.filter = f.id;
      b.addEventListener("click", () => {
        state.filter = f.id;
        updateFilterButtons();
        renderGroupList();
      });
      filterButtons[f.id] = b;
      filterPills.appendChild(b);
    });

    const quickSelect = document.createElement("div");
    quickSelect.className = "pills";
    const mkSelBtn = (text, fn) => {
      const b = document.createElement("button");
      b.type = "button";
      b.className = "btn btn-sm";
      b.textContent = text;
      b.addEventListener("click", () => {
        if (state.importing) return;
        fn();
        renderGroupList();
        updateFooterSummary();
      });
      return b;
    };
    quickSelect.append(
      mkSelBtn("全选当前", () => {
        visibleGroups().forEach((g) => {
          g.checked = true;
          g.images.forEach((im) => { im.checked = true; });
        });
      }),
      mkSelBtn("仅选含图", () => {
        state.groups.forEach((g) => {
          const isImg = g.kind === "image_group";
          g.checked = isImg;
          g.images.forEach((im) => { im.checked = isImg; });
        });
      }),
      mkSelBtn("清空勾选", () => {
        state.groups.forEach((g) => {
          g.checked = false;
          g.images.forEach((im) => { im.checked = false; });
        });
      })
    );
    row1.append(filterPills, quickSelect);

    const row2 = document.createElement("div");
    row2.className = "meta-inputs";
    const tagsLabel = document.createElement("label");
    tagsLabel.textContent = "统一标签：";
    const tagsIn = document.createElement("input");
    tagsIn.type = "text";
    tagsIn.value = state.commonTags;
    tagsIn.placeholder = "逗号分隔，如 ChatGPT, 手绘";
    tagsIn.addEventListener("input", () => { state.commonTags = tagsIn.value; });
    tagsLabel.appendChild(tagsIn);

    const folderLabel = document.createElement("label");
    folderLabel.textContent = "归入文件夹（可选）：";
    const folderIn = document.createElement("input");
    folderIn.type = "text";
    folderIn.value = state.folder;
    folderIn.placeholder = "留空则不分组";
    folderIn.addEventListener("input", () => { state.folder = folderIn.value.trim(); });
    folderLabel.appendChild(folderIn);

    row2.append(tagsLabel, folderLabel);
    toolbar.append(row1, row2);

    // List
    listEl = document.createElement("div");
    listEl.className = "list";

    // Footer
    const foot = document.createElement("div");
    foot.className = "foot";
    const footInfo = document.createElement("div");
    footInfo.className = "foot-info";
    summaryEl = document.createElement("div");
    summaryEl.className = "foot-summary";
    progressTrackEl = document.createElement("div");
    progressTrackEl.className = "progress-track";
    progressTrackEl.hidden = true;
    progressBarEl = document.createElement("div");
    progressBarEl.className = "progress-bar";
    progressTrackEl.appendChild(progressBarEl);
    footInfo.append(summaryEl, progressTrackEl);

    const footBtns = document.createElement("div");
    footBtns.className = "pills";
    retryBtn = document.createElement("button");
    retryBtn.type = "button";
    retryBtn.className = "btn";
    retryBtn.textContent = "重试失败项";
    retryBtn.hidden = true;
    retryBtn.addEventListener("click", () => runBatchImport({ onlyFailed: true }));

    importBtn = document.createElement("button");
    importBtn.type = "button";
    importBtn.className = "btn btn-primary";
    importBtn.textContent = "📌 批量录入灵感库";
    importBtn.addEventListener("click", () => runBatchImport({ onlyFailed: false }));

    footBtns.append(retryBtn, importBtn);
    foot.append(footInfo, footBtns);

    modal.append(head, toolbar, listEl, foot);
    backdropEl.appendChild(modal);
    shadowRoot.appendChild(backdropEl);

    document.addEventListener("keydown", (ev) => {
      if (ev.key === "Escape" && backdropEl && !backdropEl.hidden && !state.importing) {
        closeBatchPicker();
      }
    });

    return shadowRoot;
  }

  function showToast(msg, isError = false) {
    const root = ensureShadowUI();
    const old = root.querySelector(".toast");
    if (old) old.remove();
    const div = document.createElement("div");
    div.className = "toast" + (isError ? " is-err" : "");
    div.textContent = msg;
    root.appendChild(div);
    setTimeout(() => div.remove(), 3600);
  }

  function visibleGroups() {
    if (state.filter === "all") return state.groups;
    return state.groups.filter((g) => g.kind === state.filter);
  }

  function updateFilterButtons() {
    const imgCount = state.groups.filter((g) => g.kind === "image_group").length;
    const prmCount = state.groups.filter((g) => g.kind === "prompt_only").length;
    const labels = {
      all: `全部 (${state.groups.length})`,
      image_group: `含图片组 (${imgCount})`,
      prompt_only: `纯提示词 (${prmCount})`,
    };
    Object.entries(filterButtons).forEach(([id, btn]) => {
      btn.textContent = labels[id] || id;
      btn.classList.toggle("is-active", state.filter === id);
    });
  }

  function countSelectedEntries(groups = state.groups) {
    let groupCount = 0;
    let imageEntries = 0;
    let promptOnlyEntries = 0;
    let importedEntries = 0;
    let unimportedGroups = 0;
    for (const g of groups) {
      if (g.kind === "image_group") {
        const imgs = g.images || [];
        importedEntries += imgs.filter((im) => im.imported).length;
        if (imgs.some((im) => !im.imported)) {
          unimportedGroups++;
        }
        if (!g.checked) continue;
        const pendingImgs = imgs.filter((im) => im.checked && !im.imported);
        if (pendingImgs.length > 0) {
          groupCount++;
          imageEntries += pendingImgs.length;
        }
      } else {
        if (g.imported) {
          importedEntries++;
          continue;
        }
        unimportedGroups++;
        if (g.checked && cleanText(g.prompt)) {
          groupCount++;
          promptOnlyEntries++;
        }
      }
    }
    return {
      groupCount,
      imageEntries,
      promptOnlyEntries,
      totalEntries: imageEntries + promptOnlyEntries,
      importedEntries,
      unimportedGroups,
    };
  }

  function updateFooterSummary() {
    if (!summaryEl || !importBtn) return;
    const stats = countSelectedEntries();
    const failedCount = state.groups.filter((g) => g.status === "error").length;

    if (stats.totalEntries > 0) {
      summaryEl.classList.remove("is-ok");
      const parts = [];
      if (stats.imageEntries > 0) parts.push(`${stats.imageEntries} 张图片`);
      if (stats.promptOnlyEntries > 0) parts.push(`${stats.promptOnlyEntries} 条纯提示词`);
      const skippedHint = stats.importedEntries > 0 ? `（已入库 ${stats.importedEntries} 条将自动跳过）` : "";
      summaryEl.textContent = `已选 ${stats.groupCount} 组（${parts.join(" + ")}），共将录入 ${stats.totalEntries} 条灵感${skippedHint}`;
      importBtn.disabled = state.importing;
      importBtn.textContent = state.importing ? "正在录入…" : `📌 批量录入灵感库 (${stats.totalEntries})`;
    } else if (stats.importedEntries > 0) {
      if (failedCount > 0) {
        summaryEl.classList.remove("is-ok");
        summaryEl.textContent = `已成功收录 ${stats.importedEntries} 条，${failedCount} 条失败（可点右侧「重试失败项」）`;
      } else {
        summaryEl.classList.add("is-ok");
        summaryEl.textContent = stats.unimportedGroups > 0
          ? `✓ 已成功收录 ${stats.importedEntries} 条灵感到手绘风 · 可继续勾选其他未收录项`
          : `✓ 已成功收录 ${stats.importedEntries} 条灵感到手绘风`;
      }
      importBtn.disabled = true;
      importBtn.textContent = `✓ 已收录 (${stats.importedEntries})`;
    } else {
      summaryEl.classList.remove("is-ok");
      summaryEl.textContent = "请至少勾选 1 组图片或提示词";
      importBtn.disabled = true;
      importBtn.textContent = "📌 批量录入灵感库 (0)";
    }

    if (retryBtn) {
      retryBtn.hidden = failedCount === 0 || state.importing;
      retryBtn.textContent = `重试失败项 (${failedCount})`;
    }
  }

  function renderGroupList() {
    if (!listEl) return;
    listEl.replaceChildren();
    const items = visibleGroups();
    if (!items.length) {
      const empty = document.createElement("div");
      empty.className = "empty";
      if (state.syncing && state.groups.length === 0) {
        empty.textContent = "正在从 ChatGPT 会话读取图片与提示词…";
      } else if (state.groups.length === 0) {
        empty.textContent = "当前页面暂未检测到 ChatGPT 生成图片或提示词代码块。你可以先上下滚动对话加载历史消息，再点击右上角「↻ 重新扫描页面」。"
          + (state.lastDiag ? `\n（${state.lastDiag}）` : "");
        empty.style.whiteSpace = "pre-line";
      } else {
        empty.textContent = "当前筛选条件下没有内容，可切换上方「全部」查看。";
      }
      listEl.appendChild(empty);
      return;
    }

    for (const g of items) {
      const card = document.createElement("div");
      card.className = "card" + (g.checked ? " is-checked" : "") + (state.focusGroupId === g.id ? " is-focus" : "");
      card.dataset.groupId = g.id;

      // Card Header
      const head = document.createElement("div");
      head.className = "card-head";

      const grpChk = document.createElement("input");
      grpChk.type = "checkbox";
      grpChk.checked = g.checked;
      grpChk.disabled = state.importing;
      grpChk.setAttribute("aria-label", `勾选组：${g.title}`);
      grpChk.addEventListener("change", () => {
        g.checked = grpChk.checked;
        if (g.checked && g.status === "done") {
          g.imported = false;
          g.status = "idle";
          g.statusText = "";
          g.images.forEach((im) => { im.imported = false; });
        }
        if (g.kind === "image_group") {
          const hasAny = g.images.some((im) => im.checked);
          if (g.checked && !hasAny) {
            g.images.forEach((im) => { im.checked = true; });
          } else if (!g.checked) {
            g.images.forEach((im) => { im.checked = false; });
          }
        }
        renderGroupList();
        updateFooterSummary();
      });

      const badge = document.createElement("span");
      badge.className = "kind-badge" + (g.kind === "image_group" ? " is-img" : "");
      if (g.kind === "image_group") {
        const selCnt = g.images.filter((im) => im.checked).length;
        badge.textContent = `🎨 图文组 · ${selCnt}/${g.images.length} 图`;
      } else {
        badge.textContent = "📝 纯提示词";
      }

      const titleIn = document.createElement("input");
      titleIn.type = "text";
      titleIn.className = "group-title-in";
      titleIn.value = g.title;
      titleIn.placeholder = "灵感标题";
      titleIn.disabled = state.importing;
      titleIn.addEventListener("input", () => {
        g.title = titleIn.value;
        g.titleEdited = true;
      });

      head.append(grpChk, badge, titleIn);

      if (g.status && g.status !== "idle") {
        const stPill = document.createElement("span");
        stPill.className = "status-pill " + (g.status === "done" ? "is-ok" : g.status === "error" ? "is-err" : "is-busy");
        stPill.textContent = g.statusText || (g.status === "done" ? "✓ 已入库" : g.status === "error" ? "录入失败" : "录入中…");
        head.appendChild(stPill);
      }
      card.appendChild(head);

      // Image Grid (per-image selectable thumbnails)
      if (g.images.length > 0) {
        const grid = document.createElement("div");
        grid.className = "img-grid";
        g.images.forEach((im, idx) => {
          const tile = document.createElement("div");
          tile.className = "img-tile" + (im.checked ? " is-checked" : "");

          const imgEl = document.createElement("img");
          imgEl.src = im.previewUrl || im.url;
          imgEl.alt = im.alt || `图片 ${idx + 1}`;
          imgEl.loading = "lazy";
          imgEl.addEventListener("error", () => {
            if (im._previewFallbackTried) return;
            im._previewFallbackTried = true;
            void hydrateImagePreview(im, imgEl);
          });
          if (!im.previewUrl && isUnsignedEstuaryUrl(im.url) && !im._previewFallbackTried) {
            im._previewFallbackTried = true;
            void hydrateImagePreview(im, imgEl);
          }

          const chkWrap = document.createElement("span");
          chkWrap.className = "img-check";
          const imChk = document.createElement("input");
          imChk.type = "checkbox";
          imChk.checked = im.checked;
          imChk.disabled = state.importing;
          imChk.setAttribute("aria-label", `选择第 ${idx + 1} 张图`);
          chkWrap.appendChild(imChk);

          const toggleImg = (nextChecked) => {
            if (state.importing) return;
            im.checked = nextChecked;
            if (nextChecked && im.imported) {
              im.imported = false;
              if (g.status === "done") {
                g.status = "idle";
                g.statusText = "";
              }
            }
            g.checked = g.images.some((x) => x.checked);
            renderGroupList();
            updateFooterSummary();
          };
          imChk.addEventListener("click", (ev) => ev.stopPropagation());
          imChk.addEventListener("change", () => toggleImg(imChk.checked));
          tile.addEventListener("click", () => toggleImg(!im.checked));

          tile.append(imgEl, chkWrap);
          if (im.width > 0 && im.height > 0) {
            const dim = document.createElement("span");
            dim.className = "img-dim";
            dim.textContent = `${im.width}×${im.height}`;
            tile.appendChild(dim);
          }
          grid.appendChild(tile);
        });
        card.appendChild(grid);
      }

      // Prompt Source Switcher + Editable Textarea
      const promptBar = document.createElement("div");
      promptBar.className = "prompt-bar";
      const pHint = document.createElement("span");
      pHint.textContent = g.images.length > 1
        ? `匹配的提示词（勾选的 ${g.images.filter((x) => x.checked).length} 张图将共享此提示词，可直接编辑）：`
        : "匹配的提示词（可直接编辑）：";
      promptBar.appendChild(pHint);

      if (g.userPrompt && g.assistantPrompt && g.userPrompt !== g.assistantPrompt) {
        const sw = document.createElement("div");
        sw.className = "mode-switch";
        [
          { mode: "user", label: "用户提示词" },
          { mode: "assistant", label: "助手提示词" },
          { mode: "merged", label: "合并两者" },
        ].forEach((m) => {
          const mb = document.createElement("button");
          mb.type = "button";
          mb.className = "mode-btn" + (g.promptMode === m.mode ? " is-active" : "");
          mb.textContent = m.label;
          mb.disabled = state.importing;
          mb.addEventListener("click", () => {
            g.promptMode = m.mode;
            g.prompt = m.mode === "user"
              ? g.userPrompt
              : m.mode === "assistant"
                ? g.assistantPrompt
                : buildMergedPrompt(g.userPrompt, g.assistantPrompt);
            renderGroupList();
          });
          sw.appendChild(mb);
        });
        promptBar.appendChild(sw);
      }

      const ta = document.createElement("textarea");
      ta.className = "group-prompt-ta";
      ta.value = g.prompt;
      ta.placeholder = "可补充或微调提示词内容…";
      ta.disabled = state.importing;
      ta.addEventListener("input", () => {
        g.prompt = ta.value;
        g.userEdited = true;
        if (g.status === "done") {
          g.imported = false;
          g.images.forEach((im) => { im.imported = false; });
          g.status = "idle";
          g.statusText = "";
        }
        updateFooterSummary();
      });

      card.append(promptBar, ta);
      listEl.appendChild(card);
    }

    if (state.focusGroupId) {
      const target = listEl.querySelector(`[data-group-id="${state.focusGroupId}"]`);
      if (target) {
        requestAnimationFrame(() => target.scrollIntoView({ behavior: "smooth", block: "center" }));
      }
      state.focusGroupId = null;
    }
  }

  function updateHeaderStats() {
    const imgGroupCnt = state.groups.filter((g) => g.kind === "image_group").length;
    const totalImgs = state.groups.reduce((acc, g) => acc + g.images.length, 0);
    const prmOnlyCnt = state.groups.filter((g) => g.kind === "prompt_only").length;
    if (subEl) {
      subEl.textContent = `共解析 ${state.groups.length} 组：${imgGroupCnt} 组图文（${totalImgs} 张图）· ${prmOnlyCnt} 条纯提示词`;
    }
  }

  let enrichSeq = 0;

  function rescanAndRender({ onlyTurnEl = null } = {}) {
    const fresh = scanChatGPTPage(document);
    if (onlyTurnEl) {
      let matchedId = null;
      fresh.forEach((g) => {
        const hit = g.turnEl === onlyTurnEl || (g.turnEl && onlyTurnEl.contains(g.turnEl));
        g.checked = hit;
        g.images.forEach((im) => { im.checked = hit; });
        if (hit && !matchedId) matchedId = g.id;
      });
      state.focusGroupId = matchedId;
      state.filter = "all";
    }
    state.groups = fresh;
    updateHeaderStats();
    updateFilterButtons();
    renderGroupList();
    updateFooterSummary();

    // Always run session API sync on /c/<id>, /library, /images, or whenever image groups exist,
    // even if initial DOM scan returned 0 groups (SPA navigation / virtualized turns / DOM drift) (#221).
    const mySeq = ++enrichSeq;
    const convId = extractConversationIdFromUrl(location.href);
    const isLibraryPath = /\/(?:library|images)(?:\/|$|\?)/i.test(location.pathname || "");
    const shouldSyncApi = Boolean(convId || isLibraryPath || fresh.some((g) => g.kind === "image_group"));
    if (shouldSyncApi) {
      state.syncing = true;
      if (subEl) subEl.textContent += " · 正在同步会话数据…";
      if (!fresh.length) renderGroupList();
      void enrichGroupsFromChatGPTAPI(fresh, mySeq).finally(() => {
        if (mySeq === enrichSeq) {
          state.syncing = false;
          updateHeaderStats();
          updateFilterButtons();
          renderGroupList();
          updateFooterSummary();
        }
      });
    } else {
      state.syncing = false;
      state.lastDiag = `turns=${getTurnNodes(document).length}, imgs=${document.querySelectorAll("main img").length}, path=${location.pathname}`;
      if (!fresh.length) renderGroupList();
    }
  }

  function openBatchPicker(opts = {}) {
    ensureShadowUI();
    rescanAndRender(opts);
    backdropEl.hidden = false;
  }

  function closeBatchPicker() {
    if (backdropEl) backdropEl.hidden = true;
  }

  async function runBatchImport({ onlyFailed = false } = {}) {
    if (state.importing) return;
    const targetGroups = state.groups.filter((g) => {
      if (!g.checked) return false;
      if (onlyFailed && g.status !== "error") return false;
      if (g.kind === "image_group") return g.images.some((im) => im.checked && !im.imported);
      return !g.imported && Boolean(cleanText(g.prompt));
    });
    if (!targetGroups.length) return;

    // Build flat task queue while tracking group-level results
    const tasks = [];
    for (const g of targetGroups) {
      if (g.kind === "image_group") {
        const imgs = g.images.filter((im) => im.checked && !im.imported);
        imgs.forEach((im, idx) => {
          tasks.push({ group: g, img: im, imgIndex: idx, imgTotal: imgs.length });
        });
      } else {
        tasks.push({ group: g, img: null, imgIndex: 0, imgTotal: 0 });
      }
    }

    state.importing = true;
    const tags = parseTagInput(state.commonTags);
    const folder = state.folder.trim();
    const autoOrganize = state.autoOrganize;

    const groupStats = new Map();
    targetGroups.forEach((g) => {
      g.status = "busy";
      g.statusText = "等待录入…";
      groupStats.set(g.id, { ok: 0, fail: 0, lastErr: "" });
    });

    if (progressTrackEl) progressTrackEl.hidden = false;
    if (progressBarEl) progressBarEl.style.width = "0%";
    renderGroupList();
    updateFooterSummary();

    let okCount = 0;
    let failCount = 0;

    for (let i = 0; i < tasks.length; i++) {
      const { group, img, imgIndex, imgTotal } = tasks[i];
      const gs = groupStats.get(group.id);
      group.status = "busy";
      group.statusText = imgTotal > 1 ? `抓取第 ${imgIndex + 1}/${imgTotal} 张…` : "抓取入库中…";
      if (summaryEl) summaryEl.textContent = `正在录入 ${i + 1} / ${tasks.length}…`;
      renderGroupList();

      let imageDataUrl = "";
      if (img) {
        imageDataUrl = await captureImageDataUrl(img);
      }
      const baseTitle = String(group.title || "").trim() || deriveTitle(group.prompt, "ChatGPT 灵感");
      const finalTitle = imgTotal > 1 ? `${baseTitle} (${imgIndex + 1}/${imgTotal})` : baseTitle;
      const promptText = cleanText(group.prompt);

      try {
        const res = await sendClipPayload({
          title: finalTitle,
          imageUrl: img?.url || "",
          imageDataUrl,
          prompt: promptText,
          rawText: promptText,
          sourceUrl: group.sourceUrl || location.href,
          sourceAuthor: "ChatGPT",
          sourceChannel: "chatgpt",
          tags,
          folder,
          autoOrganize,
        });
        if (res?.ok) {
          okCount++;
          gs.ok++;
          if (img) {
            img.imported = true;
          } else {
            group.imported = true;
          }
        } else {
          failCount++;
          gs.fail++;
          gs.lastErr = res?.error || "入库失败";
        }
      } catch (err) {
        failCount++;
        gs.fail++;
        gs.lastErr = err?.message || "扩展通信异常";
      }

      if (progressBarEl) {
        progressBarEl.style.width = `${Math.round(((i + 1) / tasks.length) * 100)}%`;
      }

      // Finalize group pill once all tasks for this group have finished.
      // Keep the user's checkboxes checked (#227); imported items are tracked via `imported`
      // so they won't be duplicated on subsequent imports and footer shows success instead of "请至少勾选".
      const doneForGroup = gs.ok + gs.fail;
      const expectedForGroup = imgTotal > 0 ? imgTotal : 1;
      if (doneForGroup >= expectedForGroup) {
        if (gs.fail === 0) {
          group.status = "done";
          const totalDone = group.kind === "image_group"
            ? group.images.filter((im) => im.imported).length
            : 1;
          group.statusText = totalDone > 1 ? `✓ 已入库 ${totalDone} 张` : "✓ 已入库";
        } else if (gs.ok > 0) {
          group.status = "error";
          group.statusText = `成功 ${gs.ok} / 失败 ${gs.fail}`;
        } else {
          group.status = "error";
          group.statusText = gs.lastErr.slice(0, 24) || "录入失败";
        }
      }
    }

    state.importing = false;
    renderGroupList();
    updateFooterSummary();

    if (failCount === 0) {
      showToast(`✓ 已批量录入 ${okCount} 条 ChatGPT 灵感到手绘风！`);
    } else if (okCount > 0) {
      showToast(`已录入 ${okCount} 条，${failCount} 条失败（可点「重试失败项」）`, true);
    } else {
      showToast(`批量录入失败（${failCount} 条），请检查手绘风客户端是否已启动并配对`, true);
    }
  }

  // ---------- Inline Quick Button on ChatGPT Assistant Turns ----------

  function attachInlineTurnButtons() {
    const turns = getTurnNodes(document);
    for (const t of turns) {
      if (t.role !== "assistant") continue;
      if (t.el.getAttribute(TURN_MARK) === "1") continue;
      const imgs = extractDeduplicatedImages(t.contentEl);
      if (!imgs.length) continue;

      t.el.setAttribute(TURN_MARK, "1");
      const wrap = document.createElement("div");
      wrap.setAttribute("data-handraw-cgpt-ui", "1");
      wrap.className = "handraw-cgpt-inline-bar";

      const btn = document.createElement("button");
      btn.type = "button";
      btn.className = "handraw-cgpt-inline-btn";
      btn.append(createClipperIconEl("handraw-cgpt-inline-ico"), document.createTextNode("收入灵感库"));
      btn.title = "打开批量面板并定位到此组提示词与图片";
      btn.addEventListener("click", (ev) => {
        ev.preventDefault();
        ev.stopPropagation();
        openBatchPicker({ onlyTurnEl: t.el });
      });

      wrap.appendChild(btn);
      t.el.appendChild(wrap);
    }
  }

  let scanTimer = null;
  function scheduleRefresh() {
    if (scanTimer) return;
    scanTimer = setTimeout(() => {
      scanTimer = null;
      ensureShadowUI();
      attachInlineTurnButtons();
    }, 450);
  }

  if (typeof chrome !== "undefined" && chrome.runtime?.onMessage) {
    chrome.runtime.onMessage.addListener((msg, _sender, sendResponse) => {
      if (msg?.type === "openChatGPTBatchPicker") {
        openBatchPicker();
        sendResponse({ ok: true, count: state.groups.length });
        return true;
      }
      return false;
    });
  }

  // Expose helper hooks for automated testing & debugging
  window.__HANDRAW_CHATGPT_CLIPPER__ = {
    scanChatGPTPage,
    openBatchPicker,
    closeBatchPicker,
    canonicalImageKey,
    extractFileIdFromUrl,
    normalizeFileId,
    parseConversationMapping,
    dedupeGroups,
    getState: () => state,
  };

  if (document.body) {
    ensureShadowUI();
    scheduleRefresh();
    const obs = new MutationObserver(() => scheduleRefresh());
    obs.observe(document.body, { childList: true, subtree: true });
  }
})();
