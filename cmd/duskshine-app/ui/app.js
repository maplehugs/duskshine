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

function render() {
  const q = $("search").value.trim().toLowerCase();
  const list = devices.filter((d) => d.name.toLowerCase().includes(q));
  const grid = $("grid");
  grid.innerHTML = "";
  $("empty").hidden = devices.length > 0;
  for (const d of list) {
    const cls = d.hosting ? "ready" : d.online ? "idle" : "off";
    const status = d.hosting ? "Lista para conectar" : d.online ? "Encendida, sin hosting" : "Desconectada";
    const card = document.createElement("div");
    card.className = "pc " + cls;
    card.innerHTML = `<div class="thumb">${monitorSVG}<span class="os"></span></div>
      <div class="body"><div class="pc-name"></div><div class="status"><span class="dot"></span><span class="st"></span></div>
      <select class="disp" hidden title="Pantalla"></select><button class="btn"></button></div>`;
    card.querySelector(".os").textContent = osName[d.os] || d.os || "?";
    card.querySelector(".pc-name").textContent = d.name;
    card.querySelector(".pc-name").title = d.name;
    card.querySelector(".st").textContent = connecting === d.name ? "En sesión" : status;
    const sel = card.querySelector(".disp");
    if (d.hosting && d.displays && d.displays.length > 1) {
      sel.hidden = false;
      sel.disabled = connecting !== null;
      const cur = picked[d.name] ?? d.display;
      sel.append(new Option("Pantalla: predeterminada", ""));
      for (const m of d.displays) sel.append(new Option("Pantalla: " + m.name, m.id, false, m.id === cur));
      sel.value = cur || "";
      sel.onchange = () => (picked[d.name] = sel.value);
    }
    const btn = card.querySelector("button");
    btn.textContent = connecting === d.name ? "Conectando…" : "Conectar";
    btn.className = "btn" + (d.hosting ? " primary" : "");
    btn.disabled = !d.hosting || connecting !== null;
    btn.onclick = () => connect(d.name, sel.hidden ? "" : sel.value, "");
    grid.append(card);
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
}));
$("s-openlog").onclick = () => window.runtime.BrowserOpenURL("file:///" + state.logPath.replace(/\\/g, "/").replace(/^\//, ""));
document.querySelectorAll("[data-url]").forEach((b) => (b.onclick = () => window.runtime.BrowserOpenURL(b.dataset.url)));
$("s-moonlight").onclick = () => go().OpenMoonlight().catch((e) => toast(errText(e), true));
$("search").oninput = render;
document.querySelectorAll(".nav").forEach((n) => (n.onclick = () => {
  document.querySelectorAll(".nav").forEach((m) => m.classList.toggle("active", m === n));
  document.querySelectorAll(".page").forEach((p) => (p.hidden = p.id !== "page-" + n.dataset.page));
}));

window.runtime.EventsOn("changed", load);
load();
