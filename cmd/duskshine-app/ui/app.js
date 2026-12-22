const go = () => window.go.main.App;
const $ = (id) => document.getElementById(id);
let state = {}, devices = [], connecting = null, timer = null, picked = {};

const monitorSVG = '<svg viewBox="0 0 24 24"><rect x="3" y="4" width="18" height="12" rx="2"/><path d="M8 20h8M12 16v4"/></svg>';
const osName = { windows: "Windows", linux: "Linux", android: "Android", macOS: "macOS", darwin: "macOS", iOS: "iOS" };

function toast(msg, bad) {
  const t = $("toast");
  t.textContent = msg;
  t.className = "toast" + (bad ? " bad" : "");
  t.hidden = false;
  clearTimeout(t._h);
  t._h = setTimeout(() => (t.hidden = true), bad ? 6000 : 3000);
}

function errText(e) { return String(e && e.message ? e.message : e); }

async function load() {
  state = await go().State();
  $("login").hidden = state.loggedIn;
  $("main").hidden = !state.loggedIn;
  if (!state.loggedIn) {
    $("l-server").value = $("l-server").value || state.defaultServer;
    clearInterval(timer); timer = null;
    return;
  }
  $("avatar").textContent = state.email[0] || "?";
  $("avatar").title = state.email;
  $("s-email").textContent = state.email;
  $("s-server").textContent = state.server;
  $("s-name").textContent = state.name;
  $("s-log").textContent = state.logPath || "";
  $("tp-name").textContent = state.name + " (esta computadora)";
  $("host-toggle").checked = $("s-host").checked = state.hosting;
  $("host-toggle").disabled = $("s-host").disabled = !state.ready;
  const sub = $("tp-sub");
  if (state.hostError) { sub.textContent = state.hostError; sub.className = "tp-sub bad"; }
  else if (state.hosting) { sub.textContent = "Hosting activado: tus otras computadoras pueden conectarse aquí"; sub.className = "tp-sub on"; }
  else { sub.textContent = "Hosting desactivado"; sub.className = "tp-sub"; }
  $("s-hosterr").hidden = !state.hostError;
  $("s-hosterr").textContent = state.hostError;

  const b = $("banner");
  if (state.error) {
    b.className = "banner bad";
    b.innerHTML = "";
    b.append("No se pudo conectar al servidor: " + state.error);
    const r = document.createElement("button");
    r.className = "btn ghost"; r.textContent = "Reintentar";
    r.onclick = () => { b.hidden = true; go().Retry().then(load, (e) => toast(errText(e), true)); };
    b.append(r);
    b.hidden = false;
  } else if (!state.ready) {
    b.className = "banner"; b.textContent = "Conectando…"; b.hidden = false;
  } else b.hidden = true;

  renderSettings();
  if (!timer) { refresh(); timer = setInterval(refresh, 5000); }
}

const M = "Como en Moonlight";
const YN = [["", M], ["on", "Sí"], ["off", "No"]];
// [key, label, hint, options]; keys with a "t:" prefix are Moonlight on/off flags
const clientGroups = [
  ["Video", [
    ["resolution", "Resolución", "La del stream; Moonlight escala a tu pantalla.", [["", M], ["1280x720", "720p"], ["1920x1080", "1080p"], ["2560x1440", "1440p"], ["3840x2160", "4K"]]],
    ["fps", "FPS", "", [["", M], ...[30, 60, 90, 120, 144, 165, 240].map((f) => [f, f + " fps"])]],
    ["bitrate", "Bitrate", "Más alto se ve mejor pero necesita más internet en los dos lados.", [["", M], ...[5, 10, 15, 20, 30, 50, 80, 100, 150].map((b) => [b * 1000, b + " Mbps"])]],
    ["codec", "Códec", "H.264 es el más compatible; HEVC y AV1 se ven mejor con menos bitrate.", [["", M], ["auto", "Automático"], ["H.264", "H.264"], ["HEVC", "HEVC (H.265)"], ["AV1", "AV1"]]],
    ["decoder", "Decodificador", "Usa Software si ves la imagen corrupta con Hardware.", [["", M], ["auto", "Automático"], ["hardware", "Hardware"], ["software", "Software"]]],
    ["t:hdr", "HDR", "", YN],
    ["t:yuv444", "YUV 4:4:4", "Texto más nítido, usa más bitrate.", YN],
  ]],
  ["Pantalla", [
    ["display_mode", "Modo de ventana", "", [["", M], ["borderless", "Sin bordes"], ["fullscreen", "Pantalla completa"], ["windowed", "Ventana"]]],
    ["t:vsync", "V-Sync", "", YN],
    ["t:frame-pacing", "Frame pacing", "Más fluido a cambio de un poco de latencia.", YN],
    ["t:performance-overlay", "Estadísticas en pantalla", "También con Ctrl+Alt+Shift+S durante el stream.", YN],
    ["t:keep-awake", "No apagar la pantalla", "", YN],
  ]],
  ["Audio", [
    ["audio", "Canales", "", [["", M], ["stereo", "Estéreo"], ["5.1-surround", "5.1"], ["7.1-surround", "7.1"]]],
    ["t:audio-on-host", "Sonido también en el host", "", YN],
    ["t:mute-on-focus-loss", "Silenciar al cambiar de ventana", "", YN],
  ]],
  ["Mouse y teclado", [
    ["t:absolute-mouse", "Mouse para escritorio remoto", "Sí para trabajar, No para juegos en primera persona.", YN],
    ["system_keys", "Atajos del sistema", "Mandar Alt+Tab, Win, etc. a la otra pc.", [["", M], ["never", "Nunca"], ["fullscreen", "En pantalla completa"], ["always", "Siempre"]]],
    ["t:mouse-buttons-swap", "Invertir botones del mouse", "", YN],
    ["t:reverse-scroll-direction", "Invertir scroll", "", YN],
  ]],
  ["Controles", [
    ["t:multi-controller", "Varios controles", "", YN],
    ["t:swap-gamepad-buttons", "Botones estilo Nintendo", "Intercambia A/B y X/Y.", YN],
    ["t:background-gamepad", "Control en segundo plano", "Sigue mandando el control aunque la ventana no esté enfocada.", YN],
  ]],
  ["Sesión", [
    ["t:game-optimization", "Optimizar ajustes del juego", "", YN],
    ["t:quit-after", "Cerrar la app del host al salir", "", YN],
  ]],
];
const hostSelects = [
  ["encoder", "Encoder", "Automático elige la gráfica.", [["", "Automático"], ["nvenc", "NVIDIA NVENC"], ["vaapi", "VA-API (AMD/Intel, Linux)"], ["amdvce", "AMD AMF (Windows)"], ["quicksync", "Intel QuickSync"], ["software", "Software (CPU)"]]],
  ["capture", "Captura", "Cómo se lee la pantalla. Automática casi siempre está bien.", [["", "Automática"], ["kms", "KMS (Linux)"], ["wlr", "wlroots (Linux)"], ["portal", "XDG portal (Linux)"], ["x11", "X11 (Linux)"], ["nvfbc", "NvFBC (Linux)"], ["ddx", "Desktop Duplication (Windows)"], ["wgc", "Windows Graphics Capture"]]],
];

function row(label, hint, control) {
  const r = document.createElement("div");
  r.className = "row";
  const t = document.createElement("div");
  t.className = "lbl";
  const l = document.createElement("span"); l.textContent = label; t.append(l);
  if (hint) { const h = document.createElement("small"); h.textContent = hint; t.append(h); }
  r.append(t, control);
  return r;
}

function select(opts, value, onchange) {
  const sel = document.createElement("select");
  for (const [v, t] of opts) sel.append(new Option(t, v));
  sel.value = value == null || value === 0 ? "" : String(value);
  sel.onchange = () => onchange(sel.value);
  return sel;
}

function group(box, title) {
  const g = document.createElement("div"); g.className = "group";
  const h = document.createElement("h3"); h.textContent = title; g.append(h);
  box.append(g);
  return g;
}

function renderSettings() {
  if (document.activeElement && document.activeElement.closest && document.activeElement.closest("#stream-opts, #host-opts")) return;
  const sp = Object.assign({}, state.stream); sp.toggles = Object.assign({}, sp.toggles || {});
  const box = $("stream-opts"); box.innerHTML = "";
  const saveS = () => go().SaveStream(sp).then(() => toast("Guardado"), (e) => toast(errText(e), true));
  for (const [title, items] of clientGroups) {
    const g = group(box, title);
    for (const [k, label, hint, opts] of items) {
      let cur, set;
      if (k.startsWith("t:")) {
        const f = k.slice(2);
        cur = f in sp.toggles ? (sp.toggles[f] ? "on" : "off") : "";
        set = (v) => { if (v === "") delete sp.toggles[f]; else sp.toggles[f] = v === "on"; };
      } else {
        cur = sp[k];
        set = (v) => (sp[k] = k === "fps" || k === "bitrate" ? Number(v) : v);
      }
      g.append(row(label, hint, select(opts, cur, (v) => { set(v); saveS(); })));
    }
  }

  const hp = Object.assign({}, state.hostPrefs);
  const hb = $("host-opts"); hb.innerHTML = "";
  const saveH = () => go().SaveHostPrefs(hp).then(() => toast(state.hosting ? "Guardado, Sunshine reiniciado" : "Guardado"), (e) => toast(errText(e), true));
  const g = group(hb, "Pantalla y captura");
  const disp = [["", "Predeterminada"], ...(state.displays || []).map((d) => [d.id, d.name])];
  if (hp.display && !disp.some(([v]) => v === hp.display)) disp.push([hp.display, hp.display]);
  g.append(row("Pantalla", state.hosting ? "La que ven tus otras computadoras. También se elige al conectarse." : "Activa Hosting para ver tus pantallas.",
    select(disp, hp.display, (v) => { hp.display = v; saveH(); })));
  for (const [k, label, hint, opts] of hostSelects) g.append(row(label, hint, select(opts, hp[k], (v) => { hp[k] = v; saveH(); })));
  if (state.panel) {
    const a = group(hb, "Avanzado");
    const b = document.createElement("button"); b.className = "btn ghost"; b.textContent = "Abrir panel";
    b.onclick = () => window.runtime.BrowserOpenURL(state.panel.URL);
    a.append(row("Panel de Sunshine", "Apps, audio, bitrate máximo y todo lo demás. Usuario " + state.panel.User + ", contraseña " + state.panel.Pass, b));
  }
}

async function refresh() {
  if (!state.ready) return;
  try { devices = await go().Devices(); } catch (e) { return; }
  render();
}

// signal bars from round-trip time, like a phone's
function level(p) { return !p ? 0 : p.ms < 30 ? 4 : p.ms < 60 ? 3 : p.ms < 120 ? 2 : 1; }
function pathText(p) {
  if (!p) return "Sin respuesta";
  return Math.round(p.ms) + " ms · " + (p.direct ? "Directa" : "Por relay" + (p.relay ? " (" + p.relay + ")" : ""));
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
    if (it.sep) { m.append(Object.assign(document.createElement("hr"))); continue; }
    if (it.header) { const h = document.createElement("div"); h.className = "mh"; h.textContent = it.header; m.append(h); continue; }
    const b = document.createElement("button");
    b.className = "mi" + (it.danger ? " danger" : "") + (it.checked ? " checked" : "");
    b.textContent = it.label;
    b.disabled = !!it.disabled;
    b.onclick = (e) => { e.stopPropagation(); closeMenu(); it.onclick && it.onclick(); };
    m.append(b);
  }
  m.hidden = false;
  const r = anchor.getBoundingClientRect(), w = m.offsetWidth, h = m.offsetHeight;
  if (side === "right") { // beside the avatar, bottom-aligned
    m.style.left = r.right + 10 + "px";
    m.style.top = Math.max(8, r.bottom - h) + "px";
    return;
  }
  m.style.left = Math.max(8, Math.min(r.right - w, innerWidth - w - 8)) + "px";
  m.style.top = (r.bottom + 6 + h > innerHeight ? Math.max(8, r.top - h - 6) : r.bottom + 6) + "px";
}
function closeMenu() { $("menu").hidden = true; }
document.addEventListener("click", closeMenu);
document.addEventListener("keydown", (e) => e.key === "Escape" && closeMenu());

function displayOf(d) {
  if (!(d.hosting && d.displays && d.displays.length > 1)) return "";
  return picked[d.name] ?? d.display ?? "";
}

function render() {
  const q = $("search").value.trim().toLowerCase();
  const list = devices.filter((d) => d.name.toLowerCase().includes(q));
  const grid = $("grid");
  grid.innerHTML = "";
  $("empty").hidden = devices.length > 0;
  for (const d of list) {
    const busy = connecting === d.name;
    const cls = d.hosting ? "ready" : d.online ? "idle" : "off";
    const status = busy ? "En sesión" : d.hosting ? "Lista para conectar" : d.online ? "Encendida, sin hosting" : "Desconectada";
    const card = document.createElement("div");
    card.className = "pc " + cls + (busy ? " busy" : "");
    card.innerHTML = `<div class="thumb">${monitorSVG}<span class="os"></span>
        <div class="over"><button class="btn primary go"></button></div></div>
      <div class="body"><div class="head"><div class="pc-name"></div><button class="more" title="Más opciones">
        <svg viewBox="0 0 24 24"><circle cx="5" cy="12" r="1.6"/><circle cx="12" cy="12" r="1.6"/><circle cx="19" cy="12" r="1.6"/></svg></button></div>
        <div class="status"><span class="dot"></span><span class="st"></span></div><div class="disp-line" hidden></div></div>`;
    card.querySelector(".os").textContent = osName[d.os] || d.os || "?";
    if (d.online) card.querySelector(".thumb").append(signal(d.path));
    card.querySelector(".pc-name").textContent = card.querySelector(".pc-name").title = d.name;
    card.querySelector(".st").textContent = status;
    const disp = displayOf(d);
    if (d.hosting && d.displays && d.displays.length > 1) {
      const l = card.querySelector(".disp-line");
      const m = d.displays.find((x) => x.id === disp);
      l.textContent = "Pantalla: " + (m ? m.name : "predeterminada");
      l.hidden = false;
    }
    const cb = card.querySelector(".go");
    cb.textContent = busy ? "Conectando…" : "Conectar";
    cb.disabled = !d.hosting || connecting !== null;
    cb.onclick = (e) => { e.stopPropagation(); connect(d.name, displayOf(d), ""); };
    card.ondblclick = () => d.hosting && connecting === null && connect(d.name, displayOf(d), "");
    card.querySelector(".more").onclick = (e) => { e.stopPropagation(); openMenu(e.currentTarget, cardMenu(d)); };
    grid.append(card);
  }
  renderNet();
}

function cardMenu(d) {
  const items = [{ label: "Conectar", disabled: !d.hosting || connecting !== null, onclick: () => connect(d.name, displayOf(d), "") }];
  if (d.hosting && d.displays && d.displays.length > 1) {
    items.push({ sep: true }, { header: "Pantalla" });
    const cur = displayOf(d);
    items.push({ label: "Predeterminada", checked: cur === "", onclick: () => { picked[d.name] = ""; render(); } });
    for (const m of d.displays) items.push({ label: m.name, checked: cur === m.id, onclick: () => { picked[d.name] = m.id; render(); } });
  }
  items.push({ sep: true }, { header: d.online ? pathText(d.path) : "Desconectada" },
    { label: "Copiar nombre", onclick: () => window.runtime.ClipboardSetText(d.name).then(() => toast("Copiado")) },
    { label: "Quitar de la cuenta…", danger: true, onclick: () => window.runtime.BrowserOpenURL(state.server + "/account") });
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
  if (!devices.length) box.innerHTML = '<div class="row"><div class="lbl"><small>Todavía no hay otras computadoras.</small></div></div>';
  for (const d of devices) {
    const r = document.createElement("div"); r.className = "row";
    const l = document.createElement("div"); l.className = "lbl";
    const n = document.createElement("span"); n.textContent = d.name;
    const sm = document.createElement("small"); sm.textContent = d.online ? pathText(d.path) : "Desconectada";
    l.append(n, sm);
    r.append(l, d.online ? signal(d.path) : document.createElement("span"));
    box.append(r);
  }
}

async function connect(name, display, app) {
  connecting = name; render();
  try { await go().Connect(name, display, app); }
  catch (e) { toast(errText(e), true); }
  connecting = null; render();
}

async function setHost(on) {
  $("host-toggle").disabled = $("s-host").disabled = true;
  try { await go().SetHosting(on); if (on) toast("Hosting activado"); }
  catch (e) { toast(errText(e), true); }
  load();
}

$("login-form").onsubmit = async (ev) => {
  ev.preventDefault();
  const btn = $("l-btn"), err = $("l-err");
  btn.disabled = true; btn.textContent = "Entrando…"; err.hidden = true;
  try {
    await go().Login($("l-server").value, $("l-email").value, $("l-pass").value);
    $("l-pass").value = "";
    await load();
  } catch (e) {
    err.textContent = errText(e); err.hidden = false;
  }
  btn.disabled = false; btn.textContent = "Iniciar sesión";
};
$("l-signup").onclick = (ev) => { ev.preventDefault(); window.runtime.BrowserOpenURL(($("l-server").value.trim() || state.defaultServer).replace(/\/+$/, "") + "/signup"); };
$("s-portal").onclick = () => window.runtime.BrowserOpenURL(state.server + "/account");
$("s-logout").onclick = async () => { await go().Logout(); devices = []; load(); };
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
    { header: state.email }, { header: state.name + " · " + (state.hosting ? "hosting activado" : "sin hosting") }, { sep: true },
    { label: "Ajustes", onclick: () => document.querySelector('[data-page="settings"]').click() },
    { label: "Administrar cuenta", onclick: () => window.runtime.BrowserOpenURL(state.server + "/account") },
    { sep: true }, { label: "Cerrar sesión", danger: true, onclick: () => $("s-logout").click() },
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

window.runtime.EventsOn("changed", load);
load();
