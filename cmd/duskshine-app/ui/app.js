const go = () => window.go.main.App;
const $ = (id) => document.getElementById(id);
let state = {}, devices = [], timer = null, picked = {};
let loaded = false; // the first device list has arrived
let connecting = null, stage = ""; // ip of the computer we're connecting to, and how far along it is

// The UI is written in English; es.js maps each string to Spanish. A new
// language is one more file like it.
const langs = { es: window.ES };
const lang = localStorage.lang || (navigator.language || "en").slice(0, 2);
const t = (s) => (langs[lang] && langs[lang][s]) || s;
function translatePage() {
  document.documentElement.lang = langs[lang] ? lang : "en";
  const w = document.createTreeWalker(document.body, NodeFilter.SHOW_TEXT);
  while (w.nextNode()) {
    const s = w.currentNode.data.trim();
    if (s) w.currentNode.data = w.currentNode.data.replace(s, () => t(s));
  }
  for (const a of ["title", "placeholder", "aria-label"])
    document.querySelectorAll(`[${a}]`).forEach((e) => e.setAttribute(a, t(e.getAttribute(a))));
}

const monitorSVG = '<svg viewBox="0 0 24 24"><rect x="3" y="4" width="18" height="12" rx="2"/><path d="M8 20h8M12 16v4"/></svg>';
const phoneSVG = '<svg viewBox="0 0 24 24"><rect x="7" y="3" width="10" height="18" rx="2"/><path d="M11 18h2"/></svg>';
const osName = { windows: "Windows", linux: "Linux", android: "Android", macOS: "macOS", darwin: "macOS", iOS: "iOS" };

function toast(msg, bad) {
  const el = $("toast");
  el.textContent = msg;
  el.className = "toast" + (bad ? " bad" : "");
  el.hidden = false;
  clearTimeout(el._h);
  el._h = setTimeout(() => (el.hidden = true), bad ? 7000 : 3000);
}

// Go's network errors mean nothing to most people; the raw text stays in the log
function errText(e) {
  const s = String(e && e.message ? e.message : e);
  if (/deadline exceeded|timeout|refused|unreachable|no route|reset by peer/i.test(s)) return t("No answer. Check that it is on and connected to the internet.");
  if (/no such host|lookup /i.test(s)) return t("That server doesn't exist, or you're offline.");
  return t(s);
}

async function load() {
  state = await go().State();
  $("login").hidden = state.loggedIn;
  $("main").hidden = !state.loggedIn;
  if (!state.loggedIn) {
    $("l-server").value = $("l-server").value || state.defaultServer;
    clearInterval(timer); timer = null; loaded = false; devices = [];
    return;
  }
  $("avatar").textContent = state.email[0] || "?";
  $("avatar").title = state.email;
  $("s-email").textContent = state.email;
  $("s-server").textContent = state.server;
  $("s-name").textContent = state.name;
  $("s-log").textContent = state.logPath || "";
  $("s-version").textContent = state.version;
  $("tp-name").textContent = state.name + " " + t("(this computer)");
  $("host-toggle").checked = $("s-host").checked = state.hosting || state.hostBusy;
  $("host-toggle").disabled = $("s-host").disabled = !state.ready || state.hostBusy || !(state.hasSunshine || state.hosting);
  $("get-sunshine").hidden = state.hasSunshine || state.hosting;
  const sub = $("tp-sub");
  const [txt, cls] = state.hostError ? [errText(state.hostError), " bad"]
    : state.hostBusy ? [t("Starting…"), ""]
    : state.hosting ? [t("Hosting is on: your other computers can connect here"), " on"]
    : !state.hasSunshine ? [t("Install Sunshine to connect to this computer from others"), ""]
    : [t("Hosting is off"), ""];
  sub.textContent = txt; sub.className = "tp-sub" + cls;
  $("s-hosterr").hidden = !state.hostError;
  $("s-hosterr").textContent = errText(state.hostError);

  if (state.error) banner(t("Couldn't connect: ") + errText(state.error), t("Try again"), () => go().Retry().catch(() => {}), true);
  else if (!state.ready) banner(t("Connecting…"));
  else if (!state.hasMoonlight) banner(t("Install Moonlight to connect to your computers from here."), t("Get Moonlight"),
    () => window.runtime.BrowserOpenURL("https://github.com/moonlight-stream/moonlight-qt/releases/latest"));
  else banner("");

  renderSettings();
  render();
  if (!timer) { refresh(); timer = setInterval(refresh, 5000); }
}

function banner(text, action, onclick, bad) {
  const b = $("banner");
  b.className = "banner" + (bad ? " bad" : "");
  b.hidden = !text;
  b.textContent = text;
  if (!action) return;
  const a = document.createElement("button");
  a.className = "btn ghost"; a.textContent = action;
  a.onclick = () => { a.disabled = true; onclick(); setTimeout(() => (a.disabled = false), 2000); };
  b.append(a);
}

// The screen we're on, first in the list so the sharpest choice is easy to find
const here = Math.round(screen.width * devicePixelRatio) + "x" + Math.round(screen.height * devicePixelRatio);
const resolutions = [...new Set(["1280x720", "1920x1080", "2560x1440", "3840x2160", here])]
  .sort((a, b) => parseInt(a) - parseInt(b)).map((r) => [r, r.replace("x", " × ") + (r === here ? " " + t("(this screen)") : "")]);
// [key, label, hint, options]; without options it's one of Moonlight's on/off flags
const clientGroups = [
  ["Video", [
    ["resolution", "Resolution", "", resolutions],
    ["fps", "Frame rate", "", [30, 60, 75, 90, 120, 144, 165, 180, 240].map((f) => [f, f + " fps"])],
    ["bitrate", "Bitrate", "Higher looks better but needs a faster connection on both ends.", [5, 10, 15, 20, 30, 40, 50, 80, 100, 150].map((b) => [b * 1000, b + " Mbps"])],
    ["codec", "Codec", "Automatic picks the best one both computers support.", [["auto", "Automatic"], ["H.264", "H.264"], ["HEVC", "HEVC (H.265)"], ["AV1", "AV1"]]],
    ["decoder", "Decoder", "Try Software if the picture looks corrupted with Hardware.", [["auto", "Automatic"], ["hardware", "Hardware"], ["software", "Software"]]],
    ["hdr", "HDR", "Both computers need to support it."],
    ["yuv444", "Full color (4:4:4)", "Sharper small text. Uses more bitrate, and not every graphics card supports it."],
  ]],
  ["Window", [
    ["display_mode", "Window mode", "", [["borderless", "Borderless"], ["fullscreen", "Fullscreen"], ["windowed", "Windowed"]]],
    ["vsync", "V-Sync", "Avoids tearing. Turn it off for the lowest latency."],
    ["frame-pacing", "Frame pacing", "Smoother, at the cost of a little latency."],
    ["performance-overlay", "Statistics on screen", "Also Ctrl+Alt+Shift+S while streaming."],
    ["keep-awake", "Keep the screen on", ""],
  ]],
  ["Audio", [
    ["audio", "Channels", "", [["stereo", "Stereo"], ["5.1-surround", "5.1"], ["7.1-surround", "7.1"]]],
    ["audio-on-host", "Also play sound on the other computer", ""],
    ["mute-on-focus-loss", "Mute when the window loses focus", ""],
  ]],
  ["Mouse and keyboard", [
    ["absolute-mouse", "Remote desktop mouse", "On for work. Off for games that turn the camera with the mouse."],
    ["system_keys", "System shortcuts", "Send Alt+Tab, Win and so on to the other computer.", [["never", "Never"], ["fullscreen", "In fullscreen"], ["always", "Always"]]],
    ["mouse-buttons-swap", "Swap mouse buttons", ""],
    ["reverse-scroll-direction", "Reverse scrolling", ""],
  ]],
  ["Controllers", [
    ["multi-controller", "Multiple controllers", "Turn it off if a game sees one controller twice."],
    ["swap-gamepad-buttons", "Nintendo button layout", "Swaps A/B and X/Y."],
    ["background-gamepad", "Controller in the background", "Keeps working while the window isn't focused."],
  ]],
  ["On the other computer", [
    ["game-optimization", "Match its resolution to the stream", "Only on Windows computers."],
    ["quit-after", "Close the app when you disconnect", "Off leaves it running so you can come back to it."],
  ]],
];
// options with a third element only exist on that OS
const thisOS = /win/i.test(navigator.platform) ? "windows" : "linux";
const hostSelects = [
  ["encoder", "Encoder", "What compresses the video. Automatic picks your graphics card.", [["nvenc", "NVIDIA NVENC"], ["vaapi", "VA-API (AMD/Intel)", "linux"], ["amdvce", "AMD AMF", "windows"], ["quicksync", "Intel QuickSync", "windows"], ["software", "Software (CPU)"]]],
  ["capture", "Capture", "How the screen is read. Automatic is almost always right.", [["kms", "KMS", "linux"], ["wlr", "wlroots", "linux"], ["portal", "XDG portal", "linux"], ["x11", "X11", "linux"], ["nvfbc", "NvFBC", "linux"], ["ddx", "Desktop Duplication", "windows"], ["wgc", "Windows Graphics Capture", "windows"]]],
];

function row(label, hint, control) {
  const r = document.createElement("div");
  r.className = "row";
  const box = document.createElement("div");
  box.className = "lbl";
  const l = document.createElement("span"); l.textContent = t(label); box.append(l);
  if (hint) { const h = document.createElement("small"); h.textContent = t(hint); box.append(h); }
  (control.tagName === "SELECT" ? control : control.querySelector("input") || document.createElement("i")).setAttribute("aria-label", t(label));
  r.append(box, control);
  return r;
}

function toggle(value, onchange) {
  const l = document.createElement("label"); l.className = "switch";
  const i = document.createElement("input"); i.type = "checkbox"; i.checked = value;
  i.onchange = () => onchange(i.checked);
  l.append(i, document.createElement("span"));
  return l;
}

function select(opts, value, onchange) {
  const sel = document.createElement("select");
  for (const [v, label, os] of opts) if (!os || os === thisOS || v === value) sel.append(new Option(t(label), v));
  value = value == null ? "" : String(value);
  if (![...sel.options].some((o) => o.value === value)) sel.append(new Option(value, value)); // set by hand in config.json
  sel.value = value;
  sel.onchange = () => { onchange(sel.value); sel.blur(); };
  return sel;
}

function group(box, title) {
  const g = document.createElement("div"); g.className = "group";
  const h = document.createElement("h3"); h.textContent = t(title); g.append(h);
  box.append(g);
  return g;
}

function renderSettings() {
  if (document.activeElement && document.activeElement.closest && document.activeElement.closest("#stream-opts, #host-opts")) return;
  const sp = structuredClone(state.stream);
  const box = $("stream-opts"); box.innerHTML = "";
  const saveS = () => go().SaveStream(sp).then(() => toast(t("Saved")), (e) => toast(errText(e), true));
  for (const [title, items] of clientGroups) {
    const g = group(box, title);
    for (const [k, label, hint, opts] of items)
      g.append(row(label, hint, opts
        ? select(opts, sp[k], (v) => { sp[k] = typeof sp[k] === "number" ? Number(v) : v; saveS(); })
        : toggle(sp.toggles[k], (v) => { sp.toggles[k] = v; saveS(); })));
  }

  const hp = Object.assign({}, state.hostPrefs);
  const hb = $("host-opts"); hb.innerHTML = "";
  const saveH = () => go().SaveHostPrefs(hp).then(() => toast(t(state.hosting ? "Saved, Sunshine restarted" : "Saved")), (e) => toast(errText(e), true));
  const g = group(hb, "Screen and capture");
  // on automatic, say what Sunshine ended up choosing
  const auto = (now) => ["", t("Automatic") + (now ? " (" + now + ")" : "")];
  const names = Object.fromEntries((state.displays || []).map((d) => [d.id, d.name]));
  g.append(row("Display", state.hosting ? "The one your other computers see. They can also switch it when they connect." : "Turn on Hosting to list your displays.",
    select([auto(!hp.display && names[state.active.display]), ...Object.entries(names)], hp.display, (v) => { hp.display = v; saveH(); })));
  for (const [k, label, hint, opts] of hostSelects) {
    const used = state.active[k], known = opts.find(([v]) => v === used);
    g.append(row(label, hint, select([auto(!hp[k] && (known ? known[1] : used)), ...opts], hp[k], (v) => { hp[k] = v; saveH(); })));
  }
  if (state.panel) {
    const a = group(hb, "Advanced");
    const btn = (label, fn) => { const b = document.createElement("button"); b.className = "btn ghost"; b.textContent = t(label); b.onclick = fn; return b; };
    a.append(row("Sunshine panel", "Apps, audio, maximum bitrate and everything else.", btn("Open panel", () => window.runtime.BrowserOpenURL(state.panel.URL))));
    a.append(row("Panel password", t("The user is ") + state.panel.User, btn("Copy", () => copy(state.panel.Pass))));
  }
}

function copy(s) { return window.runtime.ClipboardSetText(s).then(() => toast(t("Copied"))); }

async function refresh() {
  if (!state.ready) return;
  try { devices = await go().Devices(); } catch (e) { return; }
  loaded = true;
  render();
}

// signal bars from round-trip time, like a phone's
function level(p) { return !p ? 0 : p.ms < 30 ? 4 : p.ms < 60 ? 3 : p.ms < 120 ? 2 : 1; }
function pathText(p) {
  if (!p) return t("No answer");
  return Math.round(p.ms) + " ms · " + (p.direct ? t("Direct") : t("Via relay") + (p.relay ? " (" + p.relay + ")" : ""));
}
function signal(p) {
  const s = document.createElement("span");
  s.className = "net";
  s.title = pathText(p);
  s.innerHTML = `<span class="sig l${level(p)}"><i></i><i></i><i></i><i></i></span>`;
  if (p) s.append(Math.round(p.ms) + " ms");
  return s;
}

// one floating menu shared by the cards and the avatar
function openMenu(anchor, items, side) {
  const m = $("menu");
  m.innerHTML = "";
  for (const it of items) {
    if (it.sep) { m.append(document.createElement("hr")); continue; }
    if (it.header) { const h = document.createElement("div"); h.className = "mh"; h.textContent = it.header; m.append(h); continue; }
    const b = document.createElement("button");
    b.className = "mi" + (it.danger ? " danger" : "") + (it.checked ? " checked" : "");
    b.textContent = it.label;
    b.disabled = !!it.disabled;
    b.setAttribute("role", it.checked === undefined ? "menuitem" : "menuitemradio");
    if (it.checked !== undefined) b.setAttribute("aria-checked", it.checked);
    b.onclick = (e) => { e.stopPropagation(); closeMenu(true); it.onclick && it.onclick(); };
    m.append(b);
  }
  m.hidden = false;
  m._from = anchor.id ? () => anchor : () => document.querySelector(`.pc[data-ip="${anchor.closest(".pc").dataset.ip}"] .more`); // cards get redrawn
  const first = m.querySelector(".mi:not(:disabled)"); if (first) first.focus();
  const r = anchor.getBoundingClientRect(), w = m.offsetWidth, h = m.offsetHeight;
  if (side === "right") { // beside the avatar, bottom-aligned
    m.style.left = r.right + 10 + "px";
    m.style.top = Math.max(8, r.bottom - h) + "px";
    return;
  }
  m.style.left = Math.max(8, Math.min(r.right - w, innerWidth - w - 8)) + "px";
  m.style.top = Math.max(8, Math.min(r.bottom + 6, innerHeight - h - 8)) + "px";
}
function closeMenu(refocus) {
  const m = $("menu");
  if (m.hidden) return;
  m.hidden = true;
  const from = refocus === true && m._from();
  if (from) from.focus();
}
document.addEventListener("click", closeMenu);
document.addEventListener("keydown", (e) => {
  if ($("menu").hidden) return;
  if (e.key === "Escape") closeMenu(true);
  const step = { ArrowDown: 1, ArrowUp: -1 }[e.key];
  if (!step) return;
  e.preventDefault();
  const items = [...$("menu").querySelectorAll(".mi:not(:disabled)")];
  items[(items.indexOf(document.activeElement) + step + items.length) % items.length].focus();
});

function displayOf(d) {
  if (!(d.hosting && d.displays && d.displays.length > 1)) return "";
  return picked[d.ip] || d.display || "";
}

const stageText = { "": "Connecting…", connecting: "Connecting…", pairing: "Pairing for the first time…", streaming: "In session" };

let drawn = "";
function render() {
  const q = $("search").value.trim().toLowerCase();
  const list = devices.filter((d) => d.name.toLowerCase().includes(q));
  $("loading").hidden = loaded || !state.ready;
  $("empty").hidden = !loaded || devices.length > 0;
  $("nomatch").hidden = !devices.length || list.length > 0;
  renderNet();
  // redrawing drops hover and focus, so only do it when something changed
  const now = JSON.stringify([list, picked, connecting, stage, state.hasMoonlight]);
  if (now === drawn) return;
  drawn = now;
  const f = document.activeElement, card0 = f && f.closest(".pc");
  const focus = card0 && `.pc[data-ip="${card0.dataset.ip}"] ${f.classList.contains("more") ? ".more" : ".go"}`;
  const grid = $("grid");
  grid.innerHTML = "";
  for (const d of list) {
    const busy = connecting === d.ip;
    const can = d.hosting && connecting === null && state.hasMoonlight;
    const cls = d.hosting ? "ready" : d.online ? "idle" : "off";
    const status = busy ? stageText[stage] : d.hosting ? "Ready to connect" : d.online ? "On, not hosting" : "Offline";
    const card = document.createElement("div");
    card.className = "pc " + cls + (busy ? " busy" : "");
    card.dataset.ip = d.ip;
    card.innerHTML = `<div class="thumb">${/android|ios/i.test(d.os) ? phoneSVG : monitorSVG}<span class="os"></span>
        <div class="over"><div class="stage" hidden></div><button class="btn go"></button></div></div>
      <div class="body"><div class="head"><div class="pc-name"></div><button class="more" aria-haspopup="menu">
        <svg viewBox="0 0 24 24"><circle cx="5" cy="12" r="1.6"/><circle cx="12" cy="12" r="1.6"/><circle cx="19" cy="12" r="1.6"/></svg></button></div>
        <div class="status"><span class="dot"></span><span class="st"></span></div><div class="disp-line" hidden></div></div>`;
    const el = (c) => card.querySelector(c);
    el(".os").textContent = osName[d.os] || d.os || "?";
    if (d.online) el(".thumb").append(signal(d.path));
    el(".pc-name").textContent = el(".pc-name").title = d.name;
    el(".st").textContent = t(status);
    if (d.hosting && d.displays && d.displays.length > 1) {
      const m = d.displays.find((x) => x.id === displayOf(d));
      el(".disp-line").textContent = t("Display: ") + (m ? m.name : t("Automatic"));
      el(".disp-line").hidden = false;
    }
    const cb = el(".go");
    if (busy) {
      el(".stage").textContent = t(stageText[stage]);
      el(".stage").hidden = false;
      cb.textContent = t(stage === "streaming" ? "Disconnect" : "Cancel");
      cb.onclick = () => { cb.disabled = true; go().HangUp(); };
    } else {
      cb.classList.add("primary");
      cb.textContent = t("Connect");
      cb.setAttribute("aria-label", t("Connect") + ": " + d.name);
      cb.disabled = !can;
      cb.onclick = () => connect(d);
      card.ondblclick = (e) => can && !e.target.closest("button") && connect(d);
    }
    el(".more").title = t("More options");
    el(".more").setAttribute("aria-label", t("More options") + ": " + d.name);
    el(".more").onclick = (e) => { e.stopPropagation(); openMenu(e.currentTarget, cardMenu(d)); };
    grid.append(card);
  }
  const back = focus && grid.querySelector(focus);
  if (back) back.focus();
}

function cardMenu(d) {
  const items = [connecting === d.ip
    ? { label: t(stage === "streaming" ? "Disconnect" : "Cancel"), onclick: () => go().HangUp() }
    : { label: t("Connect"), disabled: !d.hosting || connecting !== null || !state.hasMoonlight, onclick: () => connect(d) }];
  if (d.hosting && d.displays && d.displays.length > 1) {
    const cur = displayOf(d);
    const pick = (id) => () => { picked[d.ip] = id; render(); };
    items.push({ sep: true }, { header: t("Display") });
    for (const m of d.displays) items.push({ label: m.name, checked: cur === m.id, onclick: pick(m.id) });
  }
  items.push({ sep: true }, { header: d.online ? pathText(d.path) : t("Offline") },
    { label: t("Copy name"), onclick: () => copy(d.name) },
    { label: t("Copy address"), onclick: () => copy(d.ip) },
    { label: t("Remove on the website…"), danger: true, onclick: () => window.runtime.BrowserOpenURL(state.server + "/account") });
  return items;
}

async function renderNet() {
  if ($("tab-network").hidden || $("page-settings").hidden) return;
  try {
    const n = await go().Network();
    $("n-ip").textContent = n.ip || "—";
    $("n-relay").textContent = n.relay || "—";
  } catch (e) { $("n-ip").textContent = errText(e); }
  $("n-server").textContent = state.server;
  const box = $("n-peers"); box.innerHTML = "";
  if (!devices.length) box.append(row("No other computers yet", "", document.createElement("span")));
  for (const d of devices) {
    const r = document.createElement("div"); r.className = "row";
    const l = document.createElement("div"); l.className = "lbl";
    const n = document.createElement("span"); n.textContent = d.name;
    const sm = document.createElement("small"); sm.textContent = d.online ? pathText(d.path) : t("Offline");
    l.append(n, sm);
    r.append(l, d.online ? signal(d.path) : document.createElement("span"));
    box.append(r);
  }
}

async function connect(d) {
  connecting = d.ip; stage = ""; render();
  try { await go().Connect(d.ip, displayOf(d), ""); }
  catch (e) { toast(errText(e), true); }
  connecting = null; render(); refresh();
}

async function setHost(on) {
  try { await go().SetHosting(on); if (on) toast(t("Hosting is on")); }
  catch (e) { toast(errText(e), true); }
  load();
}

$("login-form").onsubmit = async (ev) => {
  ev.preventDefault();
  const btn = $("l-btn"), err = $("l-err");
  btn.disabled = true; btn.textContent = t("Signing in…"); err.hidden = true;
  try {
    await go().Login($("l-server").value, $("l-email").value, $("l-pass").value);
    $("l-pass").value = "";
    await load();
  } catch (e) {
    err.textContent = errText(e); err.hidden = false;
  }
  btn.disabled = false; btn.textContent = t("Sign in");
};
$("l-signup").onclick = (ev) => { ev.preventDefault(); window.runtime.BrowserOpenURL(($("l-server").value.trim() || state.defaultServer).replace(/\/+$/, "") + "/signup"); };
$("s-portal").onclick = () => window.runtime.BrowserOpenURL(state.server + "/account");
// signing out also stops hosting and drops this computer from the account, so ask
const askSignOut = (anchor, side) => openMenu(anchor, [
  { header: t("Removes this computer from your account") }, { sep: true },
  { label: t("Sign out"), danger: true, onclick: () => go().Logout().catch((e) => toast(errText(e), true)).then(load) },
  { label: t("Cancel") },
], side);
$("s-logout").onclick = (e) => { e.stopPropagation(); askSignOut(e.currentTarget); };
$("s-reset").onclick = () => go().SaveStream({}).then(load).then(() => toast(t("Back to the defaults")));
$("host-toggle").onchange = (e) => setHost(e.target.checked);
$("s-host").onchange = (e) => setHost(e.target.checked);
$("refresh").onclick = refresh;
document.querySelectorAll(".tab").forEach((t) => (t.onclick = () => {
  document.querySelectorAll(".tab").forEach((u) => u.classList.toggle("active", u === t));
  document.querySelectorAll(".tabpane").forEach((p) => (p.hidden = p.id !== "tab-" + t.dataset.tab));
  renderNet();
}));
$("avatar").onclick = (e) => {
  e.stopPropagation();
  openMenu(e.currentTarget, [
    { header: state.email }, { header: state.name + " · " + t(state.hosting ? "hosting" : "not hosting") }, { sep: true },
    { label: t("Settings"), onclick: () => document.querySelector('[data-page="settings"]').click() },
    { label: t("Manage account"), onclick: () => window.runtime.BrowserOpenURL(state.server + "/account") },
    { sep: true }, { label: t("Sign out"), danger: true, onclick: () => askSignOut($("avatar"), "right") },
  ], "right");
};
$("s-openlog").onclick = () => window.runtime.BrowserOpenURL("file:///" + state.logPath.replace(/\\/g, "/").replace(/^\//, ""));
document.querySelectorAll("[data-url]").forEach((b) => (b.onclick = () => window.runtime.BrowserOpenURL(b.dataset.url)));
$("s-moonlight").onclick = () => go().OpenMoonlight().catch((e) => toast(errText(e), true));
$("search").oninput = render;
document.querySelectorAll(".nav").forEach((n) => (n.onclick = () => {
  document.querySelectorAll(".nav").forEach((m) => m.classList.toggle("active", m === n));
  document.querySelectorAll(".page").forEach((p) => (p.hidden = p.id !== "page-" + n.dataset.page));
  renderNet();
}));

$("get-sunshine").onclick = () => window.runtime.BrowserOpenURL("https://github.com/LizardByte/Sunshine/releases/latest");
for (const [v, label] of [["", t("Automatic")], ["en", "English"], ["es", "Español"]]) $("s-lang").append(new Option(label, v));
$("s-lang").value = localStorage.lang || "";
$("s-lang").onchange = (e) => { localStorage.lang = e.target.value; location.reload(); };

translatePage();
go().SetLang(langs[lang] ? lang : "en");
window.runtime.EventsOn("changed", load);
window.runtime.EventsOn("stage", (s) => { stage = s; render(); });
window.addEventListener("focus", load); // notices a Sunshine or Moonlight installed meanwhile
load();
