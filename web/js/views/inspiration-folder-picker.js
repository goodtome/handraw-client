import { api, el, showStackedModal, toast } from "../api.js";

const LAST_FOLDER_KEY = "handraw_last_insp_folder";
const RESERVED_FOLDER_NAMES = new Set(["全部", "未分组", "__ungrouped__", "__new__"]);
const FOLDER_PRESETS = ["小红书封面", "公众号配图", "电商主图", "品牌提案", "待出图参考", "配色灵感"];

export function isValidInspirationFolderName(name) {
  const clean = String(name || "").trim();
  return Boolean(clean) && !RESERVED_FOLDER_NAMES.has(clean);
}

export function getLastInspirationFolder() {
  try {
    const v = localStorage.getItem(LAST_FOLDER_KEY) || "";
    return isValidInspirationFolderName(v) ? v : "";
  } catch {
    return "";
  }
}

export function rememberInspirationFolder(name) {
  const clean = String(name || "").trim();
  if (!isValidInspirationFolderName(clean)) return;
  try {
    localStorage.setItem(LAST_FOLDER_KEY, clean);
  } catch {}
}

export async function loadInspirationFolders() {
  const res = await api("GET", "/api/inspirations?limit=1").catch(() => ({}));
  const raw = Array.isArray(res?.folders) && res.folders.length
    ? res.folders
    : (Array.isArray(res?.folderItems) ? res.folderItems.map((x) => x?.name) : []);
  const out = [];
  const seen = new Set();
  for (const item of raw) {
    const clean = String(item || "").trim();
    if (!isValidInspirationFolderName(clean) || seen.has(clean)) continue;
    seen.add(clean);
    out.push(clean);
  }
  return out;
}

export async function ensureInspirationFolder(name) {
  const clean = String(name || "").trim();
  if (!isValidInspirationFolderName(clean)) {
    throw new Error("请输入有效的分组名称（不能使用「全部」或「未分组」）");
  }
  try {
    await api("POST", "/api/inspirations/folders", { name: clean });
  } catch (err) {
    if (!/已存在/.test(String(err?.message || ""))) {
      throw err;
    }
  }
  rememberInspirationFolder(clean);
  return clean;
}

/**
 * Opens a stacked modal requiring the user to pick an existing folder or create
 * a new one before collecting an inspiration item. Resolves with the chosen
 * folder name, or null if cancelled.
 */
export async function pickInspirationFolderModal(opts = {}) {
  const folders = Array.isArray(opts.folders)
    ? opts.folders.map((x) => String(x || "").trim()).filter(isValidInspirationFolderName)
    : await loadInspirationFolders();
  const lastUsed = getLastInspirationFolder();

  return new Promise((resolve) => {
    let settled = false;
    let busy = false;
    let dlg = null;

    const finish = (val) => {
      if (settled) return;
      settled = true;
      if (val) rememberInspirationFolder(val);
      resolve(val || null);
    };

    const pickExisting = (folderName) => {
      if (busy) return;
      finish(folderName);
      dlg?._closeSelf?.();
    };

    const newIn = el("input", {
      type: "text",
      class: "input",
      placeholder: folders.length ? "或输入新分组名称（如：小红书封面）" : "输入新分组名称（如：小红书封面）",
      "aria-label": "新分组名称",
      style: { flex: "1", minWidth: "180px" },
    });

    const createBtn = el("button", {
      type: "button",
      class: "btn btn-primary btn-sm",
      onClick: async () => {
        if (busy) return;
        const name = newIn.value.trim();
        if (!isValidInspirationFolderName(name)) {
          toast("请先输入有效的新分组名称（不能使用「未分组」或「全部」）");
          newIn.focus();
          return;
        }
        busy = true;
        createBtn.disabled = true;
        createBtn.textContent = "创建中…";
        try {
          const created = await ensureInspirationFolder(name);
          finish(created);
          dlg?._closeSelf?.();
        } catch (err) {
          busy = false;
          createBtn.disabled = false;
          createBtn.textContent = "新建并收录";
          toast(err?.message || "创建分组失败");
        }
      },
    }, "新建并收录");

    newIn.addEventListener("keydown", (e) => {
      if (e.key === "Enter") {
        e.preventDefault();
        createBtn.click();
      }
    });

    const body = el("div", { class: "col", style: { gap: "12px", minWidth: "340px", maxWidth: "460px" } },
      el("p", { class: "muted", style: { margin: 0, fontSize: "13px" } },
        opts.subtitle || "收录到灵感库需归入一个分组（「未分组」仅作兜底类目）。"
      ),
      folders.length
        ? el("div", { class: "col", style: { gap: "6px" } },
            el("span", { class: "muted", style: { fontSize: "12px" } }, "点击已有分组直接收录："),
            el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap" } },
              ...folders.map((f) => el("button", {
                type: "button",
                class: `btn btn-sm${f === lastUsed ? " btn-primary" : ""}`,
                dataset: { inspFolderPick: f },
                onClick: () => pickExisting(f),
              }, f === lastUsed ? `${f}（上次）` : f))
            )
          )
        : el("div", { class: "col", style: { gap: "6px" } },
            el("span", { class: "muted", style: { fontSize: "12px" } }, "暂无自定义分组，可点选常用分组或新建："),
            el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap" } },
              ...FOLDER_PRESETS.map((preset) => el("button", {
                type: "button",
                class: "btn btn-sm",
                onClick: async () => {
                  if (busy) return;
                  newIn.value = preset;
                  createBtn.click();
                },
              }, `＋ ${preset}`))
            )
          ),
      el("div", { class: "row", style: { gap: "8px", alignItems: "center" } },
        newIn,
        createBtn
      )
    );

    const cancelBtn = el("button", {
      type: "button",
      class: "btn btn-sm",
      onClick: () => {
        finish(null);
        dlg?._closeSelf?.();
      },
    }, "取消");

    dlg = showStackedModal(opts.title || "选择灵感库分组", body, [cancelBtn], {
      onClose: () => finish(null),
    });
    if (!folders.length) {
      requestAnimationFrame(() => newIn.focus());
    }
  });
}
