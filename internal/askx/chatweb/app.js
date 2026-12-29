'use strict';
const $ = s => document.querySelector(s);
const el = (t, p, ...k) => {
  const e = document.createElement(t);
  for (const [a, v] of Object.entries(p || {})) {
    if (v == null || v === false) continue;
    if (a === 'class') e.className = v; else if (a.startsWith('on')) e.addEventListener(a.slice(2), v); else e.setAttribute(a, v === true ? '' : v);
  }
  e.append(...k.flat(Infinity).filter(x => x != null && x !== false && x !== ''));
  return e;
};
const wide = () => matchMedia('(min-width:861px)').matches;

// ---- state

const S = {
  state: null,       // what can be chosen: /chat/api/state
  rows: [],          // the list of conversations
  id: null,          // the conversation shown
  chat: null,        // its header, from the last event
  turns: new Map(),  // turn ID -> {v, node}
  seq: 0,            // the last event number seen
  pick: null,        // who a new conversation talks to
  next: null,        // who answers the next message of this one, when that changes
  notes: [],         // answers of /cost and /help, on this page only
  q: '', flash: '', offline: false, busy: false, view: 'chat', shown: ''
};
const last = () => { const t = [...S.turns.values()].pop(); return t ? t.v : null };
const turnState = () => { const t = last(); return t ? t.state : '' };
const choice = (kind, name) => S.state.choices.find(c => c.kind === kind && c.name === name);

// ---- server

class Failure extends Error { constructor(status, message) { super(message); this.status = status } }

async function api(path, body) {
  let r;
  try {
    r = await fetch('/chat/api/' + path, body === undefined ? {cache: 'no-store'} : {method: 'POST', headers: {'Content-Type': 'application/json'}, body: JSON.stringify(body)});
  } catch { throw new Failure(0, 'Not sent: this page cannot reach askx.') }
  let j = {};
  try { j = await r.json() } catch {}
  if (r.status === 401 && path !== 'signin') { signIn(); throw new Failure(401, 'Sign in again.') }
  if (!r.ok) throw new Failure(r.status, j.error || 'askx answered ' + r.status + '.');
  return j;
}

let es = null, heard = 0, retry = 0;
function follow() {
  if (es) es.close();
  clearTimeout(retry);
  const id = S.id, mine = es = new EventSource('/chat/api/events' + (id ? '?chat=' + id + '&after=' + S.seq : ''));
  const alive = () => { heard = Date.now(); if (S.offline) { S.offline = false; controls() } };
  heard = Date.now();
  es.onopen = alive;
  es.addEventListener('ping', alive);
  es.addEventListener('list', e => { if (mine !== es) return; alive(); S.rows = JSON.parse(e.data); drawList(); if (S.id && !S.rows.some(r => r.id === S.id)) go('') });
  es.addEventListener('chat', e => { if (mine !== es || S.id !== id) return; alive(); take(JSON.parse(e.data)) });
  es.onerror = () => {
    if (mine !== es) return;
    S.offline = true; controls();
    if (es.readyState === EventSource.CLOSED) again();
  };
}
// a stream the browser gave up on: find out why before following again
function again() {
  clearTimeout(retry);
  retry = setTimeout(() => api('state').then(follow, f => { if (f.status !== 401) again() }), 2000);
}
setInterval(() => { // a phone that slept can hold a dead stream that never says so; the server pings every 20 s
  if (es && !$('.app').hidden && Date.now() - heard > 45000) { S.offline = true; controls(); follow() }
}, 5000);
document.addEventListener('visibilitychange', () => { if (!document.hidden && es && (S.offline || Date.now() - heard > 25000)) follow() });
addEventListener('online', () => { if (es && S.offline) follow() });

function take(v) {
  const before = turnState(), first = !S.chat;
  S.chat = v; S.seq = v.seq;
  if (v.all) S.turns = new Map(v.turns.map(t => [t.id, keepNode(t)]));
  else for (const t of v.turns) S.turns.set(t.id, keepNode(t));
  drawChat(first);
  const now = turnState();
  if (now !== before && !first) $('#say').textContent = {done: 'The answer is complete.', waiting: (last() || {}).by + ' needs your approval.', failed: 'The run failed.', denied: 'The rules stopped the run.', limit: 'A limit stopped the run.', stopped: 'You stopped the run.'}[now] || '';
}
const keepNode = v => ({v, node: null, old: S.turns.get(v.id)});

// ---- what an agent runs on

// The server says which product it is and which logo or letters there are for it. The name is always there in
// words, so the picture says nothing to a screen reader. One file is for a light page, one for a dark.
const logo = r => r.tile ? el('span', {class: 'logo tile', 'data-tile': r.tile, 'aria-hidden': 'true'}, r.tile) : el('span', {class: 'logo', 'aria-hidden': 'true'}, ['light', 'dark'].map(t => el('img', {class: 'on-' + t, src: 'logo-' + r.logo + '-' + t + '.svg', alt: '', width: '18', height: '18'})));
const named = (r, name) => [r ? logo(r) : null, el('span', {class: 'nm'}, name), r && r.name.toLowerCase() !== name.toLowerCase() ? el('span', {class: 'on'}, r.name) : null];

// ---- an answer

// html is markdown that askx rendered: no raw HTML, no image, and only http, https and mailto links.
function segments(segs) {
  const r = el('div', {class: 'md'});
  for (const s of segs || []) {
    if (s.type === 'code') { r.append(codeBox(s.lang, s.code)); continue }
    const t = document.createElement('template');
    t.innerHTML = s.html;
    for (const x of t.content.querySelectorAll('table')) { const w = el('div', {class: 'tw', tabindex: '0'}); x.replaceWith(w); w.append(x) }
    r.append(t.content);
  }
  return r;
}
const LIT = /(\/\/.*)|("(?:[^"\\\n]|\\.)*"|'(?:[^'\\\n]|\\.)*')|\b(export|function|const|let|var|return|if|else|for|while|import|from|func|package|type|struct|class|new|async|await|nil|null|true|false)\b|\b(\d+)\b/g;
function hl(lang, src) {
  if (!/^(js|jsx|ts|tsx|javascript|typescript|go|java|c|cpp|rust|swift|kotlin|json)$/i.test(lang || '') || src.length > 40000) return [src || ' '];
  const out = []; let i = 0;
  for (const m of src.matchAll(LIT)) { out.push(src.slice(i, m.index), el('span', {class: m[1] ? 'c' : m[2] ? 's' : m[3] ? 'k' : 'n'}, m[0])); i = m.index + m[0].length }
  return [...out, src.slice(i)];
}
const toClipboard = async s => { try { await navigator.clipboard.writeText(s); return true } catch { return false } };
function copyButton(src) {
  const b = el('button', {class: 'txt', type: 'button', onclick: async () => {
    b.textContent = await toClipboard(src) ? 'Copied' : 'Could not copy';
    setTimeout(() => b.textContent = 'Copy', 1500);
  }}, 'Copy');
  return b;
}
const answerText = t => t.legs.map(l => l.text).filter(Boolean).join('\n\n');
function codeBox(lang, src) {
  return el('div', {class: 'code'}, el('div', {}, el('span', {}, lang || 'text'), copyButton(src)), el('pre', {tabindex: '0'}, el('code', {}, hl(lang, src))));
}

const STEP = {working: 'working', ok: 'ok', failed: 'failed', denied: 'denied', waiting: 'needs you', declined: 'declined', stopped: 'stopped'};
function stepsBox(steps, key, open) {
  const n = steps.filter(s => s.name).length, bad = steps.filter(s => ['failed', 'denied', 'declined'].includes(s.state)).length;
  return el('details', {class: 'steps', 'data-key': key, open: open.has(key)},
    el('summary', {}, n + (n === 1 ? ' step' : ' steps') + (bad ? ', ' + (bad === 1 ? 'one' : bad) + ' did not succeed' : '')),
    el('ul', {}, steps.map(s => s.name
      ? el('li', {}, el('span', {}, s.name), el('code', {}, s.detail), el('span', {class: 'r' + (['failed', 'denied', 'declined'].includes(s.state) ? ' no' : '')}, STEP[s.state]))
      : el('li', {class: 'say'}, s.detail))));
}
function councilBox(members, open) {
  return el('details', {class: 'steps', 'data-key': 'council', open: open.has('council')},
    el('summary', {}, members.length + ' models answered first'),
    members.map(m => el('div', {class: 'who2'}, el('h4', {class: 'by'}, named(m.runs, m.member + (m.model && m.model !== m.member ? ' · ' + m.model : ''))),
      (m.turns || []).map((t, i) => [m.turns.length > 1 ? el('p', {class: 'note1'}, 'Round ' + (i + 1)) : null, segments(t)]),
      m.error ? el('p', {class: 'err'}, 'It did not finish: ' + m.error) : null)));
}

const TITLES = {failed: 'The run failed', denied: 'Your rules did not allow this', limit: 'A limit stopped this run', stopped: 'You stopped this run', interrupted: 'Askx was stopped during this run'};
function meta(t) {
  const bits = [];
  if (t.tokens) bits.push((t.estimated ? 'about ' : '') + t.tokens.toLocaleString('en') + ' tokens');
  if (t.priced) bits.push('$' + money(t.usd)); else if (t.makes && t.state === 'done') bits.push('cost not known');
  if (t.ms) bits.push(took(t.ms));
  return bits.join(' · ');
}
const money = n => n >= 0.01 || n === 0 ? n.toFixed(2) : n.toPrecision(2);
const took = ms => ms < 1000 ? 'under 1 s' : ms < 60000 ? Math.round(ms / 1000) + ' s' : Math.floor(ms / 60000) + ' min ' + Math.round(ms % 60000 / 1000) + ' s';

function askBox(t) {
  const a = t.ask, out = /outside working directory/.test(a.reason), why = el('input', {placeholder: 'The agent will see this', maxlength: '1000'});
  const box = el('section', {class: 'box ask', 'aria-label': 'Approval needed'},
    el('h3', {}, t.by + ' needs your approval'),
    t.error ? el('p', {}, 'The run did not get past your last answer: ' + t.error + ' You can answer again. A step that already ran is not run twice.') : null,
    el('p', {}, out ? 'It wants to use a file outside the folder it works in.' : a.reason ? 'Why it is asking: ' + a.reason + '.' : 'It wants to do something that needs your approval.'),
    el('dl', {}, el('dt', {}, 'Tool'), el('dd', {}, el('code', {}, a.tool)), a.args.map(([k, v]) => [el('dt', {}, k), el('dd', {class: 'arg', tabindex: '0'}, v)]),
      a.expires ? [el('dt', {}, 'Expires'), el('dd', {'data-exp': a.expires}, '')] : null));
  const label = el('label', {hidden: true}, 'Reason (optional)', why);
  const err = el('p', {class: 'err', role: 'alert', hidden: true});
  const answer = async yes => {
    for (const b of box.querySelectorAll('button')) b.disabled = true;
    err.hidden = true;
    try { await api('chats/' + S.id + '/answer', {request: a.id, approve: yes, reason: yes ? '' : why.value.trim()}) }
    catch (f) { err.textContent = f.message; err.hidden = false; for (const b of box.querySelectorAll('button')) b.disabled = false; expiry() }
  };
  const no = el('button', {class: 'btn', type: 'button', onclick: () => { if (label.hidden) { label.hidden = false; no.textContent = 'Send decline'; why.focus() } else answer(false) }}, 'Decline');
  box.append(label, err, el('div', {class: 'acts'}, el('button', {class: 'btn main-a yes', type: 'button', onclick: () => answer(true)}, 'Approve'), no));
  return box;
}
function expiry() {
  for (const d of document.querySelectorAll('[data-exp]')) {
    const m = Math.ceil((new Date(d.dataset.exp) - Date.now()) / 60000), yes = d.closest('.box').querySelector('.yes');
    const t = m <= 0 ? 'It has expired, so it can only be declined.' : m < 60 ? 'in ' + m + ' min' : 'in ' + Math.floor(m / 60) + ' h' + (m % 60 ? ' ' + m % 60 + ' min' : '');
    if (d.textContent !== t) d.textContent = t;
    if (m <= 0) yes.disabled = true;
  }
}
setInterval(expiry, 15000);

function badBox(t, isLast) {
  const files = t.changed && t.changed.length;
  const alone = t.image || t.alone;
  return el('section', {class: 'box bad'}, el('h3', {}, TITLES[t.state]),
    t.error ? el('p', {}, t.error) : null,
    files ? el('p', {}, 'Files it had already changed stay changed: ' + t.changed.join(', ') + '.') : null,
    /nobody can give it here/.test(t.error || '') ? el('p', {}, 'This agent cannot wait for an approval, so the call was refused. An agent on an API profile or on Claude Code can ask you here.') : null,
    t.ask_hint ? el('p', {}, 'To be asked instead, run this in a terminal: ', el('code', {}, 'askx config set approve ask')) : null,
    t.makes && t.state !== 'denied' ? el('p', {}, 'If the ' + t.makes + ' had been started, the provider may still charge for it.') : null,
    t.forgotten && !alone ? el('p', {class: 'note'}, 'The agent will not remember this message or its answer.') : null,
    isLast ? el('div', {class: 'acts'}, el('button', {class: 'btn', type: 'button', onclick: () => send(t.text, t.image, t)}, 'Try again')) : null);
}

// ---- files

const size1 = n => n < 1000 ? n + ' B' : n < 1e6 ? Math.round(n / 1000) + ' KB' : n < 1e9 ? (n / 1e6).toFixed(n < 1e7 ? 1 : 0) + ' MB' : (n / 1e9).toFixed(1) + ' GB';
const fileURL = (f, get) => '/chat/api/chats/' + S.id + '/files/' + f.name + (get ? '?download' : '');
const download = f => el('a', {class: 'txt', href: fileURL(f, true), download: f.caption, 'aria-label': 'Download ' + f.caption}, 'Download');
function fileCard(f, why) {
  const what = [f.type || {text: 'Text', pdf: 'PDF'}[f.kind] || 'File', size1(f.size)].join(' · '), gone = f.gone || why;
  const note = gone || (f.big ? 'Too big to show here.' : f.secret ? 'It may hold a secret, so it is not shown.' : '');
  return el('div', {class: 'file'}, el('div', {class: 'fr'}, el('div', {class: 'fn'}, el('b', {title: f.from || f.caption}, f.caption), el('span', {}, what + (note ? ' · ' + note : ''))),
    gone ? null : [f.kind === 'pdf' ? el('a', {class: 'txt', href: fileURL(f), target: '_blank', rel: 'noopener', 'aria-label': 'Open ' + f.caption}, 'Open') : null, download(f)]),
    f.text ? el('details', {'data-key': 'f' + f.name}, el('summary', {}, 'Preview'), el('pre', {tabindex: '0'}, f.text + (f.cut ? '\n…' : ''))) : null);
}
function zoom(f, alt) {
  const d = $('#zoom');
  d.replaceChildren(el('div', {class: 'dh'}, el('div', {}, el('h2', {id: 'zt'}, f.caption), el('span', {}, download(f), el('button', {class: 'txt', type: 'button', onclick: () => d.close()}, 'Close')))), el('img', {src: fileURL(f), alt, onclick: () => d.close()}));
  d.showModal();
}
function mediaBox(t, f) {
  const by = t.makes ? 'Made with ' + t.profile + (t.image ? '. The agent does not see it.' : '') : f.caption;
  const gone = () => fig.replaceWith(fileCard(f, 'It cannot be shown here.'));
  const alt = t.makes ? t.text : 'Picture made in this run: ' + f.caption;
  const fig = el('figure', {class: f.kind}, f.kind === 'image' ? el('button', {class: 'pic', type: 'button', title: 'Enlarge', onclick: () => zoom(f, alt)}, el('img', {src: fileURL(f), alt, loading: 'lazy', onerror: gone}))
    : el(f.kind, {src: fileURL(f), controls: true, preload: 'metadata', playsinline: true, 'aria-label': f.caption, onerror: gone}), el('figcaption', {}, el('span', {}, by), download(f)));
  return fig;
}
function filesBox(t, l, open) {
  const sure = (l.files || []).filter(f => !f.unsure), other = (l.files || []).filter(f => f.unsure), out = [];
  const seen = sure.filter(f => ['image', 'video', 'audio'].includes(f.kind) && !f.gone && !f.big), cards = sure.filter(f => !seen.includes(f));
  if (seen.length) out.push(el('div', {class: 'media' + (seen.length > 1 ? ' many' : '')}, seen.map(f => mediaBox(t, f))));
  if (cards.length) out.push(el('div', {class: 'files'}, cards.map(f => fileCard(f))));
  if (l.more) out.push(el('p', {class: 'meta'}, 'and ' + l.more + ' more files, not shown here'));
  if (other.length) out.push(el('details', {class: 'steps', 'data-key': 'other', open: open.has('other')}, el('summary', {}, other.length + (other.length === 1 ? ' other file' : ' other files') + ' changed in the folder meanwhile'),
    el('p', {class: 'note1'}, 'Something else may have changed these: another run, or you.'), el('div', {class: 'files'}, other.map(f => fileCard(f)))));
  return out;
}

function answerNode(t, open, isLast) {
  const d = el('div', {class: 'ans'}), by = t.image ? t.profile : t.by;
  if (by) d.append(el('p', {class: 'by'}, named(t.runs, by)));
  if (t.council) d.append(councilBox(t.council, open));
  t.legs.forEach((l, i) => {
    if (l.note) d.append(el('p', {class: 'meta'}, l.note));
    if (l.steps) d.append(stepsBox(l.steps, 's' + i, open));
    if (l.body) d.append(segments(l.body));
    d.append(...filesBox(t, l, open));
  });
  const shown = new Set(t.legs.flatMap(l => (l.files || []).map(f => f.from))), changed = (t.changed || []).filter(f => !shown.has(f));
  if (t.ask) d.append(askBox(t));
  if (t.state === 'working') d.append(el('p', {class: 'work'}, t.stopping ? 'Stopping' : t.makes ? 'Making the ' + t.makes + (t.makes === 'video' ? '. This can take minutes. You can close the page; it goes on.' : '') : t.legs[t.legs.length - 1].body ? 'Writing' : 'Working'));
  if (TITLES[t.state]) d.append(badBox(t, isLast));
  else if (t.state === 'done' && changed.length) d.append(el('p', {class: 'meta'}, 'Changed: ' + changed.join(', ')));
  if (t.state !== 'working' && t.state !== 'waiting' && meta(t)) d.append(el('p', {class: 'meta'}, meta(t)));
  const done = t.state === 'done' && !t.forgotten;
  if (t.state !== 'working' && t.state !== 'waiting') d.append(el('div', {class: 'tools'}, answerText(t) ? copyButton(answerText(t)) : null,
    done ? el('button', {class: 'txt', type: 'button', title: 'Go on from here in a copy of this conversation', onclick: () => branch(t.id)}, 'Branch') : null,
    el('button', {class: 'txt sw', type: 'button', hidden: !isLast, title: 'Choose who answers next in this conversation', onclick: openPick}, 'Ask another agent')));
  return d;
}

// ---- drawing

const NAMES = {working: ['run', 'Working'], waiting: ['ask', 'Needs you'], failed: ['bad', 'Failed'], denied: ['bad', 'Not allowed'], limit: ['bad', 'Limit'], interrupted: ['bad', 'Interrupted']};
function when(iso) {
  const d = new Date(iso), n = new Date(), m = Math.floor((n - d) / 60000);
  if (m < 1) return 'now';
  if (m < 60) return m + ' min';
  if (d.toDateString() === n.toDateString()) return Math.floor(m / 60) + ' h';
  if (m < 7 * 1440) return d.toLocaleDateString('en', {weekday: 'short'});
  return d.toLocaleDateString('en', {day: 'numeric', month: 'short'});
}
function drawList() {
  const box = $('#list'), q = S.q.toLowerCase(), today = new Date().toDateString();
  const rows = S.rows.filter(c => (c.title + ' ' + c.agent).toLowerCase().includes(q));
  const focus = document.activeElement && box.contains(document.activeElement) ? document.activeElement.dataset.id : null;
  box.replaceChildren();
  if (!rows.length) { box.append(el('p', {class: 'none'}, q ? 'No conversation matches “' + S.q + '”.' : 'Your conversations will appear here.')); return }
  for (const [name, x] of [['Today', rows.filter(r => new Date(r.updated).toDateString() === today)], ['Earlier', rows.filter(r => new Date(r.updated).toDateString() !== today)]]) {
    if (x.length) box.append(el('h2', {}, name), ...x.map(c => {
      const s = NAMES[c.state];
      return el('button', {class: 'row', type: 'button', 'data-id': c.id, 'aria-current': String(c.id === S.id), onclick: () => go(c.id)},
        el('span', {class: 't'}, c.title), el('span', {class: 'w'}, when(c.updated)), el('span', {class: 'a by'}, named(c.runs, c.agent)), s ? el('span', {class: 'st ' + s[0]}, s[1]) : el('span'));
    }));
  }
  if (focus) { const b = box.querySelector('[data-id="' + focus + '"]'); if (b) b.focus() }
}
setInterval(() => { if (!$('.app').hidden) drawList() }, 60000);

const opt = (a, on) => el('button', {class: 'opt', type: 'button', 'aria-pressed': String(S.id ? S.next ? a === S.next : S.chat && a.kind === S.chat.kind && a.name === S.chat.agent : a === S.pick), onclick: () => on(a)},
  el('b', {class: 'by'}, named(a.runs, a.name)), a.description ? el('span', {}, a.description) : null, el('span', {class: 'b' + (a.warn ? ' warn' : '')}, a.label + (a.project ? ' · from this project' : '')));

function drawFirst() {
  const cs = S.state.choices, agents = [...cs.filter(c => c.kind === 'agent' && c.does === 'text'), ...cs.filter(c => c.kind === 'agent' && c.does !== 'text')], few = [...new Set([...(S.pick && S.pick.kind === 'profile' ? [S.pick] : []), ...agents, ...(agents.length < 3 ? cs.slice(0, 3) : [])])];
  $('.scroll').replaceChildren(el('div', {class: 'first'}, el('h1', {}, 'Who do you want to ask?'), el('p', {}, 'Agents work in the folder ' + S.state.folder + ' on this computer.'),
    cs.length ? el('div', {class: 'opts'}, few.map(a => opt(a, x => { S.pick = x; drawFirst(); controls(); $('#msg').focus() }))) : el('p', {class: 'none'}, 'askx has no text profile yet. Run askx init in a terminal, then reload this page.'),
    cs.length > few.length ? el('button', {class: 'txt', type: 'button', onclick: () => openPick()}, 'See all ' + cs.length + ' agents and profiles') : null, notesBox()));
  controls();
}
function drawChat(bottom) {
  const sc = $('.scroll'), near = sc.scrollHeight - sc.scrollTop - sc.clientHeight < 80;
  let col = sc.querySelector('.col');
  if (!col || S.shown !== S.id) { col = el('div', {class: 'col'}); sc.replaceChildren(col); S.shown = S.id; bottom = true }
  const nodes = [], ids = [...S.turns.keys()], lastID = ids[ids.length - 1];
  let by = '';
  for (const [id, t] of S.turns) {
    const isLast = id === lastID, k = t.v.kind + ' ' + t.v.by;
    if (!t.v.image) { if (by && by !== k) nodes.push(fromHere(t, t.v.by, t.v.alone, t.v.makes)); by = k }
    if (!t.node || t.isLast !== isLast && TITLES[t.v.state]) {
      const was = t.node || t.old && t.old.node, open = new Set(was ? [...was[1].querySelectorAll('details[open]')].map(d => d.dataset.key) : []);
      t.node = [t.old && t.old.node ? t.old.node[0] : el('div', {class: 'user'}, (t.v.image ? '/image ' : '') + t.v.text), answerNode(t.v, open, isLast)];
      t.old = null;
    }
    t.isLast = isLast;
    const sw = t.node[1].querySelector('.sw');
    if (sw) sw.hidden = !isLast;
    nodes.push(...t.node);
  }
  const n = S.next || {kind: S.chat.kind, name: S.chat.agent};
  if (by && by !== n.kind + ' ' + n.name && S.turns.get(lastID).v.state !== 'working') nodes.push(fromHere(S.turns.get(lastID).tail ||= {}, n.name, !!S.next && alone(n), n.does !== 'text' && n.does));
  const notes = notesBox();
  if (notes) nodes.push(notes);
  // only what changed is replaced, so a selection, an open list or a half written reason stays
  nodes.forEach((n, i) => { if (col.children[i] !== n) col.insertBefore(n, col.children[i] || null) });
  while (col.children.length > nodes.length) col.lastChild.remove();
  $('#title').textContent = S.chat.title;
  $('#sub').textContent = S.state.folder;
  if (bottom || near) sc.scrollTop = sc.scrollHeight;
  expiry(); controls();
}
// alone is an agent that keeps no memory: it sees one message, and nobody after it sees its answer
const alone = c => /stands alone/.test(c.label);
// fromHere is the line that says who answers from a point on. It is kept, so it is not drawn again.
function fromHere(t, name, once, makes) {
  if (!t.line || t.lineFor !== name + once) {
    t.lineFor = name + once;
    t.line = el('p', {class: 'turnover'}, once ? name + (makes ? ' makes ' + (makes === 'image' ? 'an image' : 'a video') + ' of this one message. It' : ' answers this one message. It') + ' keeps no memory: it does not see this conversation, and the next agent does not see what it made or said.' : name + ' answers from here');
  }
  return t.line;
}
function notesBox() {
  if (!S.notes.length) return null;
  return el('div', {role: 'status'}, S.notes.map(n => n === 'help' ? el('dl', {class: 'cmds'}, CMDS.map(c => [el('dt', {}, '/' + c[0] + (c[1] ? ' ' + c[1] : '')), el('dd', {}, c[2])])) : el('p', {class: 'note1'}, n)));
}
const redraw = bottom => S.id ? S.chat && drawChat(bottom) : drawFirst();

function controls() {
  const s = S.id ? turnState() : '', b = $('#send'), t = $('#msg'), text = t.value.trim(), command = /^\/[^/]/.test(text) || text === '/';
  const who = S.id ? S.next ? S.next.name : S.chat && S.chat.agent : S.pick && S.pick.name;
  $('#whob').hidden = !who; const c = S.id && !S.next ? S.chat && choice(S.chat.kind, S.chat.agent) : S.next || S.pick, on = c ? c.runs : S.id && S.chat && S.chat.runs, face = who + ' ' + JSON.stringify(on || '');
  if ($('#whob').dataset.face !== face) { $('#whob').dataset.face = face; $('#whob').replaceChildren(el('span', {class: 'by'}, named(on, who || ''))) }
  $('#whob').setAttribute('aria-label', 'Answers: ' + who + (on && on.name !== who ? ', on ' + on.name : '') + '. Choose another agent');
  const makes = c && c.does !== 'text' && c.does;
  t.placeholder = !who ? 'Message' : makes ? 'Describe the ' + makes + ' for ' + who : 'Message ' + who;
  const stop = s === 'working' && !command;
  b.textContent = stop ? 'Stop' : 'Send';
  b.disabled = S.busy || S.offline || (stop ? last().stopping : !text || s === 'waiting' && !command || !who && !command);
  $('.offline').hidden = !S.offline;
  const h = $('.hint');
  h.textContent = S.flash || (S.offline ? 'Not connected. You can write now and send later.' : s === 'waiting' ? 'Approve or decline above before you send another message, or type /undo to remove it.' : S.id ? '' : 'Type / for commands.');
  h.hidden = !h.textContent;
}
const flash = t => { S.flash = t; controls() };

// ---- what a person does

async function send(text, image, again) {
  if (S.busy) return false;
  S.busy = true; S.notes = []; flash('');
  try {
    if (S.id) {
      const w = again ? {kind: again.kind, name: again.by} : S.next && !image ? {kind: S.next.kind, name: S.next.name} : {};
      await api('chats/' + S.id + '/send', {text, image: !!image, ...w});
      if (w.name) S.next = null;
    }
    else {
      if (!S.pick) throw new Failure(0, 'Choose who to ask first.');
      const r = await api('chats', {kind: S.pick.kind, name: S.pick.name, text, image: !!image});
      go(r.id);
    }
    const sc = $('.scroll'); sc.scrollTop = sc.scrollHeight;
    return true;
  } catch (f) { S.flash = f.message; return false }
  finally { S.busy = false; controls() }
}
async function act(what, body, done) {
  try { await api('chats/' + S.id + '/' + what, body || {}); if (done) done(); return true } catch (f) { flash(f.message); return false }
}

async function branch(turn) {
  try { go((await api('chats/' + S.id + '/branch', {turn})).id); if (wide()) $('#msg').focus(); return true } catch (f) { flash(f.message); return false }
}
const CMDS = [['new', '', 'Start a new conversation'], ['agent', '', 'Choose who answers next in this conversation'], ['branch', '', 'Go on in a copy of this conversation'], ['copy', '', 'Copy this conversation as Markdown'], ['image', 'DESCRIPTION', 'Make an image with your image profile'], ['undo', '', 'Remove the last message and its answer'], ['rename', 'TITLE', 'Rename this conversation'], ['cost', '', 'Show what this conversation has used'], ['help', '', 'List the commands']];
// the two commands that are about somebody show who that is now
function slashWho(k) {
  const c = k === 'image' ? S.state.image && choice('profile', S.state.image) : k === 'agent' && (S.next || S.id && S.chat && choice(S.chat.kind, S.chat.agent) || !S.id && S.pick);
  return c ? el('span', {class: 'by'}, named(c.runs, c.name)) : null;
}
let hi = 0;
async function run(v) {
  const m = /^\/(\S*)\s*([\s\S]*)$/.exec(v), k = m[1], a = m[2].trim();
  flash('');
  const note = n => { S.notes = [n]; redraw(true); return true }, no = t => { flash(t); return false };
  if (!CMDS.some(c => c[0] === k)) return no('There is no command /' + k + '. Type / to see the list, or // to send a message that starts with /.');
  if (k === 'new') { go(''); return true }
  if (k === 'agent') { openPick(); return true }
  if (k === 'help') return note('help');
  if (k === 'image') return !a ? no('Say what to draw: /image a green tea tin') : !S.state.image ? no('There is no default image profile. Add one in a terminal with askx profile add.') : send(a, true);
  if (!S.id || !S.chat) return no('Start a conversation first.');
  if (k === 'branch') return branch(0);
  if (k === 'copy') {
    const md = '# ' + S.chat.title + '\n\n' + [...S.turns.values()].map(({v}) => '**You:** ' + (v.image ? '/image ' : '') + v.text + '\n\n**' + v.by + ':** ' + ([answerText(v), ...v.legs.flatMap(l => (l.files || []).filter(f => !f.unsure).map(f => 'File: ' + (f.from || f.caption)))].filter(Boolean).join('\n\n') || (v.state === 'done' ? '(no text)' : '(' + (NAMES[v.state] || ['', v.state])[1].toLowerCase() + ')'))).join('\n\n') + '\n';
    return await toClipboard(md) ? note('Copied this conversation as Markdown.') : no('This browser did not allow copying.');
  }
  if (k === 'rename') return a ? act('rename', {title: a}) : no('Give the new title: /rename Price check');
  if (k === 'undo') return act('undo', {}, () => { S.notes = ['Removed the last message and its answer. Files the agent changed are not put back.']; redraw(true) });
  const c = S.chat;
  return note(c.tokens ? 'This conversation has used ' + (c.estimated ? 'about ' : '') + c.tokens.toLocaleString('en') + ' tokens' + (c.priced ? ' and $' + money(c.usd) + '.' : '. No price is set, so askx does not know what it cost.') : 'This conversation has not used any tokens that askx could count.');
}
function slash() {
  const v = $('#msg').value, b = $('#slash'), x = /^\/[a-z-]*$/.test(v) ? CMDS.filter(c => c[0].startsWith(v.slice(1))) : [];
  hi = Math.min(hi, Math.max(x.length - 1, 0)); b.hidden = !x.length;
  $('#msg').setAttribute('aria-expanded', String(!!x.length));
  b.replaceChildren(...x.map((c, i) => el('div', {role: 'option', id: 'o' + i, 'aria-selected': String(i === hi), onmousedown: e => { e.preventDefault(); choose(c) }}, el('b', {}, '/' + c[0] + (c[1] ? ' ' + c[1] : '')), el('span', {}, c[2], slashWho(c[0])))));
  if (x.length) { $('#msg').setAttribute('aria-activedescendant', 'o' + hi); b.children[hi].scrollIntoView({block: 'nearest'}) } else $('#msg').removeAttribute('aria-activedescendant');
  return x;
}
function choose(c) {
  const t = $('#msg');
  if (c[1]) { t.value = '/' + c[0] + ' '; t.focus() } else { t.value = ''; run('/' + c[0]) }
  hi = 0; slash(); controls();
}
function size() { const t = $('#msg'); t.style.height = 'auto'; t.style.height = t.scrollHeight + 'px' }

function openPick() {
  if (S.id && turnState() === 'waiting') { flash('Approve or decline first.'); return }
  $('#dt').textContent = S.id ? 'Who answers next?' : 'Choose an agent'; $('#aq').value = ''; drawPick(); $('dialog').showModal() }
function drawPick() {
  const q = $('#aq').value.toLowerCase(), b = $('.db');
  b.replaceChildren();
  for (const [k, h, text] of [['agent', 'Agents', true], ['agent', 'Agents that make images and videos'], ['profile', 'Profiles', true], ['profile', 'Profiles that make images and videos']]) {
    const x = S.state.choices.filter(a => a.kind === k && (a.does === 'text') === !!text && (a.name + ' ' + a.description + ' ' + (a.runs ? a.runs.name : '')).toLowerCase().includes(q));
    if (x.length) b.append(el('h3', {}, h), ...x.map(a => opt(a, y => { $('dialog').close(); if (S.id) { S.next = S.chat && y.kind === S.chat.kind && y.name === S.chat.agent ? null : y; redraw(true) } else { S.pick = y; show('chat'); drawFirst() } if (wide()) $('#msg').focus() })));
  }
  if (!b.children.length) b.append(el('p', {class: 'none'}, 'No agent matches.'));
}

// ---- where the page is: # is a new conversation, #list the list on a phone, #ID a conversation

const go = where => { if (location.hash.slice(1) === where) route(); else location.hash = where };
const show = v => { S.view = v; $('.app').dataset.view = v };
function route() {
  if (!S.state) return;
  const h = location.hash.slice(1), id = /^[0-9a-f]{16}$/.test(h) ? h : null;
  S.flash = '';
  show(h === 'list' ? 'list' : 'chat');
  if (h === 'list' && S.id) { drawList(); return }
  if (id !== S.id || !es) {
    S.id = id; S.next = null; S.chat = null; S.turns = new Map(); S.seq = 0; S.notes = []; S.shown = '';
    follow();
  }
  drawList();
  if (id) { if (!S.chat) { $('.scroll').replaceChildren(); $('#title').textContent = (S.rows.find(r => r.id === id) || {title: ''}).title; $('#sub').textContent = '' } controls(); return }
  $('#title').textContent = 'New conversation'; $('#sub').textContent = S.state.folder;
  drawFirst();
  // agents and settings may have changed since the page was opened
  api('state').then(s => { S.state = s; keepPick(); if (!S.id) drawFirst() }, () => {});
}
function keepPick() {
  const cs = S.state.choices;
  S.pick = S.pick && cs.find(c => c.kind === S.pick.kind && c.name === S.pick.name) || cs.find(c => c.default) || cs[0] || null;
}

// ---- sign in

const only = s => { for (const x of ['form.sign', '#gone', '.app']) $(x).hidden = x !== s };
function signIn() {
  if (es) es.close();
  es = null; clearTimeout(retry);
  for (const d of document.querySelectorAll('dialog[open]')) d.close();
  Object.assign(S, {state: null, rows: [], id: null, next: null, chat: null, turns: new Map(), seq: 0, notes: [], shown: ''});
  $('.scroll').replaceChildren(); $('#list').replaceChildren();
  only('form.sign');
}
async function start() {
  try { S.state = await api('state') } catch (f) {
    if (f.status === 401) { if (wide()) $('#tok').focus(); return }
    if (f.status === 0) { only('#gone'); setTimeout(start, 3000); return }
    only('#gone'); $('#gone p').textContent = f.message; setTimeout(start, 5000); return;
  }
  keepPick();
  $('#folder').textContent = S.state.folder;
  $('#folder').title = 'Agents work in this folder';
  $('#out').hidden = S.state.local; // nobody signed in on this computer
  only('.app');
  route();
}
$('form.sign').onsubmit = async e => {
  e.preventDefault();
  const err = $('#terr'), token = $('#tok').value.trim();
  err.hidden = true;
  if (!token) { err.textContent = 'Enter the token.'; err.hidden = false; return }
  try { await api('signin', {token}); $('#tok').value = ''; start() } catch (f) { err.textContent = f.message; err.hidden = false }
};
$('#out').onclick = () => api('signout', {}).then(signIn, f => { if (f.status !== 401) flash(f.message) });

// ---- the rest of the page

const dark = () => (document.documentElement.dataset.theme || (matchMedia('(prefers-color-scheme:dark)').matches ? 'dark' : 'light')) === 'dark';
function theme(t) {
  if (t) { document.documentElement.dataset.theme = t; try { localStorage.setItem('askx-theme', t) } catch {} }
  $('#theme').textContent = dark() ? 'Use light' : 'Use dark';
  for (const m of document.querySelectorAll('meta[name=theme-color]')) if (document.documentElement.dataset.theme) m.content = dark() ? '#111110' : '#ffffff';
}
try { const t = localStorage.getItem('askx-theme'); if (t === 'dark' || t === 'light') document.documentElement.dataset.theme = t } catch {}
theme();
matchMedia('(prefers-color-scheme:dark)').onchange = () => theme();
$('#theme').onclick = () => theme(dark() ? 'light' : 'dark');
$('#new').onclick = () => { go(''); if (wide()) $('#msg').focus() };
$('.back').onclick = () => go('list');
$('#q').oninput = e => { S.q = e.target.value; drawList() };
$('#aq').oninput = drawPick;
$('#whob').onclick = openPick;
$('#close').onclick = () => $('dialog').close();
$('#sl').onclick = () => { const t = $('#msg'); t.focus(); if (!t.value.startsWith('/')) t.value = '/'; hi = 0; slash(); controls() };
const t = $('#msg');
t.oninput = () => { size(); S.flash = ''; hi = 0; slash(); controls() };
t.onblur = () => $('#slash').hidden = true;
t.onkeydown = e => {
  if (e.isComposing) return;
  if (!$('#slash').hidden) {
    const x = slash();
    if (e.key === 'ArrowDown' || e.key === 'ArrowUp') { e.preventDefault(); hi = (hi + (e.key === 'ArrowDown' ? 1 : x.length - 1)) % x.length; slash(); return }
    if (e.key === 'Enter' || e.key === 'Tab') { e.preventDefault(); choose(x[hi]); return }
    if (e.key === 'Escape') { $('#slash').hidden = true; return }
  }
  if (e.key === 'Enter' && !e.shiftKey && wide()) { e.preventDefault(); if (!$('#send').disabled && $('#send').textContent !== 'Stop') $('.comp form').requestSubmit() }
};
$('.comp form').onsubmit = async e => {
  e.preventDefault();
  if ($('#send').disabled) return;
  if ($('#send').textContent === 'Stop') { act('stop'); return }
  const v = t.value.trim(), command = v[0] === '/' && v[1] !== '/';
  $('#slash').hidden = true;
  if (await (command ? run(v) : send(v.replace(/^\/\//, '/')))) { if (t.value.trim() === v) t.value = ''; size() }
  controls();
};
addEventListener('hashchange', route);
if ('serviceWorker' in navigator) navigator.serviceWorker.register('sw.js', {scope: '/chat/'}).catch(() => {}); // only over https or on this machine
start();
