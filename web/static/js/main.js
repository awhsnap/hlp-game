import { api, Session } from './net.js';
import { GridMap, KIND_COLORS } from './map.js';
import { Sound } from './audio.js';

const $ = (id) => document.getElementById(id);
const ROMAN = ['I', 'II', 'III', 'IV', 'V'];
const KIND_LABEL = {
  harvest: 'HARVEST', courier: 'COURIER', claim: 'CLAIM', sabotage: 'SABOTAGE', mercy: 'MERCY', contract: 'CONTRACT',
};

const map = new GridMap($('map'), $('labels'));
const sound = new Sound();
let session = null;
let init = null;
let state = null;
let clockBase = 0, clockRate = 0, clockAt = 0;
let lastTickSec = -1;
let seenEvents = null;
let lastPhase = 0;
let rivals = 2;
let visibleTasks = [];
let hoverTask = null;
let ended = false;

// ---------- formatting ----------
export function fmtClock(s) {
  const neg = s < 0;
  s = Math.max(0, Math.floor(Math.abs(s)));
  const h = Math.floor(s / 3600), m = Math.floor(s / 60) % 60, sec = s % 60;
  return `${neg ? '-' : ''}${h}:${String(m).padStart(2, '0')}:${String(sec).padStart(2, '0')}`;
}
function fmtShort(s) {
  s = Math.max(0, Math.round(s / 60));
  const h = Math.floor(s / 60), m = s % 60;
  return h ? `${h}h${String(m).padStart(2, '0')}m` : `${m}m`;
}
function fmtRate(s) {
  s = Math.round(Math.abs(s));
  return s >= 60 ? `${Math.floor(s / 60)}m${String(s % 60).padStart(2, '0')}s` : `${s}s`;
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
  seenEvents = null;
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
  if (!session) return;
  try {
    await session.send(type, extra);
    if (type === 'dispatch') sound.dispatch();
  } catch (e) {
    toast(e.message);
    sound.bad();
    if (state?.status === 'lobby') $('lobby-error').textContent = e.message.toUpperCase();
  }
}

// ---------- game state ----------
function onState(s) {
  state = s;
  if (s.status === 'lobby') return renderLobby(s);
  if (!$('hud').classList.contains('active') && !ended) show('hud');

  const y = s.you;
  clockBase = y.clock;
  clockRate = y.alive && s.status === 'running' ? y.income - y.drain : 0;
  clockAt = performance.now();

  map.update(s, fmtShort);
  renderTop(s);
  renderPlayers(s);
  renderTasks(s);
  renderSelected();
  renderEvents(s);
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
    ? `DRAIN <span class="down">−${fmtRate(y.drain)}</span> · TITHE <span class="up">+${fmtRate(y.income)}</span> · PER SECOND`
    : '<span class="down">YOUR CLOCK HAS STOPPED. YOU MAY WATCH.</span>';
  const l = $('lucidity');
  l.style.width = `${y.lucidity}%`;
  l.className = y.lucidity < 25 ? 'crit' : y.lucidity < 45 ? 'warn' : '';
  $('lucidity-n').textContent = Math.round(y.lucidity);
  $('agents').innerHTML = Array.from({ length: 3 }, (_, i) => `<i class="${i < y.agentsIdle ? 'on' : ''}"></i>`).join('');
  $('debt').textContent = fmtClock(y.debt);
  $('debt').style.color = y.debt > 0 ? 'var(--red)' : '';
  $('loan').disabled = !y.alive || y.loans >= y.maxLoans;
  $('loan').textContent = `LOAN +1:00:00 (${y.maxLoans - y.loans})`;
  $('repay').disabled = !y.alive || y.debt <= 0 || y.clock <= y.debt + 60;
  $('phase').textContent = `PHASE ${ROMAN[Math.min(4, s.phase)]}`;
  $('phase-left').textContent = s.status === 'running' ? `COLLAPSE IN ${Math.ceil(s.phaseLeft)}s` : 'ALLOCATION CLOSED';
  $('phase-pips').innerHTML = ROMAN.map((_, i) => `<i class="${i < s.phase ? 'spent' : i === s.phase ? 'on' : ''}"></i>`).join('');
}

function renderPlayers(s) {
  $('players').innerHTML = s.players.map((p) => {
    const you = p.id === init.you;
    return `<li class="${p.alive ? '' : 'dead'}"><i class="sw" style="background:${p.color}"></i>
      <span class="nm">${esc(p.name)}${you ? ' ◂' : ''}</span>
      <span class="tag">${p.alive ? (you ? '' : '~') + fmtShort(p.clock) : 'STOPPED'} · ${p.nodes}N</span></li>`;
  }).join('');
}

function taskEffect(t) {
  switch (t.kind) {
    case 'harvest': return `+${fmtShort(t.payout)}`;
    case 'courier': return `+${fmtShort(t.payout)}↓`;
    case 'claim': return 'TITHE';
    case 'sabotage': return `FREEZE +${fmtShort(t.payout)}`;
    case 'mercy': return `MIND +${t.lucidity}`;
    default: return '???';
  }
}

function renderTasks(s) {
  const you = init.you;
  const open = s.tasks.filter((t) => t.claimedBy === -1).sort((a, b) => a.expiresIn - b.expiresIn);
  const mine = s.tasks.filter((t) => t.claimedBy === you);
  visibleTasks = open;
  const node = (id) => init.nodes[id].name;
  const html = [];
  open.forEach((t, i) => {
    const max = 65;
    html.push(`<li class="task ${t.id === hoverTask ? 'sel' : ''}" data-id="${t.id}">
      <span class="idx">${i < 9 ? `[${i + 1}]` : ''}</span>
      <div class="k k-${t.kind}">${KIND_LABEL[t.kind]}</div>
      <div class="where">${esc(node(t.node))}${t.target >= 0 ? ` → ${esc(node(t.target))}` : ''} · ${Math.round(t.duration)}s WORK${t.lucidity < 0 ? ` · MIND ${t.lucidity}` : ''}</div>
      <div class="nums"><span class="cost">STAKE ${fmtShort(t.cost)}</span><span class="pay">${taskEffect(t)}</span></div>
      <div class="exp" style="transform:scaleX(${Math.min(1, t.expiresIn / max)});background:${KIND_COLORS[t.kind]}"></div></li>`);
  });
  for (const t of mine) {
    html.push(`<li class="task mine" data-id="${t.id}"><div class="k k-${t.kind}">${KIND_LABEL[t.kind]} · YOUR AGENT</div>
      <div class="where">${esc(node(t.node))}${t.target >= 0 ? ` → ${esc(node(t.target))}` : ''}</div>
      <div class="nums"><span>IN PROGRESS</span><span class="pay">${taskEffect(t)}</span></div></li>`);
  }
  if (!html.length) html.push('<li class="selected">THE BOARD IS EMPTY. WAIT.</li>');
  $('tasks').innerHTML = html.join('');
}

// pointerdown, not click: the board re-renders five times a second and a
// click whose press and release land on different renders is dropped
$('tasks').addEventListener('pointerdown', (e) => {
  if (e.button !== 0) return;
  const li = e.target.closest('.task');
  if (!li || li.classList.contains('mine')) return;
  command('dispatch', { task: Number(li.dataset.id) });
});
$('tasks').addEventListener('mouseover', (e) => {
  const li = e.target.closest('.task');
  hoverTask = li ? Number(li.dataset.id) : null;
  map.setHoverTask(hoverTask);
});
$('tasks').addEventListener('mouseleave', () => { hoverTask = null; map.setHoverTask(null); });

map.onSelect = () => renderSelected();

function renderSelected() {
  const id = map.selectedNode;
  if (!state || id < 0 || !init) { $('selected').textContent = 'CLICK A NODE ON THE MAP.'; return; }
  const d = init.nodes[id], n = state.nodes[id];
  const owner = n.owner >= 0 ? state.players[n.owner] : null;
  const zone = init.zones[d.zone];
  const tasks = state.tasks.filter((t) => t.node === id && t.claimedBy === -1);
  $('selected').innerHTML = `<b>${esc(d.name)}</b> ${d.kind === 'bank' ? '· TIME BANK' : ''}<br>
    ZONE <b>${zone.name}</b> ×${zone.drain.toFixed(2)}<br>
    HELD BY <b style="color:${owner ? owner.color : ''}">${owner ? esc(owner.name) : 'NO ONE'}</b><br>
    RESERVE <b>${n.ghost ? 'NONE — GHOST ZONE' : fmtClock(n.reserve)}</b>${n.frozen ? '<br><b style="color:#4dd2ff">FROZEN</b>' : ''}<br>
    OPEN TASKS <b>${tasks.length ? tasks.map((t) => KIND_LABEL[t.kind]).join(', ') : 'NONE'}</b>`;
}

function renderEvents(s) {
  const ev = s.events || [];
  // the server keeps only the last 40 events, so find new ones by their key
  const key = (e) => `${e.t}|${e.text}`;
  const lastIdx = seenEvents ? ev.findIndex((e) => key(e) === seenEvents) : ev.length - 1;
  const fresh = ev.slice(lastIdx + 1);
  if (seenEvents && fresh.length) {
    if (fresh.some((e) => e.kind === 'bad' || e.kind === 'trace')) sound.bad();
    else if (fresh.some((e) => e.kind === 'good')) sound.good();
  }
  if (ev.length) seenEvents = key(ev[ev.length - 1]);
  $('events').innerHTML = ev.slice(-7).reverse().map((e) => `<li class="${e.kind}">${esc(e.text)}</li>`).join('');
}

function renderEnd(s) {
  const ranked = [...s.players].sort((a, b) => (b.alive - a.alive) || (b.clock - a.clock));
  const won = s.winner === init.you;
  const title = won ? 'YOU ARE CONTINUOUS' : s.you.alive ? 'YOU ENDURED. IT WAS NOT ENOUGH.' : 'YOUR CLOCK HAS STOPPED';
  $('end-title').textContent = title;
  $('end-title').dataset.text = title;
  $('end-rank').innerHTML = ranked.map((p) => `<li class="${p.alive ? '' : 'dead'}"><i class="sw" style="background:${p.color}"></i>
    <span class="nm">${esc(p.name)}${p.id === s.winner ? ' ★' : ''}</span><span class="tag">${p.alive ? fmtClock(p.clock) : 'STOPPED'}</span></li>`).join('');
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
$('loan').addEventListener('click', () => command('loan'));
$('repay').addEventListener('click', () => command('repay'));
window.addEventListener('keydown', (e) => {
  if (e.target.tagName === 'INPUT') return;
  if (e.key === 'm' || e.key === 'M') toast(sound.toggle() ? 'SOUND OFF' : 'SOUND ON');
  if (!state || state.status !== 'running') return;
  if (/^[1-9]$/.test(e.key)) {
    const t = visibleTasks[Number(e.key) - 1];
    if (t) command('dispatch', { task: t.id });
  }
  if (e.key === 'l' || e.key === 'L') command('loan');
  if (e.key === 'r' || e.key === 'R') command('repay');
});

// ---------- render loop ----------
const GLYPHS = '0123456789#%&?';
function loop() {
  requestAnimationFrame(loop);
  map.frame();
  if (!state || state.status === 'lobby') return;
  const elapsed = (performance.now() - clockAt) / 1000;
  const clock = Math.max(0, clockBase + clockRate * Math.min(elapsed, 0.5));
  let text = fmtClock(clock);
  if (state.you.lucidity < 25 && Math.random() < 0.06) {
    text = text.replace(/\d/g, (d) => (Math.random() < 0.4 ? GLYPHS[Math.floor(Math.random() * GLYPHS.length)] : d));
  }
  const el = $('clock');
  el.textContent = text;
  el.classList.toggle('low', clock < 1800 && state.you.alive);
  const sec = Math.floor(performance.now() / 1000);
  if (sec !== lastTickSec && state.status === 'running' && state.you.alive) {
    lastTickSec = sec;
    sound.tick(clock < 1800);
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
