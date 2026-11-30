// 灵动岛前端：轮询 geoclash 状态并渲染；悬停展开、离开收起。
// 节点名、分组名来自订阅，属于不可信输入，渲染时一律使用 textContent，不拼接 HTML。
import { Call, Events } from "/wails/runtime.js";

const SERVICE = "main.IslandService";
/** Go 端在 macOS 上检测到鼠标进入 / 离开岛时发出的事件（见 service.go watchHover）。 */
const HOVER_EVENT = "island:hover";
/** Go 端在屏幕参数变化、布局更新后发出的事件（见 service.go relayout）。 */
const LAYOUT_EVENT = "island:layout";
const POLL_BUSY_MS = 1000;
const POLL_IDLE_MS = 2000;
const COLLAPSE_DELAY_MS = 300;
const MORPH_MS = 280;
const FLASH_MS = 4000;
/** 延迟超过该值时以警示色显示。 */
const SLOW_DELAY_MS = 1000;
const HISTORY_SLOTS = 12; // 与 geoclash 保留的出口实测记录条数一致（internal/app/exit.go exitHistorySize）
/**
 * 常见网络错误到简短说明的映射；完整错误放在悬停提示里。
 * 按顺序匹配，先命中者优先：DNS 错误常包装超时 / 拒绝等底层错误，须排在前面。
 */
const ERROR_HINTS = [
  [/dns resolve failed|no such host|couldn't find ip/i, "DNS 解析失败"],
  [/deadline exceeded|timeout|timed out/i, "请求超时"],
  [/connection refused/i, "连接被拒绝"],
  [/connection reset|broken pipe|\bEOF\b/i, "连接被中断"],
];
/** 可手动固定成员、也可恢复自动选择的分组类型。 */
const FIXABLE_TYPES = new Set(["URLTest", "Fallback"]);

/**
 * @typedef {{name: string, type: string, now: string, fixed?: string, all: string[]}} GroupState
 * @typedef {{at: string, node: string, known: boolean, ip?: string, countryName?: string, city?: string,
 *   error?: string, delay: number, delayError?: string, ipChanged: boolean}} ExitSample
 * @typedef {{running: boolean, done: number, total: number,
 *   round: {start: string, end: string, ok: number, failed: number},
 *   exit: {enabled: boolean, chain: {mode: string, path: string[] | null, end: string},
 *     selector?: GroupState, group?: GroupState, checking: boolean, error?: string, history: ExitSample[]},
 *   groupNodes: Record<string, number>, clashError?: string, notices?: string[]}} IslandState
 */

const $ = (id) => /** @type {HTMLElement} */ (document.getElementById(id));
const island = $("island");

/** @type {IslandState | null} */
let state = null;
let offlineReason = "";
let hovering = false;
let expanded = false;
let collapseTimer = 0;
let flashTimer = 0;
let lastSeenCheck = "";
let wasRunning = false;
let layoutKey = "";
/** 用户正在操作节点下拉框（按下鼠标到选定或失焦）。不能用焦点判断：WebKit 会自动把焦点交给下拉框。 */
let picking = false;
/** Resize 请求序号，Go 端据此丢弃交错到达的过期请求。 */
let resizeSeq = 0;

/**
 * 调用绑定的 Go 服务方法。
 *
 * @param {string} method - IslandService 的方法名
 * @param {...unknown} args - 方法参数
 * @returns {Promise<any>} Go 方法的返回值；Go 返回 error 时 Promise 被拒绝
 */
function call(method, ...args) {
  return Call.ByName(`${SERVICE}.${method}`, ...args);
}

/**
 * 按布局设置收起尺寸与刘海屏的顶部避让高度。布局在窗口定位后才可用，因此每次轮询都检查一次。
 *
 * @returns {Promise<void>}
 */
async function applyLayout() {
  const layout = await call("Layout");
  const key = JSON.stringify(layout);
  if (key === layoutKey) return;
  layoutKey = key;
  // 窗口定位前 Go 端返回零值布局，此时保留原样
  if (!layout.collapsedWidth) return;
  const root = document.documentElement;
  root.classList.toggle("notch", layout.notch);
  const px = { "--collapsed-w": layout.collapsedWidth, "--collapsed-h": layout.collapsedHeight,
    "--expanded-w": layout.expandedWidth, "--expanded-h": layout.expandedHeight,
    "--notch-gap": layout.notchGap, "--top-inset": layout.topInset };
  for (const [name, value] of Object.entries(px)) root.style.setProperty(name, `${value}px`);
  if (!root.classList.contains("ready")) {
    void island.offsetWidth; // 读取布局以提交无过渡的初始尺寸，之后再开启过渡
    root.classList.add("ready");
  }
}

/**
 * 展开或收起。展开时先放大窗口再播放形变动画；收起时先播放动画再缩小窗口，
 * 窗口始终不小于岛本身，岛外区域不拦截点击。
 *
 * @param {boolean} open - true 展开，false 收起
 * @returns {Promise<void>}
 */
async function setExpanded(open) {
  if (open === expanded) return;
  expanded = open;
  if (open) {
    await call("Resize", true, ++resizeSeq);
    island.classList.add("expanded");
    return;
  }
  island.classList.remove("expanded");
  const seq = ++resizeSeq;
  await new Promise((resolve) => setTimeout(resolve, MORPH_MS));
  // 等待动画期间又展开了：本次收起已过期
  if (seq === resizeSeq) await call("Resize", false, seq);
}

/** 短暂展开，用于提示出口 IP 变化或一轮检测完成；用户悬停时不打断。 */
function flash() {
  if (hovering) return;
  clearTimeout(flashTimer);
  void setExpanded(true);
  flashTimer = setTimeout(() => {
    if (!hovering) void setExpanded(false);
  }, FLASH_MS);
}

/**
 * 返回相对时间描述，如「3 分钟前」。
 *
 * @param {string} iso - ISO 时间字符串
 * @returns {string}
 */
function ago(iso) {
  const sec = Math.max(0, Math.round((Date.now() - new Date(iso).getTime()) / 1000));
  if (sec < 60) return "刚刚";
  if (sec < 3600) return `${Math.floor(sec / 60)} 分钟前`;
  return `${Math.floor(sec / 3600)} 小时前`;
}

/**
 * 格式化为「MM-DD HH:mm」。
 *
 * @param {string} iso - ISO 时间字符串
 * @returns {string}
 */
function shortTime(iso) {
  const d = new Date(iso);
  const pad = (n) => String(n).padStart(2, "0");
  return `${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}`;
}

/**
 * 返回最近一次实测；末端节点已经变化（尚未重测）时返回 null。
 *
 * @param {IslandState} s
 * @returns {ExitSample | null}
 */
function latestCheck(s) {
  const last = s.exit.history.at(-1);
  const path = s.exit.chain.path ?? [];
  return last && last.node === path.at(-1) ? last : null;
}

/**
 * 返回当前节点最近一次成功的实测；没有时返回 null。最近一次实测失败时用它显示出口位置。
 *
 * @param {IslandState} s
 * @returns {ExitSample | null}
 */
function lastSuccess(s) {
  const leaf = (s.exit.chain.path ?? []).at(-1);
  return s.exit.history.findLast((c) => c.node === leaf && !c.error && c.countryName) ?? null;
}

/**
 * 把原始错误转换为简短说明；不属于常见网络错误时原样返回（显示时由 CSS 截断）。
 *
 * @param {string} message - 原始错误
 * @returns {string}
 */
function briefError(message) {
  const hit = ERROR_HINTS.find(([pattern]) => pattern.test(message));
  return hit ? hit[1] : message;
}

/**
 * 计算位置描述：展开时为「国家 · 城市」，收起时只显示国家（刘海屏左侧空间有限）。
 * 最近一次实测失败或节点切换后尚未实测时，沿用当前节点上一次成功实测的位置；失败由状态点与出口行提示。
 *
 * @param {IslandState} s
 * @param {ExitSample | null} last - 当前节点最近一次实测
 * @param {ExitSample | null} prev - 当前节点最近一次成功的实测
 * @param {boolean} withCity - 是否附带城市
 * @returns {string}
 */
function placeText(s, last, prev, withCity) {
  const chain = s.exit.chain;
  switch (chain.end) {
    case "direct":
      return "直连模式";
    case "builtin":
      return (chain.path ?? []).at(-1) ?? "内置策略";
    case "broken":
      return "选择链异常";
  }
  // 只在失败或尚未实测时回退，避免最近一次成功但缺少国家时显示旧国家、新 IP
  const sample = last?.countryName ? last : !last || last.error ? prev : null;
  if (sample) return withCity && sample.city ? `${sample.countryName} · ${sample.city}` : sample.countryName;
  return s.exit.selector?.now ?? "测量中…";
}

/**
 * 计算状态点的颜色类别。
 *
 * @param {IslandState | null} s
 * @param {ExitSample | null} last
 * @returns {"ok" | "busy" | "error"}
 */
function dotClass(s, last) {
  if (!s || s.exit.error || s.clashError) return "error";
  if (s.running || s.exit.checking) return "busy";
  // 出口监测关闭、尚未完成首次实测或非订阅节点（只能测延迟）时不视为异常
  return s.exit.enabled && last?.known && last.error ? "error" : "ok";
}

function renderBar(s, last, prev) {
  $("dot").className = `dot ${dotClass(s, last)}`;
  if (!s) {
    $("where").textContent = "geoclash 未运行";
    $("metric").textContent = "";
    return;
  }
  $("where").textContent = placeText(s, last, prev, false);
  if (s.running) {
    $("metric").textContent = `检测 ${s.done}/${s.total}`;
  } else {
    $("metric").textContent = last?.delay ? `${last.delay} ms` : "—";
  }
}

function renderExit(s, last, prev) {
  $("place").textContent = placeText(s, last, prev, true);
  const delay = $("delay");
  delay.textContent = last ? (last.delay ? `${last.delay} ms` : "测速失败") : "";
  delay.classList.toggle("bad", Boolean(last) && !last.delay);
  delay.classList.toggle("slow", Boolean(last?.delay) && last.delay > SLOW_DELAY_MS);
  $("node").textContent = (s.exit.chain.path ?? []).join(" → ");
  $("recheck").hidden = !s.exit.enabled;
  $("ip").title = last?.error ?? "";
  if (!s.exit.enabled) {
    $("ip").textContent = "出口监测已关闭（exit-check.interval 为 0）";
  } else if (!last) {
    $("ip").textContent = s.exit.checking ? "正在实测出口…" : "等待实测";
  } else if (!last.known) {
    $("ip").textContent = `${last.error} · ${ago(last.at)}`;
  } else if (last.error) {
    const previous = prev ? ` · 上次出口 ${prev.ip}` : "";
    $("ip").textContent = `实测失败：${briefError(last.error)} · ${ago(last.at)}${previous}`;
  } else {
    $("ip").textContent = `出口 ${last.ip} · ${ago(last.at)}`;
  }
  $("changed").hidden = !last?.ipChanged;
}

function renderHistory(s) {
  const box = $("history");
  box.replaceChildren();
  const items = s.exit.history.slice(-HISTORY_SLOTS);
  for (let i = 0; i < HISTORY_SLOTS; i++) {
    const cell = document.createElement("i");
    const c = items[i - (HISTORY_SLOTS - items.length)];
    if (c) {
      cell.className = c.error ? "error" : c.ipChanged ? "changed" : "ok";
      cell.title = `${shortTime(c.at)}  ${c.node}\n${c.error || `${c.ip} ${c.countryName ?? ""} ${c.city ?? ""}`}`;
    }
    box.append(cell);
  }
}

function renderProgress(s) {
  const box = $("progress");
  box.classList.toggle("idle", !s.running);
  if (s.running) {
    $("fill").style.width = s.total ? `${(s.done / s.total) * 100}%` : "0";
    $("progress-text").textContent = `检测中 ${s.done} / ${s.total}`;
  } else if (s.round.start && !s.round.start.startsWith("0001")) {
    $("progress-text").textContent = `上一轮 ${shortTime(s.round.start)} · 成功 ${s.round.ok} · 失败 ${s.round.failed}`;
  } else {
    $("progress-text").textContent = "尚未完成检测";
  }
}

function renderCountries(s) {
  const box = $("countries");
  box.replaceChildren();
  const sel = s.exit.selector;
  if (!sel) return;
  for (const name of sel.all) {
    const b = document.createElement("button");
    const count = s.groupNodes[name];
    b.textContent = count === undefined ? name : `${name} ${count}`;
    b.classList.toggle("active", name === sel.now);
    b.addEventListener("click", () => void act(() => call("Select", sel.name, name)));
    box.append(b);
  }
}

function renderMembers(s) {
  const select = /** @type {HTMLSelectElement} */ ($("members"));
  // 用户正在选择时不重建选项，避免打断选择
  if (picking) return;
  const group = s.exit.group;
  select.replaceChildren();
  select.hidden = !group || group.name === s.exit.selector?.name;
  if (select.hidden) return;
  const fixable = FIXABLE_TYPES.has(group.type);
  if (fixable) select.append(new Option(`自动选择（当前 ${group.now}）`, ""));
  for (const name of group.all) select.append(new Option(name, name));
  select.value = fixable ? group.fixed ?? "" : group.now;
  select.dataset.group = group.name;
}

function renderWarn(s) {
  const text = s.clashError || s.exit.error || s.notices?.[0] || "";
  $("warn").textContent = text;
  $("warn").hidden = !text;
}

/** 根据最新状态重绘整个岛。 */
function render() {
  const s = state;
  const last = s ? latestCheck(s) : null;
  const prev = s ? lastSuccess(s) : null;
  renderBar(s, last, prev);
  if (!s) {
    $("place").textContent = "geoclash 未运行";
    $("ip").textContent = "—";
    $("ip").title = "";
    $("warn").textContent = offlineReason;
    $("warn").hidden = !offlineReason;
    return;
  }
  renderExit(s, last, prev);
  renderHistory(s);
  renderProgress(s);
  renderCountries(s);
  renderMembers(s);
  renderWarn(s);
}

/**
 * 检测需要提示的变化：新的实测结果显示出口 IP 变化，或一轮检测刚刚结束。
 *
 * @param {IslandState} s
 */
function detectActivity(s) {
  const last = s.exit.history.at(-1);
  if (last && last.at !== lastSeenCheck) {
    if (lastSeenCheck && last.ipChanged) flash();
    lastSeenCheck = last.at;
  }
  if (wasRunning && !s.running) flash();
  wasRunning = s.running;
}

/**
 * 执行一个操作（切换、重测等），期间禁用按钮，完成后立即刷新状态。
 *
 * @param {() => Promise<unknown>} op - 要执行的操作
 * @returns {Promise<void>}
 */
async function act(op) {
  const buttons = island.querySelectorAll("button, select");
  buttons.forEach((b) => (b.disabled = true));
  try {
    await op();
  } catch (e) {
    $("warn").textContent = e instanceof Error ? e.message : String(e);
    $("warn").hidden = false;
  } finally {
    buttons.forEach((b) => (b.disabled = false));
  }
  await poll();
}

/**
 * 拉取一次状态并重绘；geoclash 未运行时显示离线状态。
 *
 * @returns {Promise<void>}
 */
async function poll() {
  try {
    await applyLayout();
    state = await call("State");
    offlineReason = "";
    detectActivity(state);
  } catch (e) {
    state = null;
    offlineReason = e instanceof Error ? e.message : String(e);
  }
  render();
}

/** 持续轮询：检测或实测进行中时加快频率。 */
async function loop() {
  await poll();
  const busy = state && (state.running || state.exit.checking);
  setTimeout(loop, busy ? POLL_BUSY_MS : POLL_IDLE_MS);
}

/**
 * 鼠标进入或离开岛：进入时展开，离开后稍等再收起（下拉框选择期间不收起）。
 * 悬停信号来自 mouseenter / mouseleave（Windows、Linux）或 Go 端的 HOVER_EVENT（macOS）。
 *
 * @param {boolean} inside - 鼠标是否在岛内
 */
function setHover(inside) {
  if (inside === hovering) return;
  hovering = inside;
  clearTimeout(collapseTimer);
  if (inside) {
    clearTimeout(flashTimer);
    void setExpanded(true);
    return;
  }
  collapseTimer = setTimeout(() => {
    if (!hovering && !picking) void setExpanded(false);
  }, COLLAPSE_DELAY_MS);
}

island.addEventListener("mouseenter", () => setHover(true));
island.addEventListener("mouseleave", () => setHover(false));
Events.On(HOVER_EVENT, (ev) => setHover(Boolean(ev.data)));
// 读取失败时由下一次轮询中的 applyLayout 重试
Events.On(LAYOUT_EVENT, () => applyLayout().catch(() => {}));
$("members").addEventListener("mousedown", () => {
  picking = true;
});
$("members").addEventListener("change", (ev) => {
  const select = /** @type {HTMLSelectElement} */ (ev.target);
  picking = false;
  select.blur();
  void act(() => call("Select", select.dataset.group, select.value));
});
$("members").addEventListener("blur", () => {
  picking = false;
  if (!hovering) void setExpanded(false);
});
$("recheck").addEventListener("click", () => void act(() => call("Recheck")));
$("refresh").addEventListener("click", () => void act(() => call("Refresh")));
$("status").addEventListener("click", () => void act(() => call("OpenStatusPage")));

document.documentElement.style.setProperty("--morph-ms", `${MORPH_MS}ms`);
$("history").title = `最近 ${HISTORY_SLOTS} 次出口实测`;
void loop();
