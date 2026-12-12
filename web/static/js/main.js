import { api, Session } from './net.js';
import { GridMap } from './map.js';
import { Sound } from './audio.js';

const $ = (id) => document.getElementById(id);
const ROMAN = ['I', 'II', 'III', 'IV', 'V'];
const UPGRADES = [
  { kind: 'mint', label: 'MINT', what: 'GROWS FASTER', dx: -78, dy: -46 },
  { kind: 'bulwark', label: 'BULWARK', what: 'BLUNTS ATTACKS', dx: 78, dy: -46 },
  { kind: 'relay', label: 'RELAY', what: 'SENDS FASTER', dx: -78, dy: 58 },
];

const map = new GridMap($('map'), $('labels'));
window.__hlp = { map }; // handy for debugging and automated checks
const sound = new Sound();
let session = null;
let init = null;
let state = null;
let totalBase = 0, totalRate = 0, totalAt = 0;
let seenEvent = null;
let lastPhase = 0;
let rivals = 2;
let sendFrac = 0.5;
let linkFrom = -1;
let ended = false;
const done = new Set();

// ---------- formatting ----------
function fmt(m) {
  const neg = m < 0;
  const t = Math.round(Math.abs(m));
  return `${neg ? '-' : ''}${Math.floor(t / 60)}:${String(t % 60).padStart(2, '0')}`;
}
const esc = (t) => String(t).replace(/[&<>"]/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;' }[c]));

function show(id) {
  for (const s of document.querySelectorAll('.screen')) s.classList.toggle('active', s.id === id);
}

let toastTimer = 0;
function toast(msg) {
  const t = $('toast');
  t.textContent = msg.toUpperCase();
  t.classList.add('show');
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => t.classList.remove('show'), 2200);
}

// ---------- menu ----------
const BOOT = [
  'MINISTRY OF CONTINUITY // TERMINAL 7731',
  'CHECKING CHRONOMETRIC LINK ........ OK',
  'GLOBAL RESERVE ..................... DECLINING',
  'CITIZEN ALLOCATION ................. PENDING',
  'REMEMBER: TIME IS NOT WASTED. TIME IS SPENT.',
];
async function bootText() {
  const el = $('boot');
  el.textContent = '';
  for (const line of BOOT) {
    for (const ch of line) { el.textContent += ch; await new Promise((r) => setTimeout(r, 6)); }
    el.textContent += '\n';
  }
}

function callsign() {
  const v = $('name').value.trim().toUpperCase();
  localStorage.setItem('hlp.callsign', v);
  return v || 'CITIZEN';
}
function menuError(e) { $('menu-error').textContent = e ? String(e.message || e).toUpperCase() : ''; }

for (const b of document.querySelectorAll('.pick')) {
  b.addEventListener('click', () => {
    rivals = Number(b.dataset.rivals);
    document.querySelectorAll('.pick').forEach((x) => x.classList.toggle('on', x === b));
  });
}
$('go-skirmish').addEventListener('click', () => begin(() => api('/api/skirmish', { name: callsign(), rivals })));
$('go-host').addEventListener('click', () => begin(() => api('/api/rooms', { name: callsign() })));
$('go-join').addEventListener('click', () => {
  const code = $('code').value.trim().toUpperCase();
  if (code.length !== 5) return menuError('ENTER A FIVE CHARACTER CODE');
  begin(() => api(`/api/rooms/${code}/join`, { name: callsign() }));
});
$('code').addEventListener('keydown', (e) => { if (e.key === 'Enter') $('go-join').click(); });

async function begin(request) {
  sound.start();
  menuError(null);
  try {
    const r = await request();
    connect(r.room, r.token);
  } catch (e) {
    menuError(e);
  }
}

function connect(room, token) {
  session?.close();
  session = new Session(room, token);
  sessionStorage.setItem('hlp.session', JSON.stringify({ room, token }));
  ended = false;
  seenEvent = null;
  lastPhase = 0;
  session.connect({
    onInit(data) {
      if (!init) { init = data; map.setup(data); } else init.you = data.you;
    },
    onState,
    onLost() {
      sessionStorage.removeItem('hlp.session');
      if (!ended) { show('menu'); menuError('CONNECTION TO THE GRID WAS LOST'); }
    },
  });
}

// ---------- lobby ----------
$('add-ai').addEventListener('click', () => command('add_ai'));
$('start').addEventListener('click', () => command('start'));

function renderLobby(s) {
  show('lobby');
  $('lobby-code').textContent = s.room.code;
  $('lobby-count').textContent = s.players.length;
  $('lobby-players').innerHTML = s.players.map((p) =>
    `<li><i class="sw" style="background:${p.color}"></i><span class="nm">${esc(p.name)}</span>
     <span class="tag">${p.ai ? 'AI' : p.id === init?.you ? 'YOU' : 'CITIZEN'}</span></li>`).join('');
  $('host-controls').style.display = s.room.host ? '' : 'none';
  $('lobby-wait').style.display = s.room.host ? 'none' : '';
  $('add-ai').disabled = s.players.length >= 4;
  $('start').disabled = s.players.length < 2;
}

async function command(type, extra) {
  if (!session) return false;
  try {
    await session.send(type, extra);
    return true;
  } catch (e) {
    toast(e.message);
    sound.bad();
    if (state?.status === 'lobby') $('lobby-error').textContent = e.message.toUpperCase();
    return false;
  }
}

// ---------- map wiring ----------
function absorb(nodeId) {
  const n = state.nodes[nodeId];
  let a = 1 - 0.15 * n.bulwark;
  const capital = state.players.some((p) => p.alive && p.hq === nodeId && p.id === n.owner);
  if (capital) a *= 0.75;
  return a;
}

map.dragLabel = (from, over, route) => {
  if (!state) return '';
  if (route) {
    if (over < 0) return `TRADE ROUTE · COSTS ${fmt(init.routeCost)}`;
    const mine = state.nodes[over].owner === init.you;
    return mine ? `OPEN TRADE ROUTE · ${fmt(init.routeCost)}` : 'ROUTES ONLY LINK YOUR CITIES';
  }
  const amt = Math.floor(state.nodes[from].time * sendFrac);
  if (over < 0) return `SEND ${fmt(amt)}`;
  const n = state.nodes[over];
  const name = init.nodes[over].name;
  if (n.owner === init.you) return `REINFORCE ${name} +${fmt(amt)}`;
  const lands = amt * absorb(over) * 0.85; // rough allowance for transit decay
  const verdict = lands > n.time ? 'SHOULD TAKE IT' : `NEEDS ~${fmt(n.time / absorb(over) / 0.85 - amt + 1)} MORE`;
  return `SEND ${fmt(amt)} → ${name} · ${verdict}`;
};

map.onSend = async (from, to) => {
  if (await command('send', { from, to, frac: sendFrac })) sound.dispatch();
};
map.onRoute = async (a, b) => {
  if (await command('route', { from: a, to: b })) { sound.good(); markDone('route'); }
};
map.onSelect = async (id) => {
  if (linkFrom >= 0) {
    const a = linkFrom;
    linkFrom = -1;
    document.body.classList.remove('linking');
    if (id >= 0 && id !== a) {
      map.select(-1);
      if (await command('route', { from: a, to: id })) { sound.good(); markDone('route'); }
      return;
    }
  }
  renderRing();
  renderSelected();
};

function setFrac(f) {
  sendFrac = f;
  document.querySelectorAll('#send-frac button').forEach((b) => b.classList.toggle('on', Number(b.dataset.frac) === f));
}
document.querySelectorAll('#send-frac button').forEach((b) => b.addEventListener('click', () => setFrac(Number(b.dataset.frac))));

// ---------- upgrade ring ----------
function renderRing() {
  const ring = $('ring');
  const id = map.selectedNode;
  const n = state && id >= 0 ? state.nodes[id] : null;
  if (!n || n.owner !== init.you || state.status !== 'running') { ring.classList.remove('show'); ring.innerHTML = ''; return; }
  const html = UPGRADES.map((u) => {
    const tier = n[u.kind];
    const max = tier >= init.maxTier;
    const cost = max ? 0 : init.upgradeCost[tier];
    const dots = '●'.repeat(tier) + '○'.repeat(init.maxTier - tier);
    return `<button data-up="${u.kind}" style="left:${u.dx}px;top:${u.dy}px" ${max || n.time < cost ? 'disabled' : ''}>
      <b>${u.label}</b><span class="tiers">${dots}</span><br>${max ? 'MAXED' : `${fmt(cost)} · ${u.what}`}</button>`;
  });
  const routeFull = n.routes >= init.maxRoutes;
  html.push(`<button data-up="route" style="left:78px;top:58px" ${routeFull || n.time < init.routeCost ? 'disabled' : ''}>
    <b>ROUTE</b><span class="tiers">${'●'.repeat(n.routes)}${'○'.repeat(init.maxRoutes - n.routes)}</span><br>${routeFull ? 'FULL' : `${fmt(init.routeCost)} · PICK A CITY`}</button>`);
  // only rebuild when something changed, so buttons stay clickable
  if (ring.dataset.sig !== html.join('')) { ring.innerHTML = html.join(''); ring.dataset.sig = html.join(''); }
  ring.classList.add('show');
}

$('ring').addEventListener('pointerdown', async (e) => {
  const b = e.target.closest('button');
  if (!b || b.disabled) return;
  e.stopPropagation();
  const kind = b.dataset.up;
  if (kind === 'route') {
    linkFrom = map.selectedNode;
    document.body.classList.add('linking');
    toast('CLICK ANOTHER OF YOUR CITIES TO LINK IT');
    return;
  }
  if (await command('upgrade', { node: map.selectedNode, kind })) {
    sound.good();
    if (kind === 'mint') markDone('mint');
  }
});

// ---------- game state ----------
function onState(s) {
  state = s;
  if (s.status === 'lobby') return renderLobby(s);
  if (!$('hud').classList.contains('active') && !ended) show('hud');

  const y = s.you;
  totalBase = y.total;
  totalRate = y.alive && s.status === 'running' ? y.rate : 0;
  totalAt = performance.now();

  map.update(s, fmt);
  renderTop(s);
  renderPlayers(s);
  renderSelected();
  renderRing();
  renderEvents(s);
  renderCoach(s);
  $('broadcast').textContent = s.broadcast;

  const luc = y.lucidity;
  document.body.classList.toggle('lucid-low', luc < 45);
  document.body.classList.toggle('lucid-crit', luc < 25);
  sound.setTension(Math.min(1, s.phase / 4 * 0.6 + (1 - luc / 100) * 0.4));

  if (s.phase !== lastPhase && s.status === 'running') { sound.phase(); lastPhase = s.phase; }
  if (s.status === 'over' && !ended) {
    ended = true;
    setTimeout(() => renderEnd(s), 1200);
  }
}

function renderTop(s) {
  const y = s.you;
  $('rates').innerHTML = y.alive
    ? `<span class="up">+${y.rate.toFixed(1)} MIN/S</span> · ${y.nodes} ${y.nodes === 1 ? 'CITY' : 'CITIES'}`
    : '<span class="down">YOU HAVE NO TIME LEFT. YOU MAY WATCH.</span>';
  const l = $('lucidity');
  l.style.width = `${y.lucidity}%`;
  l.className = y.lucidity < 25 ? 'crit' : y.lucidity < 45 ? 'warn' : '';
  $('lucidity-n').textContent = Math.round(y.lucidity);
  $('debt').textContent = fmt(y.debt);
  $('debt').style.color = y.debt > 0 ? 'var(--red)' : '';
  $('stimulus').disabled = !y.alive || y.stimulus >= y.maxStimulus;
  $('stimulus').textContent = `STIMULUS +${fmt(init.stimulus)} (${y.maxStimulus - y.stimulus})`;
  $('repay').disabled = !y.alive || y.debt <= 0;
  $('phase').textContent = `PHASE ${ROMAN[Math.min(4, s.phase)]}`;
  $('phase-left').textContent = s.status === 'running'
    ? (s.phase < 4 ? `INFLATION IN ${Math.ceil(s.phaseLeft)}s` : `FINAL COUNT IN ${Math.ceil(s.phaseLeft)}s`)
    : 'ALLOCATION CLOSED';
  $('phase-pips').innerHTML = ROMAN.map((_, i) => `<i class="${i < s.phase ? 'spent' : i === s.phase ? 'on' : ''}"></i>`).join('');
}

function renderPlayers(s) {
  $('players').innerHTML = s.players.map((p) => {
    const you = p.id === init.you;
    return `<li class="${p.alive ? '' : 'dead'}"><i class="sw" style="background:${p.color}"></i>
      <span class="nm">${esc(p.name)}${you ? ' ◂' : ''}</span>
      <span class="tag">${p.alive ? (you ? '' : '~') + fmt(p.total) : 'GONE'} · ${p.nodes}C</span></li>`;
  }).join('');
}

function renderSelected() {
  const id = map.selectedNode;
  if (!state || id < 0 || !init) { $('selected').textContent = 'CLICK A CITY ON THE MAP.'; return; }
  const d = init.nodes[id], n = state.nodes[id];
  const owner = n.owner >= 0 ? state.players[n.owner] : null;
  const zone = init.zones[d.zone];
  const mine = n.owner === init.you;
  const ups = ['mint', 'bulwark', 'relay'].map((k) => `${k.toUpperCase()} ${'●'.repeat(n[k])}${'○'.repeat(init.maxTier - n[k])}`).join('<br>');
  $('selected').innerHTML = `<b>${esc(d.name)}</b>${d.kind === 'bank' ? ' · TIME BANK' : ''}<br>
    HELD BY <b style="color:${owner ? owner.color : ''}">${owner ? esc(owner.name) : 'NO ONE'}</b><br>
    TIME <b>${fmt(n.time)}</b> / ${fmt(n.cap)}${n.owner >= 0 ? ` · ${n.rate >= 0 ? '+' : ''}${n.rate.toFixed(2)}/S` : ''}<br>
    ZONE <b>${zone.name}</b> · YIELD ×${zone.yield.toFixed(2)}<br>
    ROUTES <b>${n.routes}/${init.maxRoutes}</b>${d.kind === 'bank' ? '<br><b>IMMUNE TO INFLATION</b>' : ''}
    <div class="ups">${ups}</div>
    ${mine ? '' : n.owner >= 0 ? `<br>TO TAKE IT, LAND MORE THAN <b>${fmt(n.time / absorb(id))}</b>.` : `<br>LAND MORE THAN <b>${fmt(n.time)}</b> TO TAKE IT.`}`;
}

function renderEvents(s) {
  const ev = s.events || [];
  const key = (e) => `${e.t}|${e.text}`;
  const lastIdx = seenEvent ? ev.findIndex((e) => key(e) === seenEvent) : ev.length - 1;
  const fresh = ev.slice(lastIdx + 1);
  if (seenEvent && fresh.length) {
    if (fresh.some((e) => e.kind === 'bad' || e.kind === 'trace')) sound.bad();
    else if (fresh.some((e) => e.kind === 'good')) sound.good();
    if (fresh.some((e) => e.text.startsWith('YOU TOOK'))) markDone('rival');
  }
  if (ev.length) seenEvent = key(ev[ev.length - 1]);
  $('events').innerHTML = ev.slice(-7).reverse().map((e) => `<li class="${e.kind}">${esc(e.text)}</li>`).join('');
}

// ---------- coach ----------
const STEPS = [
  { id: 'expand', text: 'Drag from your capital onto a nearby grey city to take it.' },
  { id: 'mint', text: 'Click one of your cities and buy a MINT.' },
  { id: 'route', text: 'Shift-drag between two of your cities to open a trade route.' },
  { id: 'rival', text: 'Take a city from a rival.' },
  { id: 'win', text: 'Hold the most time when phase V ends, or take everything.' },
];
function markDone(id) { done.add(id); }
function renderCoach(s) {
  if (s.you.nodes >= 2) markDone('expand');
  if (s.nodes.some((n) => n.owner === init.you && n.mint > 0)) markDone('mint');
  if (s.routes.some((r) => r.owner === init.you)) markDone('route');
  let current = false;
  $('steps').innerHTML = STEPS.map((st) => {
    const isDone = done.has(st.id);
    const cls = isDone ? 'done' : !current ? ((current = true), 'now') : '';
    return `<li class="${cls}">${st.text}</li>`;
  }).join('');
}

function renderEnd(s) {
  const ranked = [...s.players].sort((a, b) => (b.alive - a.alive) || (b.total - a.total));
  const won = s.winner === init.you;
  const title = won ? 'YOU ARE CONTINUOUS' : s.you.alive ? 'YOU ENDURED. IT WAS NOT ENOUGH.' : 'YOUR TIME HAS RUN OUT';
  $('end-title').textContent = title;
  $('end-title').dataset.text = title;
  $('end-rank').innerHTML = ranked.map((p) => `<li class="${p.alive ? '' : 'dead'}"><i class="sw" style="background:${p.color}"></i>
    <span class="nm">${esc(p.name)}${p.id === s.winner ? ' ★' : ''}</span><span class="tag">${p.alive ? fmt(p.total) : 'GONE'} · ${p.nodes}C</span></li>`).join('');
  $('ring').classList.remove('show');
  show('end');
  if (won) sound.good(); else sound.bad();
}

$('again').addEventListener('click', () => {
  session?.close();
  session = null;
  sessionStorage.removeItem('hlp.session');
  location.reload();
});

// ---------- controls ----------
$('stimulus').addEventListener('click', () => command('stimulus'));
$('repay').addEventListener('click', () => command('repay'));
window.addEventListener('keydown', (e) => {
  if (e.target.tagName === 'INPUT') return;
  if (e.key === 'm' || e.key === 'M') toast(sound.toggle() ? 'SOUND OFF' : 'SOUND ON');
  if (e.key === 'Escape') {
    linkFrom = -1;
    document.body.classList.remove('linking');
    map.select(-1);
  }
  if (!state || state.status !== 'running') return;
  const fr = { 1: 0.25, 2: 0.5, 3: 0.75, 4: 1 }[e.key];
  if (fr) setFrac(fr);
  if (e.key === 's' || e.key === 'S') command('stimulus');
});

// ---------- render loop ----------
const GLYPHS = '0123456789#%&?';
function loop() {
  requestAnimationFrame(loop);
  map.frame();
  if (!state || state.status === 'lobby') return;
  const elapsed = (performance.now() - totalAt) / 1000;
  const total = Math.max(0, totalBase + totalRate * Math.min(elapsed, 0.5));
  let text = fmt(total);
  if (state.you.lucidity < 25 && Math.random() < 0.06) {
    text = text.replace(/\d/g, (d) => (Math.random() < 0.4 ? GLYPHS[Math.floor(Math.random() * GLYPHS.length)] : d));
  }
  $('clock').textContent = text;
  $('clock').classList.toggle('low', total < 15 && state.you.alive);
  const ring = $('ring');
  if (ring.classList.contains('show')) {
    const p = map.nodeScreen(map.selectedNode);
    if (p) { ring.style.left = `${p.x}px`; ring.style.top = `${p.y}px`; ring.style.visibility = ''; } else ring.style.visibility = 'hidden';
  }
}

// ---------- start ----------
$('name').value = localStorage.getItem('hlp.callsign') || 'CITIZEN';
bootText();
loop();
try {
  const saved = JSON.parse(sessionStorage.getItem('hlp.session') || 'null');
  if (saved?.room && saved?.token) connect(saved.room, saved.token);
} catch { /* ignore */ }
