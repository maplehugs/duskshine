const go = () => window.go.main.App;
const $ = (id) => document.getElementById(id);
let state = {}, devices = [], connecting = null, timer = null, picked = {}, pickedApp = {};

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

const M = "Moonlight";
const streamSelects = [
  ["resolution", "Resolución", [["", M], ["1280x720", "720p"], ["1920x1080", "1080p"], ["2560x1440", "1440p"], ["3840x2160", "4K"]]],
  ["fps", "FPS", [["", M], ...[30, 60, 90, 120, 144, 165, 240].map((f) => [f, f + " fps"])]],
  ["bitrate", "Bitrate", [["", M], ...[5, 10, 20, 30, 50, 80, 100, 150].map((b) => [b * 1000, b + " Mbps"])]],
  ["display_mode", "Modo de ventana", [["", M], ["borderless", "Sin bordes"], ["fullscreen", "Pantalla completa"], ["windowed", "Ventana"]]],
  ["codec", "Códec", [["", M], ["auto", "Automático"], ["H.264", "H.264"], ["HEVC", "HEVC (H.265)"], ["AV1", "AV1"]]],
  ["decoder", "Decodificador", [["", M], ["auto", "Automático"], ["hardware", "Hardware"], ["software", "Software"]]],
  ["audio", "Audio", [["", M], ["stereo", "Estéreo"], ["5.1-surround", "5.1"], ["7.1-surround", "7.1"]]],
  ["system_keys", "Atajos del sistema (Alt+Tab, Win)", [["", M], ["never", "Nunca"], ["fullscreen", "En pantalla completa"], ["always", "Siempre"]]],
];
const streamToggles = [
  ["vsync", "V-Sync"], ["frame-pacing", "Frame pacing"], ["hdr", "HDR"], ["yuv444", "YUV 4:4:4 (texto más nítido)"],
  ["performance-overlay", "Estadísticas en pantalla"], ["game-optimization", "Optimizar ajustes del juego"],
  ["audio-on-host", "Sonido también en el host"], ["mute-on-focus-loss", "Silenciar al cambiar de ventana"],
  ["absolute-mouse", "Mouse para escritorio remoto"], ["multi-controller", "Varios controles"],
  ["keep-awake", "No apagar la pantalla"], ["quit-after", "Cerrar la app del host al salir"],
  ["mouse-buttons-swap", "Invertir botones del mouse"], ["reverse-scroll-direction", "Invertir scroll"],
  ["swap-gamepad-buttons", "Botones estilo Nintendo"], ["background-gamepad", "Control en segundo plano"],
];
const hostSelects = [
  ["encoder", "Encoder", [["", "Automático"], ["nvenc", "NVIDIA NVENC"], ["vaapi", "VA-API (AMD/Intel, Linux)"], ["amdvce", "AMD AMF (Windows)"], ["quicksync", "Intel QuickSync"], ["software", "Software (CPU)"]]],
  ["capture", "Captura", [["", "Automática"], ["kms", "KMS (Linux)"], ["wlr", "wlroots (Linux)"], ["portal", "XDG portal (Linux)"], ["x11", "X11 (Linux)"], ["nvfbc", "NvFBC (Linux)"], ["ddx", "Desktop Duplication (Windows)"], ["wgc", "Windows Graphics Capture"]]],
];

function selectRow(label, opts, value, onchange) {
  const row = document.createElement("div");
  row.className = "row";
  const l = document.createElement("span"); l.textContent = label;
  const sel = document.createElement("select");
  for (const [v, t] of opts) sel.append(new Option(t, v));
  sel.value = value == null || value === 0 ? "" : String(value);
  sel.onchange = () => onchange(sel.value);
  row.append(l, sel);
  return row;
}

function renderSettings() {
  if (document.activeElement && document.activeElement.closest && document.activeElement.closest("#stream-opts, #host-opts")) return;
  const sp = Object.assign({}, state.stream); sp.toggles = Object.assign({}, sp.toggles || {});
  const box = $("stream-opts"); box.innerHTML = "";
  const saveS = () => go().SaveStream(sp).then(() => toast("Guardado"), (e) => toast(errText(e), true));
  for (const [k, label, opts] of streamSelects) {
    box.append(selectRow(label, opts, sp[k], (v) => {
      sp[k] = k === "fps" || k === "bitrate" ? Number(v) : v;
      saveS();
    }));
  }
  const h = document.createElement("h3"); h.textContent = "Opciones"; box.append(h);
  for (const [k, label] of streamToggles) {
    const row = document.createElement("div"); row.className = "row";
    const l = document.createElement("span"); l.textContent = label;
    const seg = document.createElement("div"); seg.className = "seg";
    const cur = k in sp.toggles ? (sp.toggles[k] ? "on" : "off") : "";
    for (const [v, t] of [["", M], ["on", "Sí"], ["off", "No"]]) {
      const b = document.createElement("button");
      b.textContent = t; b.className = v === cur ? "on" : "";
      b.onclick = () => {
        if (v === "") delete sp.toggles[k]; else sp.toggles[k] = v === "on";
        saveS().then(load);
      };
      seg.append(b);
    }
    row.append(l, seg); box.append(row);
  }

  const hp = Object.assign({}, state.hostPrefs);
  const hb = $("host-opts"); hb.innerHTML = "";
  const saveH = () => go().SaveHostPrefs(hp).then(() => toast(state.hosting ? "Guardado, Sunshine reiniciado" : "Guardado"), (e) => toast(errText(e), true));
  const disp = [["", "Predeterminada de Sunshine"], ...(state.displays || []).map((d) => [d.id, d.name])];
  if (hp.display && !disp.some(([v]) => v === hp.display)) disp.push([hp.display, hp.display]);
  hb.append(selectRow("Pantalla", disp, hp.display, (v) => { hp.display = v; saveH(); }));
  if (!state.hosting) {
    const p = document.createElement("p"); p.className = "muted small";
    p.textContent = "Activa Hosting para ver la lista de pantallas. Desde la otra pc también puedes elegir la pantalla antes de conectarte.";
    hb.append(p);
  }
  for (const [k, label, opts] of hostSelects) hb.append(selectRow(label, opts, hp[k], (v) => { hp[k] = v; saveH(); }));
  if (state.panel) {
    const row = document.createElement("div"); row.className = "row";
    const l = document.createElement("span");
    l.textContent = "Panel avanzado de Sunshine (apps, audio, bitrate máximo…) · usuario " + state.panel.User + " · contraseña " + state.panel.Pass;
    l.style.userSelect = "text";
    const b = document.createElement("button"); b.className = "btn ghost"; b.textContent = "Abrir";
    b.onclick = () => window.runtime.BrowserOpenURL(state.panel.URL);
    row.append(l, b); hb.append(row);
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
      <select class="disp" hidden title="Pantalla"></select><select class="disp app" hidden title="App"></select><button class="btn"></button></div>`;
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
    const appSel = card.querySelector(".app");
    if (d.hosting && d.apps && d.apps.length > 1) {
      appSel.hidden = false;
      appSel.disabled = connecting !== null;
      for (const a of d.apps) appSel.append(new Option("App: " + a, a));
      appSel.value = pickedApp[d.name] && d.apps.includes(pickedApp[d.name]) ? pickedApp[d.name] : d.apps[0];
      appSel.onchange = () => (pickedApp[d.name] = appSel.value);
    }
    const btn = card.querySelector("button");
    btn.textContent = connecting === d.name ? "Conectando…" : "Conectar";
    btn.className = "btn" + (d.hosting ? " primary" : "");
    btn.disabled = !d.hosting || connecting !== null;
    btn.onclick = () => connect(d.name, sel.hidden ? "" : sel.value, appSel.hidden ? "" : appSel.value);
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
$("s-moonlight").onclick = () => go().OpenMoonlight().catch((e) => toast(errText(e), true));
$("search").oninput = render;
document.querySelectorAll(".nav").forEach((n) => (n.onclick = () => {
  document.querySelectorAll(".nav").forEach((m) => m.classList.toggle("active", m === n));
  document.querySelectorAll(".page").forEach((p) => (p.hidden = p.id !== "page-" + n.dataset.page));
}));

window.runtime.EventsOn("changed", load);
load();
