"use strict";

const qs = new URLSearchParams(location.search);
const TOKEN = qs.get("t") || sessionStorage.getItem("iu_t") || "";
sessionStorage.setItem("iu_t", TOKEN);
if (qs.has("t")) history.replaceState(null, "", "/");

async function api(method, path, body) {
  const opt = { method, headers: { "X-Nemesis": TOKEN } };
  if (body !== undefined) { opt.body = JSON.stringify(body); opt.headers["Content-Type"] = "application/json"; }
  const r = await fetch(path, opt);
  let data = null;
  try { data = await r.json(); } catch { }
  if (!r.ok) throw new Error((data && data.error) || `Erro ${r.status}`);
  return data;
}

const $ = (s, el = document) => el.querySelector(s);
const $$ = (s, el = document) => [...el.querySelectorAll(s)];
const esc = s => String(s ?? "").replace(/[&<>"']/g, c => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[c]));

const S = {
  st: null,
  view: localStorage.getItem("iu_view") || "layout",
  drag: null,
  pending: {},
  fit: null,
  showKey: false,
  draftKey: null,
  lastSig: "",
  lastView: "",
};

function toast(text, kind = "info", ms = 4200) {
  const el = document.createElement("div");
  el.className = "toast " + kind;
  el.innerHTML = `${svg(kind === "error" ? "alert" : "check")}<div>${esc(text)}</div>`;
  $("#toasts").appendChild(el);
  setTimeout(() => { el.classList.add("out"); setTimeout(() => el.remove(), 260); }, ms);
}

async function act(fn) {
  try {
    const r = await fn();
    if (r && r.self) { S.st = r; render(true); }
    return r;
  } catch (e) { toast(e.message, "error"); return null; }
}

function fmtAgo(ts) {
  if (!ts) return "nunca";
  const s = Date.now() / 1000 - ts;
  if (s < 60) return "agora";
  if (s < 3600) return `há ${Math.floor(s / 60)} min`;
  if (s < 86400) return `há ${Math.floor(s / 3600)} h`;
  return new Date(ts * 1000).toLocaleDateString("pt-BR");
}

function machines() {
  const st = S.st;
  const list = [{ id: st.self.id, name: st.self.name, monitors: st.self.monitors, online: true, self: true }];
  for (const p of st.peers) if (p.monitors && p.monitors.length) list.push({ ...p, self: false });
  return list;
}

function fkey(id) {
  const i = (S.st.control.order || []).indexOf(id);
  return i >= 0 && i < 4 ? "F" + (i + 1) : "";
}

function activeId() { return S.st.control.active; }

function render(force) {
  if (!S.st) return;
  renderSidebar();
  if (!S.st.onboarded) { showOnboarding(); return; }
  hideOnboarding();
  renderView(force);
}

function renderSidebar() {
  const sb = $("#sidebar");
  if (!$(".brand", sb)) {
    sb.innerHTML = `
      <div class="brand"><canvas id="logo"></canvas><div class="word">Nemesis</div></div>
      <nav class="nav" id="nav"></nav>
      <div class="nav-label">Máquinas</div>
      <div class="side-list" id="side-list"></div>
      <div class="side-bottom" id="me"></div>`;
    Twins.attach($("#logo"), { line: 1.1 });
  }
  const st = S.st;
  const navs = [["layout", "Layout", "layout"], ["machines", "Máquinas", "machines"], ["settings", "Ajustes", "settings"]];
  $("#nav").innerHTML = navs.map(([v, l, ic]) => `<button class="nav-item ${S.view === v ? "active" : ""}" data-nav="${v}">${svg(ic)}<span>${l}</span></button>`).join("");
  $$("#nav [data-nav]").forEach(b => b.onclick = () => go(b.dataset.nav));
  const here = activeId();
  $("#side-list").innerHTML = machines().map(m => `<button class="side-m ${m.online ? "" : "off"}" data-go="layout">
    <span class="ico">${svg(m.self ? "monitor" : "machines")}</span><span class="nm">${esc(m.name)}</span>
    ${fkey(m.id) ? `<kbd>${fkey(m.id)}</kbd>` : ""}<span class="dot ${m.id === here ? "here" : m.online ? "on" : ""}"></span></button>`).join("");
  $$("#side-list [data-go]").forEach(b => b.onclick = () => go("layout"));
  const online = st.peers.filter(p => p.online).length;
  const status = st.options.paused ? "Pausado" : online ? `${online} conectada${online > 1 ? "s" : ""}` : "Procurando máquinas…";
  $("#me").innerHTML = `<div class="me"><span class="ico">${svg(st.options.paused ? "pause" : "link")}</span>
    <div style="min-width:0;flex:1"><div class="an">${esc(st.self.name)}</div><div class="at">${status}</div></div></div>`;
}

function go(view) {
  S.view = view;
  localStorage.setItem("iu_view", view);
  render(true);
}

function signature() {
  const st = S.st;
  const peers = st.peers.map(p => [p.id, p.name, p.online, p.addr, p.monitors, p.lastSeen]);
  return JSON.stringify([S.view, st.self, st.key, st.options, st.manual, peers, st.sightings, st.failures, st.layout, st.control, st.admin, st.autostartActive, st.secureInput, st.exe]);
}

function renderView(force) {
  const main = $("#main");
  if (S.drag) return;
  const sig = signature();
  const focused = document.activeElement && main.contains(document.activeElement) && document.activeElement.matches("input");
  if (!force && (sig === S.lastSig || focused)) {
    if (S.view === "machines") updateRTT();
    return;
  }
  S.lastSig = sig;
  const fresh = S.lastView !== S.view;
  S.lastView = S.view;
  const scroll = $(".view", main) ? $(".view", main).scrollTop : 0;
  const html = S.view === "machines" ? machinesHTML() : S.view === "settings" ? settingsHTML() : layoutHTML();
  main.innerHTML = `<div class="view ${fresh ? "enter" : "quiet"}">${html}</div>`;
  if (!fresh) $(".view", main).scrollTop = scroll;
  if (S.view === "machines") bindMachines();
  else if (S.view === "settings") bindSettings();
  else bindLayout();
}

function updateRTT() {
  for (const p of S.st.peers) {
    const el = $(`[data-rtt="${p.id}"]`);
    if (el && p.online) el.textContent = p.rtt < 1 ? "< 1 ms" : `${p.rtt.toFixed(p.rtt < 10 ? 1 : 0)} ms`;
  }
}

function layoutModel() {
  const pos = S.st.layout.positions || {};
  return machines().map(m => {
    const p = S.drag && S.drag.id === m.id ? S.drag.pos : S.pending[m.id] || pos[m.id] || { x: 0, y: 0 };
    return { ...m, pos: p, rects: m.monitors.map(mo => ({ x: mo.x + p.x, y: mo.y + p.y, w: mo.w, h: mo.h, primary: mo.primary })) };
  });
}

function bbox(rects) {
  let x0 = Infinity, y0 = Infinity, x1 = -Infinity, y1 = -Infinity;
  for (const r of rects) { x0 = Math.min(x0, r.x); y0 = Math.min(y0, r.y); x1 = Math.max(x1, r.x + r.w); y1 = Math.max(y1, r.y + r.h); }
  return { x: x0, y: y0, w: x1 - x0, h: y1 - y0 };
}

function computeFit(model, W, H) {
  const all = model.flatMap(m => m.rects);
  const b = bbox(all);
  const scale = Math.min((W - 140) / Math.max(b.w, 1), (H - 110) / Math.max(b.h, 1), 0.2);
  return { scale, ox: (W - b.w * scale) / 2 - b.x * scale, oy: (H - b.h * scale) / 2 - b.y * scale };
}

function overlapLen(a0, al, b0, bl) { return Math.min(a0 + al, b0 + bl) - Math.max(a0, b0); }

function touches(a, b) {
  const vert = (a.x + a.w === b.x || b.x + b.w === a.x) && overlapLen(a.y, a.h, b.y, b.h) > 0;
  const hor = (a.y + a.h === b.y || b.y + b.h === a.y) && overlapLen(a.x, a.w, b.x, b.w) > 0;
  return vert || hor;
}

function isolated(model) {
  if (model.length < 2) return [];
  return model.filter(m => !model.some(o => o.id !== m.id && m.rects.some(r => o.rects.some(q => touches(r, q)))));
}

function layoutHTML() {
  const model = layoutModel();
  const lonely = isolated(model);
  const peers = model.length - 1;
  return `
    <div class="page-head"><div><h1>Layout</h1>
      <div class="sub">Arraste as máquinas como em Configurações de tela do Windows. O mouse só passa para outra máquina onde as telas se encostam; nas outras bordas ele para, como numa parede.</div></div>
      <button class="btn" id="reconnect">${svg("refresh")}Reconectar</button></div>
    <div class="stage-wrap">
      <div class="stage" id="stage"></div>
      <div class="stage-foot">
        <span class="lg"><i class="sw here"></i>Onde o mouse está</span>
        <span class="lg"><i class="sw"></i>Conectada</span>
        <span class="lg"><i class="sw off"></i>Desconectada</span>
        <span class="grow"></span>
        <span class="lg"><kbd>Ctrl</kbd><kbd>Alt</kbd><kbd>F1</kbd>…<kbd>F4</kbd> vai direto para a máquina</span>
      </div>
    </div>
    ${lonely.map(m => `<div class="warn-line">${svg("alert")}<div><b>${esc(m.name)}</b> não encosta em nenhuma outra tela, então o mouse não chega até ela. Arraste até as bordas se tocarem.</div></div>`).join("")}
    ${peers === 0 ? `<div class="warn-line">${svg("wifi")}<div>Nenhuma outra máquina ainda. Instale o Nemesis na outra máquina com a mesma chave de segurança (Ajustes → Chave de segurança) e ela aparece aqui.</div></div>` : ""}
    <div class="tips">
      <div class="tip" style="--i:0"><b>${svg("wall")}Paredes de verdade</b>As bordas sem vizinho seguram o mouse. Nada de atravessar o notebook e voltar pelo outro lado.</div>
      <div class="tip" style="--i:1"><b>${svg("clipboard")}Copiar e colar</b>Texto, imagens e arquivos copiados numa máquina ficam prontos para colar na outra.</div>
      <div class="tip" style="--i:2"><b>${svg("keyboard")}Atalhos</b><kbd>Ctrl</kbd><kbd>Alt</kbd><kbd>L</kbd> bloqueia todas, <kbd>Ctrl</kbd><kbd>Alt</kbd><kbd>P</kbd> pausa a troca.</div>
    </div>`;
}

function placeMachines(stage, model) {
  const f = S.fit;
  stage.innerHTML = "";
  const here = activeId();
  for (const m of model) {
    const b = bbox(m.rects);
    const el = document.createElement("div");
    el.className = `machine ${m.online ? "" : "off"} ${m.self ? "self" : ""} ${m.id === here ? "here" : ""}`;
    el.dataset.id = m.id;
    el.style.left = (b.x * f.scale + f.ox) + "px";
    el.style.top = (b.y * f.scale + f.oy) + "px";
    el.style.width = b.w * f.scale + "px";
    el.style.height = b.h * f.scale + "px";
    const primary = m.rects.find(r => r.primary) || m.rects[0];
    el.innerHTML = m.rects.map(r => {
      const w = r.w * f.scale, h = r.h * f.scale;
      const label = r === primary;
      const small = w < 110 || h < 70;
      const status = m.id === here ? `<span class="chip solid">${svg("cursor")}Mouse aqui</span>` : m.online ? "" : `<span class="chip dim">desconectada</span>`;
      return `<div class="mon ${r.primary ? "primary" : ""} ${small ? "small" : ""}" style="left:${(r.x - b.x) * f.scale}px;top:${(r.y - b.y) * f.scale}px;width:${w}px;height:${h}px">
        ${label ? `${m.self ? `<span class="pin">ESTA</span>` : ""}<div class="mn">${esc(m.name)}</div><div class="mr">${r.w}×${r.h}</div><div class="mk">${fkey(m.id) ? `<kbd>${fkey(m.id)}</kbd>` : ""}${status}</div>` : `<div class="mr">${r.w}×${r.h}</div>`}
      </div>`;
    }).join("");
    stage.appendChild(el);
  }
}

function snap(id, raw, model) {
  const me = model.find(m => m.id === id);
  const others = model.filter(m => m.id !== id).flatMap(m => m.rects);
  const local = me.monitors;
  const rectsAt = p => local.map(mo => ({ x: mo.x + p.x, y: mo.y + p.y, w: mo.w, h: mo.h }));
  const thr = 22 / S.fit.scale;
  let p = { x: Math.round(raw.x), y: Math.round(raw.y) };
  let bx = null, by = null;
  for (const r of rectsAt(p)) for (const o of others) {
    for (const d of [o.x + o.w - r.x, o.x - (r.x + r.w), o.x - r.x, o.x + o.w - (r.x + r.w)]) if (Math.abs(d) <= thr && (bx === null || Math.abs(d) < Math.abs(bx))) bx = d;
    for (const d of [o.y + o.h - r.y, o.y - (r.y + r.h), o.y - r.y, o.y + o.h - (r.y + r.h)]) if (Math.abs(d) <= thr && (by === null || Math.abs(d) < Math.abs(by))) by = d;
  }
  if (bx !== null) p.x += bx;
  if (by !== null) p.y += by;
  for (let i = 0; i < 6; i++) {
    let moved = false;
    for (const r of rectsAt(p)) for (const o of others) {
      const ox = overlapLen(r.x, r.w, o.x, o.w), oy = overlapLen(r.y, r.h, o.y, o.h);
      if (ox > 0 && oy > 0) {
        const cands = [[o.x + o.w - r.x, 0], [o.x - (r.x + r.w), 0], [0, o.y + o.h - r.y], [0, o.y - (r.y + r.h)]];
        cands.sort((a, b) => Math.abs(a[0] + a[1]) - Math.abs(b[0] + b[1]));
        p.x += cands[0][0]; p.y += cands[0][1];
        moved = true;
      }
    }
    if (!moved) break;
  }
  return p;
}

function bindLayout() {
  $("#reconnect").onclick = () => act(() => api("POST", "/api/reconnect")).then(r => r && toast("Reconectando…"));
  const stage = $("#stage");
  const model = layoutModel();
  S.fit = computeFit(model, stage.clientWidth, stage.clientHeight);
  placeMachines(stage, model);
  stage.onpointerdown = e => {
    const el = e.target.closest(".machine");
    if (!el || e.button !== 0) return;
    const m = model.find(x => x.id === el.dataset.id);
    S.drag = { id: m.id, sx: e.clientX, sy: e.clientY, orig: { ...m.pos }, pos: { ...m.pos }, el, moved: false };
    el.setPointerCapture(e.pointerId);
    el.classList.add("dragging");
  };
  stage.onpointermove = e => {
    const d = S.drag;
    if (!d) return;
    const dx = (e.clientX - d.sx) / S.fit.scale, dy = (e.clientY - d.sy) / S.fit.scale;
    if (Math.abs(e.clientX - d.sx) + Math.abs(e.clientY - d.sy) > 3) d.moved = true;
    d.pos = snap(d.id, { x: d.orig.x + dx, y: d.orig.y + dy }, model);
    const me = model.find(m => m.id === d.id);
    const b = bbox(me.monitors.map(mo => ({ x: mo.x + d.pos.x, y: mo.y + d.pos.y, w: mo.w, h: mo.h })));
    d.el.style.left = (b.x * S.fit.scale + S.fit.ox) + "px";
    d.el.style.top = (b.y * S.fit.scale + S.fit.oy) + "px";
  };
  const end = () => {
    const d = S.drag;
    if (!d) return;
    S.drag = null;
    d.el.classList.remove("dragging");
    if (!d.moved) return;
    S.pending[d.id] = d.pos;
    act(() => api("POST", "/api/layout", { positions: { [d.id]: d.pos } })).then(() => { delete S.pending[d.id]; render(true); });
    render(true);
  };
  stage.onpointerup = end;
  stage.onpointercancel = end;
}

let resizeT;
window.addEventListener("resize", () => { clearTimeout(resizeT); resizeT = setTimeout(() => S.view === "layout" && render(true), 120); });

function peerHTML(p, i) {
  const status = p.online
    ? `<span class="chip solid">Conectada</span><span class="mono" data-rtt="${p.id}">${p.rtt < 1 ? "< 1 ms" : p.rtt.toFixed(p.rtt < 10 ? 1 : 0) + " ms"}</span>`
    : `<span class="chip dim">Desconectada</span><span>visto ${fmtAgo(p.lastSeen)}</span>`;
  const mons = (p.monitors || []).map(m => `${m.w}×${m.h}`).join(" + ");
  return `<div class="peer ${p.online ? "" : "off"}" style="--i:${i}">
    <span class="ico">${svg("machines")}</span>
    <div style="min-width:0"><div class="pn">${esc(p.name)}${fkey(p.id) ? `<kbd>Ctrl+Alt+${fkey(p.id)}</kbd>` : ""}</div>
      <div class="pd">${status}<span class="mono">${esc(p.addr || "")}</span>${mons ? `<span>${mons}</span>` : ""}</div></div>
    <button class="btn sm ghost danger" data-forget="${p.id}">${svg("trash")}Esquecer</button>
  </div>`;
}

function machinesHTML() {
  const st = S.st;
  const wrong = st.sightings.filter(s => s.wrongKey);
  const failures = Object.entries(st.failures || {});
  return `
    <div class="page-head"><div><h1>Máquinas</h1>
      <div class="sub">Máquinas na mesma rede e com a mesma chave de segurança se encontram e conectam sozinhas sempre que ligam.</div></div></div>
    <div class="sections">
      <div class="section" style="--i:0">
        <h3>${svg("monitor")}Esta máquina</h3>
        <div class="desc">O nome aparece no layout e nas outras máquinas.</div>
        <div class="add-row"><input class="input" id="name" maxlength="32" value="${esc(st.self.name)}" spellcheck="false"><button class="btn" id="save-name">Salvar</button></div>
        <div class="manual">${st.self.ips.map(ip => `<span class="chip mono">${esc(ip)}</span>`).join("")}<span class="chip">${st.self.monitors.length} tela${st.self.monitors.length > 1 ? "s" : ""}</span></div>
      </div>
      <div class="section" style="--i:1">
        <h3>${svg("machines")}Conhecidas</h3>
        <div class="desc">Esquecer remove a máquina do layout. Ela volta se ainda tiver a mesma chave.</div>
        ${st.peers.length ? `<div class="peers">${st.peers.map(peerHTML).join("")}</div>` :
          `<div class="empty"><canvas id="empty-cv"></canvas><h3>Procurando outras máquinas…</h3><p>Abra o Nemesis na outra máquina, escolha <b>Já tenho uma chave</b> e digite a mesma chave de segurança desta.</p></div>`}
        ${wrong.map(s => `<div class="warn-line">${svg("alert")}<div><b>${esc(s.name || s.addr)}</b> <span class="mono">${esc(s.addr)}</span> está com outra chave de segurança. Use a mesma chave nas duas.</div></div>`).join("")}
      </div>
      <div class="section" style="--i:2">
        <h3>${svg("wifi")}Conectar pelo IP</h3>
        <div class="desc">Use quando as máquinas não se acham sozinhas, por exemplo com uma no cabo e outra no Wi-Fi em redes separadas.</div>
        <div class="add-row"><input class="input mono" id="addr" placeholder="192.168.0.12" spellcheck="false"><button class="btn" id="add-addr">${svg("plus")}Adicionar</button></div>
        ${st.manual.length ? `<div class="manual">${st.manual.map(a => `<span class="chip mono">${esc(a)}<button data-unmanual="${esc(a)}" title="Remover">${svg("x")}</button></span>`).join("")}</div>` : ""}
        ${failures.map(([a, why]) => `<div class="warn-line">${svg("alert")}<div><span class="mono">${esc(a)}</span>: ${esc(why)}.</div></div>`).join("")}
      </div>
    </div>`;
}

function bindMachines() {
  const cv = $("#empty-cv");
  if (cv) Twins.attach(cv, { line: 1, speed: 0.7 });
  $("#save-name").onclick = () => act(() => api("POST", "/api/name", { name: $("#name").value })).then(r => r && toast("Nome salvo"));
  $("#name").onkeydown = e => { if (e.key === "Enter") $("#save-name").click(); };
  const add = () => act(() => api("POST", "/api/manual", { addr: $("#addr").value })).then(r => r && toast("Endereço adicionado. Conectando…"));
  $("#add-addr").onclick = add;
  $("#addr").onkeydown = e => { if (e.key === "Enter") add(); };
  $$("[data-unmanual]").forEach(b => b.onclick = () => act(() => api("DELETE", "/api/manual?addr=" + encodeURIComponent(b.dataset.unmanual))));
  $$("[data-forget]").forEach(b => b.onclick = () => {
    if (b.dataset.armed) return act(() => api("DELETE", "/api/peers/" + b.dataset.forget));
    b.dataset.armed = "1";
    b.innerHTML = `${svg("trash")}Confirmar`;
    setTimeout(() => { if (b.isConnected) { delete b.dataset.armed; b.innerHTML = `${svg("trash")}Esquecer`; } }, 3000);
  });
}

function toggleRow(key, label, desc, on) {
  return `<div class="setting-row"><div><div class="sl">${label}</div><div class="sd">${desc}</div></div><button class="switch ${on ? "on" : ""}" data-opt="${key}"></button></div>`;
}

function settingsHTML() {
  const st = S.st, o = st.options;
  const key = S.draftKey ?? st.key;
  return `
    <div class="page-head"><div><h1>Ajustes</h1><div class="sub">Os ajustes valem para esta máquina. A chave e o layout precisam ser iguais em todas.</div></div></div>
    <div class="sections">
      <div class="section" style="--i:0">
        <h3>${svg("key")}Chave de segurança</h3>
        <div class="desc">Tudo que passa pela rede, mouse, teclado e área de transferência, é criptografado com esta chave. Digite a mesma chave em todas as máquinas.</div>
        <div class="key-row">
          <input class="input key" id="key" type="${S.showKey ? "text" : "password"}" value="${esc(key)}" spellcheck="false" autocomplete="off">
          <button class="btn icon" id="key-eye" title="${S.showKey ? "Ocultar" : "Mostrar"}">${svg(S.showKey ? "eyeOff" : "eye")}</button>
          <button class="btn icon" id="key-copy" title="Copiar">${svg("copy")}</button>
          <button class="btn" id="key-new">${svg("refresh")}Gerar nova</button>
          <button class="btn primary" id="key-save" ${S.draftKey === null ? "disabled" : ""}>Salvar</button>
        </div>
        <div class="fp">Impressão digital <b>${esc(st.fingerprint)}</b><span>deve aparecer igual nas outras máquinas</span></div>
      </div>
      <div class="section" style="--i:1">
        <h3>${svg("cursor")}Mouse e teclado</h3>
        <div class="desc">Como a troca entre máquinas se comporta.</div>
        ${toggleRow("paused", "Pausar a troca entre máquinas", "O mouse fica só nesta máquina até você retomar. Atalho: Ctrl+Alt+P.", o.paused)}
        ${toggleRow("hideCursor", "Esconder o cursor desta máquina quando ele estiver em outra", "Vale para os dois lados: some quando você leva o mouse daqui para outra máquina e quando volta de uma máquina que estava controlando esta. Reaparece quando o mouse volta ou quando alguém mexe no mouse ou teclado desta.", o.hideCursor)}
        ${toggleRow("switchWhileDragging", "Trocar de máquina com um botão do mouse pressionado", "Desligado, arrastar uma janela até a borda não leva o mouse para a outra máquina.", o.switchWhileDragging)}
        ${toggleRow("hotkeys", "Atalhos de teclado", "Ctrl+Alt+F1 a F4, Ctrl+Alt+L, Ctrl+Alt+P e Ctrl+Alt+R.", o.hotkeys)}
        ${toggleRow("keepAwake", "Manter as outras máquinas acordadas", "Enquanto você usa esta, as outras não entram em descanso de tela nem suspensão.", o.keepAwake)}
      </div>
      <div class="section" style="--i:2">
        <h3>${svg("clipboard")}Área de transferência</h3>
        <div class="desc">Arquivos copiados chegam quando o mouse entra na outra máquina e ficam prontos para colar, numa pasta temporária.</div>
        ${toggleRow("clipboard", "Compartilhar texto e imagens", "O que você copia numa máquina pode ser colado nas outras.", o.clipboard)}
        ${toggleRow("files", "Transferir arquivos e pastas copiados", "Copie no Explorador, leve o mouse para a outra máquina e cole.", o.files)}
        <div class="setting-row"><div><div class="sl">Limite por cópia</div><div class="sd">Cópias maiores que isso não são transferidas.</div></div>
          <div class="row"><input class="input num" id="limit" type="number" min="1" max="65536" value="${o.fileLimitMB}"><span class="muted">MB</span></div></div>
      </div>
      <div class="section" style="--i:3">
        <h3>${svg("volume")}Som</h3>
        <div class="desc">Para usar as duas máquinas como se fossem uma, deixe o som de todas sair por esta.</div>
        ${toggleRow("pullAudio", "Tocar o som das outras máquinas sempre nesta", "Esta máquina toca o som das outras o tempo todo, independente de onde o mouse está, e elas ficam mudas. Ligue só na máquina principal, onde você fica; deixe desligado nas outras.", o.pullAudio)}
      </div>
      <div class="section" style="--i:4">
        <h3>${svg("shield")}Sistema</h3>
        <div class="desc">O Nemesis roda como administrador para conseguir controlar janelas abertas como administrador, como o Gerenciador de Tarefas.</div>
        ${toggleRow("autostart", "Iniciar com o Windows", "Abre como administrador ao entrar no Windows, sem pedir confirmação, e conecta sozinho.", o.autostart)}
        ${toggleRow("remoteUAC", "Aceitar avisos de administrador (UAC) daqui", "Reserva para quando o controle seguro abaixo estiver inativo: move os avisos de Controle de Conta de Usuário para a tela normal. Reduz um pouco a proteção do UAC aqui.", o.remoteUAC)}
        <div class="setting-row"><div><div class="sl">Permissão de administrador</div><div class="sd">Sem ela o Windows bloqueia o mouse e o teclado em janelas abertas como administrador.</div></div>
          <span class="chip ${st.admin ? "solid" : ""}">${st.admin ? "Ativa" : "Ausente"}</span></div>
        <div class="setting-row"><div><div class="sl">Controle seguro</div><div class="sd">Um ajudante do sistema leva o mouse e o teclado das outras máquinas até a tela de bloqueio, os avisos do UAC e as janelas de administrador desta.</div></div>
          <span class="chip ${st.secureInput ? "solid" : ""}">${st.secureInput ? "Ativo" : "Inativo"}</span></div>
        <div class="setting-row"><div><div class="sl">Tarefa de inicialização</div><div class="sd">Aponta para o executável abaixo. Se mover o arquivo, abra o Nemesis uma vez no novo lugar.</div><div class="path">${esc(st.exe)}</div></div>
          <span class="chip ${st.autostartActive ? "solid" : ""}">${st.autostartActive ? "Registrada" : "Não registrada"}</span></div>
      </div>
      <div class="section" style="--i:5">
        <h3>${svg("keyboard")}Atalhos</h3>
        <div class="desc">Funcionam em qualquer máquina, inclusive com o mouse em outra.</div>
        <div class="keys">
          <div><kbd>Ctrl</kbd> <kbd>Alt</kbd> <kbd>F1</kbd>…<kbd>F4</kbd></div><span>Vai direto para a máquina, da esquerda para a direita no layout</span>
          <div><kbd>Ctrl</kbd> <kbd>Alt</kbd> <kbd>L</kbd></div><span>Bloqueia todas as máquinas</span>
          <div><kbd>Ctrl</kbd> <kbd>Alt</kbd> <kbd>P</kbd></div><span>Pausa ou retoma a troca entre máquinas</span>
          <div><kbd>Ctrl</kbd> <kbd>Alt</kbd> <kbd>R</kbd></div><span>Reconecta tudo</span>
        </div>
      </div>
    </div>`;
}

function bindSettings() {
  const keyIn = $("#key");
  keyIn.oninput = () => { S.draftKey = keyIn.value; $("#key-save").disabled = false; };
  keyIn.onkeydown = e => { if (e.key === "Enter") $("#key-save").click(); };
  $("#key-eye").onclick = () => { S.draftKey = keyIn.value === S.st.key ? S.draftKey : keyIn.value; S.showKey = !S.showKey; render(true); };
  $("#key-copy").onclick = () => navigator.clipboard.writeText(keyIn.value).then(() => toast("Chave copiada"));
  $("#key-new").onclick = async () => {
    const r = await act(() => api("GET", "/api/key/new"));
    if (!r) return;
    S.draftKey = r.key; S.showKey = true; render(true);
    toast("Nova chave gerada. Salve e digite a mesma na outra máquina.");
  };
  $("#key-save").onclick = async () => {
    const r = await act(() => api("POST", "/api/key", { key: keyIn.value }));
    if (r) { S.draftKey = null; render(true); toast("Chave salva. Reconectando…"); }
  };
  $$("[data-opt]").forEach(b => b.onclick = () => {
    const k = b.dataset.opt;
    b.classList.toggle("on");
    act(() => api("POST", "/api/options", { [k]: b.classList.contains("on") })).then(r => { if (!r) render(true); });
  });
  $("#limit").onchange = e => act(() => api("POST", "/api/options", { fileLimitMB: +e.target.value || 1 }));
}

function segHTML(name, options, value) {
  return `<div class="seg" data-seg="${name}"><span class="pill"></span>${options.map(([v, l]) => `<button data-v="${v}" class="${v === value ? "on" : ""}">${esc(l)}</button>`).join("")}</div>`;
}

function placePills(root) {
  requestAnimationFrame(() => $$(".seg", root).forEach(seg => {
    const on = $("button.on", seg), pill = $(".pill", seg);
    if (on && pill) { pill.style.left = on.offsetLeft + "px"; pill.style.width = on.offsetWidth + "px"; }
  }));
}

let onboardKey = "";
function showOnboarding() {
  if ($("#onboard")) return;
  const ob = document.createElement("div");
  ob.id = "onboard";
  ob.innerHTML = `<canvas class="ob-cv"></canvas>
    <div class="ob-card">
      <div class="ob-brand"><canvas class="ob-logo"></canvas><span class="pixel">NEMESIS</span></div>
      <h1>Um teclado, um mouse, todas as máquinas.</h1>
      <p class="muted">Dê um nome a esta máquina e escolha a chave de segurança. Todas as máquinas precisam da mesma chave.</p>
      <div class="ob-form">
        <label class="field"><span>Nome desta máquina</span><input class="input ob-name" id="ob-name" maxlength="32" spellcheck="false" value="${esc(S.st.self.name)}"></label>
        ${segHTML("ob-mode", [["new", "Primeira máquina"], ["join", "Já tenho uma chave"]], "new")}
        <label class="field"><span id="ob-key-label">Chave de segurança gerada</span>
          <div class="key-row"><input class="input key ob-key" id="ob-key" spellcheck="false" autocomplete="off" readonly><button class="btn icon lg" id="ob-copy" title="Copiar">${svg("copy")}</button></div></label>
        <div class="hint" id="ob-hint">Anote ou copie: você vai digitar esta chave na outra máquina.</div>
      </div>
      <button class="btn primary lg ob-go" id="ob-go">Conectar ${svg("chevron")}</button>
    </div>`;
  document.body.appendChild(ob);
  Twins.attach($(".ob-cv", ob), { line: 1, speed: 0.5 });
  Twins.attach($(".ob-logo", ob), { line: 1.1 });
  placePills(ob);
  const keyIn = $("#ob-key", ob);
  const setMode = async mode => {
    if (mode === "new") {
      if (!onboardKey) { const r = await act(() => api("GET", "/api/key/new")); onboardKey = r ? r.key : ""; }
      keyIn.value = onboardKey; keyIn.readOnly = true;
      $("#ob-key-label", ob).textContent = "Chave de segurança gerada";
      $("#ob-hint", ob).textContent = "Anote ou copie: você vai digitar esta chave na outra máquina.";
      $("#ob-copy", ob).style.display = "";
    } else {
      keyIn.value = ""; keyIn.readOnly = false; keyIn.focus();
      $("#ob-key-label", ob).textContent = "Chave de segurança da outra máquina";
      $("#ob-hint", ob).textContent = "Está em Ajustes → Chave de segurança na máquina que já usa o Nemesis.";
      $("#ob-copy", ob).style.display = "none";
    }
  };
  $("[data-seg=ob-mode]", ob).onclick = e => {
    const b = e.target.closest("button"); if (!b) return;
    $$("[data-seg=ob-mode] button", ob).forEach(x => x.classList.toggle("on", x === b));
    placePills(ob);
    setMode(b.dataset.v);
  };
  $("#ob-copy", ob).onclick = () => navigator.clipboard.writeText(keyIn.value).then(() => toast("Chave copiada"));
  const submit = async () => {
    const goBtn = $("#ob-go", ob);
    goBtn.disabled = true;
    const r = await act(() => api("POST", "/api/onboard", { name: $("#ob-name", ob).value, key: keyIn.value }));
    goBtn.disabled = false;
    if (r) toast("Pronto. Procurando as outras máquinas…");
  };
  $("#ob-go", ob).onclick = submit;
  keyIn.onkeydown = e => { if (e.key === "Enter") submit(); };
  setMode("new");
}

function hideOnboarding() {
  const ob = $("#onboard");
  if (!ob || ob.classList.contains("out")) return;
  ob.classList.add("out");
  setTimeout(() => ob.remove(), 600);
}

function connectEvents() {
  const es = new EventSource("/api/events?t=" + encodeURIComponent(TOKEN));
  es.onmessage = e => {
    const ev = JSON.parse(e.data);
    if (ev.type === "state") { S.st = ev.data; render(false); }
    const bar = $(".offline-bar"); if (bar) bar.remove();
  };
  es.onerror = () => {
    if (!$(".offline-bar")) {
      const bar = document.createElement("div");
      bar.className = "offline-bar";
      bar.textContent = "O Nemesis não está respondendo. Abra-o de novo pelo ícone da bandeja.";
      document.body.appendChild(bar);
    }
  };
}

(async () => {
  try {
    S.st = await api("GET", "/api/state");
    render(true);
  } catch (e) {
    toast(e.message, "error", 10000);
  }
  connectEvents();
})();
