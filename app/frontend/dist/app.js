// CFBTEL VPN for Mac — window logic. The Go side (window.go.main.App) talks to the background service.
'use strict';

const $ = (id) => document.getElementById(id);
const api = () => window.go.main.App;
const on = (name, fn) => window.runtime && window.runtime.EventsOn(name, fn);

const state = {
  status: null,
  selected: localStorage.getItem('office') || '',
  details: false,
  samples: {},   // tunnel name -> [{t, rx, tx}]
  rates: [],     // last 60 s of {down, up} for the shown office
  busy: {},      // tunnel name -> 'starting' | 'stopping' (clicked here, waiting for the service)
  error: '',
  info: { version: '', support: 'help@cfbtel.com', copyright: '' },
  update: null,
};

// ---------- helpers ----------
function fmtRate(b) {
  if (b >= 1 << 20) return (b / (1 << 20)).toFixed(2) + ' MB/s';
  if (b >= 100 << 10) return (b / 1024).toFixed(0) + ' KB/s';
  if (b >= 10 << 10) return (b / 1024).toFixed(1) + ' KB/s';
  return (b / 1024).toFixed(2) + ' KB/s';
}
function fmtBytes(n) {
  const u = ['B', 'KB', 'MB', 'GB', 'TB'];
  let i = 0;
  while (n >= 1024 && i < u.length - 1) { n /= 1024; i++; }
  return (i ? n.toFixed(1) : n) + ' ' + u[i];
}
function fmtClock(sec) {
  sec = Math.max(0, Math.floor(sec));
  const p = (x) => String(x).padStart(2, '0');
  return p(Math.floor(sec / 3600)) + ':' + p(Math.floor(sec / 60) % 60) + ':' + p(sec % 60);
}
function ago(unix) {
  if (!unix) return 'Waiting for the office';
  const d = Date.now() / 1000 - unix;
  if (d < 60) return '~' + Math.max(1, Math.round(d)) + ' sec ago';
  if (d < 3600) return '~' + Math.floor(d / 60) + ' min ago';
  return '~' + Math.floor(d / 3600) + ' h ago';
}
function displayName(t) {
  if (!t) return '';
  if (t.office) return t.office;
  return t.name.replace(/^CFBTEL-/, '').replace(/[-_]+/g, ' ');
}
function host(t) {
  if (!t || !t.endpoint) return '';
  return t.endpoint.replace(/:\d+$/, '').replace(/^\[|\]$/g, '');
}
let toastTimer;
function toast(msg, ok) {
  const el = $('toast');
  el.textContent = msg;
  el.classList.toggle('ok', !!ok);
  el.hidden = false;
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => (el.hidden = true), ok ? 4000 : 8000);
}
function errText(e) { return (e && (e.message || e)) + ''; }

function modal(title, bodyHTML, buttons) {
  return new Promise((resolve) => {
    $('m-title').textContent = title;
    $('m-body').innerHTML = bodyHTML;
    const box = $('m-btns');
    box.innerHTML = '';
    buttons.forEach((b, i) => {
      const el = document.createElement('button');
      el.className = 'big-btn small-btn ' + (b.primary ? 'cyan' : 'slate');
      el.textContent = b.label;
      el.onclick = () => { $('modal').hidden = true; resolve(b.value); };
      box.appendChild(el);
      if (b.primary) setTimeout(() => el.focus(), 0);
    });
    $('modal').hidden = false;
  });
}
document.addEventListener('keydown', (e) => {
  if (e.key === 'Escape' && !$('modal').hidden) {
    const btns = $('m-btns').querySelectorAll('button');
    btns[btns.length - 1].click();
  }
});
function esc(s) { const d = document.createElement('div'); d.textContent = s; return d.innerHTML; }

// ---------- tabs ----------
function showPage(name) {
  document.querySelectorAll('.page').forEach((p) => (p.hidden = p.dataset.page !== name));
  document.querySelectorAll('.tabs button').forEach((b) => b.setAttribute('aria-selected', b.dataset.page === name));
}
document.querySelectorAll('.tabs button').forEach((b) => (b.onclick = () => showPage(b.dataset.page)));

// ---------- home ----------
function tunnels() { return (state.status && state.status.tunnels) || []; }
function effState(t) { return state.busy[t.name] && t.state === 'off' ? state.busy[t.name] : t.state; }
function current() {
  const ts = tunnels();
  return ts.find((t) => t.state === 'on') || ts.find((t) => t.name === state.selected) || ts[0] || null;
}

function sample(ts) {
  const now = Date.now() / 1000;
  for (const t of ts) {
    const s = (state.samples[t.name] ||= []);
    if (t.state !== 'on') { s.length = 0; continue; }
    s.push({ t: now, rx: t.rx, tx: t.tx });
    if (s.length > 3) s.shift();
  }
}
function rate(name) {
  const s = state.samples[name];
  if (!s || s.length < 2) return null;
  const a = s[s.length - 2], b = s[s.length - 1];
  const dt = Math.max(0.2, b.t - a.t);
  return { down: Math.max(0, (b.rx - a.rx) / dt), up: Math.max(0, (b.tx - a.tx) / dt) };
}

function renderHome() {
  const ts = tunnels();
  const cur = current();
  const st = cur ? effState(cur) : 'none';
  const noOffice = ts.length === 0;

  // Status
  let title = 'Not connected', sub = 'Choose an office and connect', subClass = '';
  let dot = '';
  if (noOffice) { title = 'Welcome to CFBTEL VPN'; sub = 'Sign in with your work account to add your office'; }
  else if (st === 'on') { title = 'Securely connected'; sub = fmtClock(Date.now() / 1000 - cur.since); subClass = 'timer'; dot = 'on'; }
  else if (st === 'starting') { title = 'Connecting…'; sub = 'Reaching ' + displayName(cur); dot = 'wait'; }
  else if (st === 'stopping') { title = 'Disconnecting…'; sub = ''; dot = 'wait'; }
  if (state.error && st !== 'on') { sub = state.error; subClass = 'err'; }
  else if (cur && cur.error && st === 'off') { sub = cur.error; subClass = 'err'; }
  $('st-title-text').textContent = title;
  $('st-dot').hidden = !dot;
  $('st-dot').className = 'st-dot' + (dot === 'wait' ? ' wait' : '');
  $('st-sub').textContent = sub;
  $('st-sub').className = 'st-sub ' + subClass;

  // Card
  $('card').classList.toggle('on', st === 'on');
  $('card-name').textContent = cur ? displayName(cur) : 'No office yet';
  $('card-host').textContent = cur ? host(cur) : 'Your administrator gives you access';
  const btn = $('main-btn');
  btn.disabled = false;
  if (noOffice) { btn.textContent = 'Sign in to CFBTEL'; btn.className = 'big-btn cyan'; }
  else if (st === 'on') { btn.textContent = 'Disconnect'; btn.className = 'big-btn slate'; }
  else if (st === 'starting' || st === 'stopping') { btn.textContent = 'Please wait…'; btn.className = 'big-btn wait'; btn.disabled = true; }
  else { btn.textContent = 'Connect'; btn.className = 'big-btn cyan'; }

  // Traffic
  const r = cur && st === 'on' ? state.rates[state.rates.length - 1] : null;
  $('sp-down').textContent = fmtRate(r ? r.down : 0);
  $('sp-up').textContent = fmtRate(r ? r.up : 0);
  $('sp-hs').textContent = cur && st === 'on' ? 'Handshake ' + ago(cur.handshake) : '';
  $('details-btn').textContent = state.details ? 'Show graph' : 'More details';
  $('details').hidden = !state.details;
  $('graph-empty').hidden = state.details || (st === 'on' && state.rates.length > 1);
  $('graph-empty').textContent = st === 'on' ? 'Measuring traffic…' : 'Connect to see live traffic';
  if (cur) {
    $('d-rx').textContent = st === 'on' ? fmtBytes(cur.rx) : '—';
    $('d-tx').textContent = st === 'on' ? fmtBytes(cur.tx) : '—';
    $('d-since').textContent = st === 'on' ? new Date(cur.since * 1000).toLocaleString([], { dateStyle: 'medium', timeStyle: 'short' }) : '—';
    $('d-addr').textContent = (cur.address || []).join(', ') || '—';
    $('d-ep').textContent = cur.endpoint || '—';
  }
  drawGraph();

  // Offices list
  const ul = $('offices');
  ul.innerHTML = '';
  for (const t of ts) {
    const s = effState(t);
    const li = document.createElement('li');
    if (cur && t.name === cur.name) li.className = 'sel';
    const label = s === 'on' ? 'Connected' : s === 'starting' ? 'Connecting…' : s === 'stopping' ? 'Disconnecting…' : 'Connect';
    const cls = s === 'on' ? 'on' : s === 'off' ? '' : 'wait';
    li.innerHTML = `<span class="dot ${cls}"></span><span class="name"></span><button class="act ${cls}"></button><button class="more" title="More" aria-label="More for this office">⋯</button>`;
    li.querySelector('.name').textContent = displayName(t);
    li.querySelector('.act').textContent = label;
    li.onclick = (e) => {
      if (e.target.closest('button')) return;
      state.selected = t.name; localStorage.setItem('office', t.name); state.error = ''; renderHome();
    };
    li.querySelector('.act').onclick = () => {
      state.selected = t.name; localStorage.setItem('office', t.name);
      if (s === 'off') connect(t); else if (s === 'on') disconnect(t);
    };
    li.querySelector('.more').onclick = () => officeMenu(t);
    ul.appendChild(li);
  }
  $('add-office').hidden = noOffice;
}

function drawGraph() {
  const c = $('graph');
  const dpr = window.devicePixelRatio || 1;
  const w = c.clientWidth, h = c.clientHeight;
  if (c.width !== w * dpr) { c.width = w * dpr; c.height = h * dpr; }
  const g = c.getContext('2d');
  g.setTransform(dpr, 0, 0, dpr, 0, 0);
  g.clearRect(0, 0, w, h);
  g.strokeStyle = '#24405F';
  g.lineWidth = 1;
  for (let i = 1; i < 4; i++) { const y = Math.round((h * i) / 4) + 0.5; g.beginPath(); g.moveTo(0, y); g.lineTo(w, y); g.stroke(); }
  const rs = state.rates;
  if (rs.length < 2) return;
  const peak = Math.max(1024 * 8, ...rs.map((r) => Math.max(r.down, r.up))) * 1.15;
  const step = w / 59;
  const x0 = w - (rs.length - 1) * step;
  const line = (key, color, fill) => {
    g.beginPath();
    rs.forEach((r, i) => { const x = x0 + i * step, y = h - 2 - (r[key] / peak) * (h - 6); i ? g.lineTo(x, y) : g.moveTo(x, y); });
    g.strokeStyle = color; g.lineWidth = 2; g.lineJoin = 'round'; g.stroke();
    g.lineTo(w, h); g.lineTo(x0, h); g.closePath();
    const grad = g.createLinearGradient(0, 0, 0, h);
    grad.addColorStop(0, fill); grad.addColorStop(1, 'rgba(19,44,71,0)');
    g.fillStyle = grad; g.fill();
  };
  line('up', '#F5A524', 'rgba(245,165,36,.16)');
  line('down', '#2FD3A0', 'rgba(47,211,160,.22)');
}

async function refresh() {
  try {
    state.status = await api().Status();
    if (state.error === serviceDown) state.error = '';
  } catch (e) {
    state.status = state.status || { tunnels: [] };
    state.error = serviceDown = errText(e);
  }
  for (const t of tunnels()) if (state.busy[t.name] && t.state !== 'off') delete state.busy[t.name];
  sample(tunnels());
  const cur = current();
  const r = cur && cur.state === 'on' ? rate(cur.name) : null;
  if (cur && cur.name !== state.ratesFor) { state.rates = []; state.ratesFor = cur.name; }
  if (r) { state.rates.push(r); if (state.rates.length > 60) state.rates.shift(); }
  if (!cur || cur.state !== 'on') state.rates = [];
  renderHome();
}
let serviceDown = '';

async function connect(t) {
  state.error = '';
  for (const o of tunnels()) if (o.state === 'on' && o.name !== t.name) { state.busy[o.name] = 'stopping'; await api().Disconnect(o.name).catch(() => {}); delete state.busy[o.name]; }
  state.busy[t.name] = 'starting';
  renderHome();
  try { await api().Connect(t.name); } catch (e) { state.error = errText(e); toast(state.error); }
  delete state.busy[t.name];
  refresh();
}
async function disconnect(t) {
  state.busy[t.name] = 'stopping';
  renderHome();
  try { await api().Disconnect(t.name); } catch (e) { toast(errText(e)); }
  delete state.busy[t.name];
  refresh();
}
let signingIn = false;
async function signIn() {
  if (signingIn) { toast('A sign-in is already open in your browser. Finish it there.'); return; }
  signingIn = true;
  state.error = '';
  const btn = $('main-btn');
  if (tunnels().length === 0) { btn.textContent = 'Finish signing in in your browser…'; btn.className = 'big-btn wait'; btn.disabled = true; }
  toast('Your browser opened the CFBTEL VPN page. Sign in there and pick your office.', true);
  try {
    const name = await api().SignIn();
    state.selected = name; localStorage.setItem('office', name);
    toast("You're connected. The office was added and turned on.", true);
  } catch (e) { state.error = errText(e); toast(state.error); }
  signingIn = false;
  refresh();
}
async function officeMenu(t) {
  const v = await modal(displayName(t), `<p>Office address: ${esc(host(t) || '—')}<br>Tunnel: ${esc(t.name)}</p><p class="small">Removing it disconnects and forgets this office on this Mac. You need to be an administrator of this Mac.</p>`,
    [{ label: 'Remove from this Mac', value: 'remove' }, { label: 'Close', value: '', primary: true }]);
  if (v !== 'remove') return;
  try {
    if (await api().Remove(t.name, t.office)) { toast('Removed ' + displayName(t) + '.', true); if (state.selected === t.name) state.selected = ''; }
  } catch (e) { toast(errText(e)); }
  refresh();
}

$('main-btn').onclick = () => {
  const cur = current();
  if (!cur) return signIn();
  const s = effState(cur);
  if (s === 'on') disconnect(cur); else if (s === 'off') connect(cur);
};
$('add-office').onclick = signIn;
$('details-btn').onclick = () => { state.details = !state.details; renderHome(); };

// ---------- speed test ----------
let speedRunning = false;
const phaseText = { latency: 'Measuring ping…', download: 'Measuring download…', upload: 'Measuring upload…', done: 'Done' };
function mbps(v) { return v ? (v >= 100 ? v.toFixed(0) : v.toFixed(1)) : '—'; }
function showResult(r) {
  $('r-down').textContent = r.DownMbps ? mbps(r.DownMbps) + ' Mbps' : '—';
  $('r-up').textContent = r.UpMbps ? mbps(r.UpMbps) + ' Mbps' : '—';
  $('r-ping').textContent = r.PingMs ? r.PingMs.toFixed(0) + ' ms' : '—';
  $('r-jit').textContent = r.JitterMs ? r.JitterMs.toFixed(1) + ' ms' : '—';
  const bits = [];
  if (r.Server) bits.push('Cloudflare ' + r.Server);
  if (r.ISP) bits.push(r.ISP);
  if (r.IP) bits.push(r.IP);
  if (bits.length) $('r-meta').textContent = 'Measured on ' + bits.join(' · ');
}
on('speed:progress', (p) => {
  $('sp-phase').textContent = phaseText[p.phase] || '…';
  $('sp-bar').style.width = Math.round(p.fraction * 100) + '%';
  $('sp-live').textContent = p.phase === 'latency' ? '—' : mbps(p.mbps);
  showResult(p.result);
});
$('speed-btn').onclick = async () => {
  if (speedRunning) { api().StopSpeedTest(); return; }
  speedRunning = true;
  $('speed-btn').textContent = 'Stop';
  $('speed-btn').className = 'big-btn slate';
  ['r-down', 'r-up', 'r-ping', 'r-jit'].forEach((id) => ($(id).textContent = '—'));
  try {
    const r = await api().SpeedTest();
    showResult(r);
    $('sp-live').textContent = mbps(r.DownMbps);
    $('sp-phase').textContent = 'Download speed';
  } catch (e) {
    $('sp-phase').textContent = errText(e);
  }
  $('sp-bar').style.width = '0';
  speedRunning = false;
  $('speed-btn').textContent = 'Test again';
  $('speed-btn').className = 'big-btn cyan';
};

// ---------- diagnostics ----------
const icons = {
  ok: '<svg class="ico" viewBox="0 0 16 16" width="16" height="16"><circle cx="8" cy="8" r="7" fill="#2FD3A0"/><path d="M4.8 8.2 7 10.3l4.2-4.6" fill="none" stroke="#0E2238" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"/></svg>',
  warn: '<svg class="ico" viewBox="0 0 16 16" width="16" height="16"><path d="M8 1.5 15 14H1z" fill="#F5C54A"/><path d="M8 6v3.6M8 11.6v.2" stroke="#0E2238" stroke-width="1.8" stroke-linecap="round"/></svg>',
  fail: '<svg class="ico" viewBox="0 0 16 16" width="16" height="16"><circle cx="8" cy="8" r="7" fill="#FF7A7A"/><path d="M5.5 5.5l5 5M10.5 5.5l-5 5" stroke="#0E2238" stroke-width="1.8" stroke-linecap="round"/></svg>',
};
let lastGroup = '';
function addCheck(c) {
  const ul = $('checks');
  if (c.group !== lastGroup) {
    lastGroup = c.group;
    const g = document.createElement('li');
    g.className = 'group';
    g.textContent = c.group;
    ul.appendChild(g);
  }
  const li = document.createElement('li');
  li.className = 'chk';
  li.innerHTML = icons[c.status] + '<span class="n"></span><span class="d"></span>';
  li.querySelector('.n').textContent = c.name;
  li.querySelector('.d').textContent = c.detail;
  ul.appendChild(li);
}
let diagRunning = false;
$('diag-run').onclick = async () => {
  if (diagRunning) return;
  diagRunning = true;
  lastGroup = '';
  $('checks').innerHTML = '';
  $('support').hidden = true;
  $('diag-run').textContent = 'Checking…';
  $('diag-run').className = 'big-btn wait';
  const off = on('diag:check', addCheck);
  try {
    const r = await api().RunDiagnostics();
    $('checks').innerHTML = '';
    lastGroup = '';
    r.checks.forEach(addCheck);
    $('diag-sub').textContent = r.problems || r.warnings
      ? `${r.problems} problem(s), ${r.warnings} warning(s). Send the report to CFBTEL support if you need help.`
      : 'Everything looks good.';
    $('support').hidden = false;
  } catch (e) { toast(errText(e)); }
  if (off) off();
  diagRunning = false;
  $('diag-run').textContent = 'Run the checks again';
  $('diag-run').className = 'big-btn cyan';
};
function form() { return { name: $('f-name').value.trim(), email: $('f-email').value.trim(), subject: '', message: $('f-msg').value.trim() }; }
$('support').onsubmit = async (e) => {
  e.preventDefault();
  const f = form();
  if (!f.email) { $('f-status').textContent = 'Add your email so CFBTEL can answer you.'; $('f-email').focus(); return; }
  localStorage.setItem('contact', JSON.stringify({ name: f.name, email: f.email }));
  $('f-send').disabled = true;
  $('f-status').textContent = 'Sending…';
  try {
    const r = await api().SendReport(f);
    if (r.emailed) { $('f-status').textContent = `Sent to CFBTEL support. Your reference is ${r.reference} — we'll answer at ${f.email}.`; $('f-msg').value = ''; }
    else { await api().EmailReport(f, r.reference); $('f-status').textContent = `Saved as ${r.reference}, but CFBTEL couldn't email it — finish sending it in the email that just opened.`; }
  } catch (err) {
    $('f-status').textContent = errText(err) + ' — sending it by email instead.';
    api().EmailReport(f, '').catch(() => {});
  }
  $('f-send').disabled = false;
};
$('f-email-btn').onclick = async () => {
  try { await api().EmailReport(form(), ''); $('f-status').textContent = 'The report is on your clipboard and Desktop; an email to support opened.'; }
  catch (e) { toast(errText(e)); }
};
$('f-copy').onclick = async () => {
  try { await api().CopyReport(); toast('The report is on the clipboard.', true); } catch (e) { toast(errText(e)); }
};
try { const c = JSON.parse(localStorage.getItem('contact') || '{}'); $('f-name').value = c.name || ''; $('f-email').value = c.email || ''; } catch (_) {}

// ---------- updates, help, about ----------
function setUpdate(info) {
  state.update = info;
  $('update-banner').hidden = !(info && info.available);
  if (info && info.available) $('update-text').textContent = `CFBTEL VPN ${info.version} is ready to install.`;
  $('ver').textContent = 'CFBTEL VPN ' + state.info.version + (info && info.available ? ' · update ready' : '');
}
async function checkUpdates(quiet) {
  if (!quiet) $('ft-update').textContent = 'Checking…';
  try {
    const info = await api().CheckUpdate();
    setUpdate(info);
    if (!quiet) {
      if (info.available) installUpdate();
      else toast(`You have the latest version (${info.current}).`, true);
    }
  } catch (e) { if (!quiet) toast(errText(e)); }
  $('ft-update').textContent = 'Check for updates';
}
async function installUpdate() {
  const info = state.update;
  const on = tunnels().filter((t) => t.state === 'on').map(displayName);
  let text = `<p>CFBTEL VPN ${esc(info.version)} is ready to install. You have ${esc(info.current)}.</p>`;
  text += on.length
    ? `<p>While it installs, the VPN (${esc(on.join(', '))}) disconnects for a moment and then reconnects by itself.</p>`
    : '<p>CFBTEL VPN restarts by itself after the installer finishes.</p>';
  text += '<p class="small">The Mac installer opens and asks for your Mac password.</p>';
  if ((await modal('Update CFBTEL VPN', text, [{ label: 'Later', value: false }, { label: 'Install now', value: true, primary: true }])) !== true) return;
  $('update-text').textContent = 'Downloading the update…';
  try { await api().InstallUpdate(); $('update-text').textContent = 'The installer is open — follow its steps.'; }
  catch (e) { toast(errText(e)); setUpdate(state.update); }
}
on('update:available', setUpdate);
on('update:progress', (p) => { $('update-text').textContent = p >= 100 ? 'Opening the installer…' : `Downloading the update… ${p}%`; });
on('do:update-check', () => checkUpdates(false));
on('show:page', showPage);
on('show:about', () => about());
$('update-install').onclick = installUpdate;
$('ft-update').onclick = () => checkUpdates(false);
$('ft-help').onclick = () => api().OpenURL('mailto:' + state.info.support + '?subject=' + encodeURIComponent('CFBTEL VPN for Mac'));
async function about() {
  const v = await modal('About CFBTEL VPN',
    `<div class="about-head"><img src="icon.png" alt=""><div><b>CFBTEL VPN ${esc(state.info.version)}</b><br><span class="small">for Mac</span></div></div>
     <p>${esc(state.info.copyright)}<br>Support: <a href="#" id="about-mail" style="color:var(--link)">${esc(state.info.support)}</a></p>
     <p class="small">Uses WireGuard® technology. WireGuard is a registered trademark of Jason A. Donenfeld.</p>`,
    [{ label: 'Open-source licenses', value: 'lic' }, { label: 'Close', value: '', primary: true }]);
  if (v === 'lic') {
    const text = await api().Licenses();
    await modal('Open-source licenses', `<pre>${esc(text)}</pre>`, [{ label: 'Close', value: '', primary: true }]);
  }
}
document.addEventListener('click', (e) => { if (e.target.id === 'about-mail') { e.preventDefault(); api().OpenURL('mailto:' + state.info.support); } });
$('ft-about').onclick = about;

// ---------- start ----------
async function start() {
  try { state.info = await api().Info(); } catch (_) {}
  $('ver').textContent = 'CFBTEL VPN ' + state.info.version;
  await refresh();
  setInterval(refresh, 1000);
  setInterval(() => { if (!document.hidden && tunnels().some((t) => t.state === 'on')) renderHome(); }, 250);
}
if (window.go) start();
else if (window.CFBTEL_DEMO) window.CFBTEL_DEMO(start);
