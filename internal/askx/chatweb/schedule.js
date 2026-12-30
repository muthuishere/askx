'use strict';
// Scheduled agents: their page, the form, and the run that a conversation belongs to. app.js has the rest;
// nothing here runs before it does.

const RUNS = {running: ['run', 'Running'], waiting: ['ask', 'Waiting for you'], finished: ['ok', 'Finished'], failed: ['bad', 'Could not finish'], blocked: ['bad', 'Declined by you'], unanswered: ['ask', 'No answer'], stopped: ['off', 'Stopped by you'], cut: ['off', 'Stopped with Askx'], skipped: ['off', 'Skipped']};
const stateOf = r => el('span', {class: 'st ' + RUNS[r.state][0]}, RUNS[r.state][1]);
const live = r => !!r && (r.state === 'running' || r.state === 'waiting');
const plain = (text, f, o = {}) => el('button', {class: 'btn' + (o.main ? ' main-a' : ''), type: 'button', 'data-f': o.f, 'aria-label': o.label, onclick: f}, text);

function at(iso) {
  const d = new Date(iso), day = x => new Date(x.getFullYear(), x.getMonth(), x.getDate()), n = Math.round((day(d) - day(new Date())) / 864e5);
  return ({'0': 'Today', '1': 'Tomorrow', '-1': 'Yesterday'}[n] || d.toLocaleDateString('en-GB', {weekday: 'short', day: 'numeric', month: 'short'})) + ' ' + d.toLocaleTimeString('en-GB', {hour: '2-digit', minute: '2-digit'});
}
function startText(w) {
  if (/^(memory|battery) below/i.test(w)) return 'When ' + w.replace(/^(\w+)/, '$1 is').toLowerCase().replace(/gb/, ' GB').replace(/  +/, ' ');
  if (/^startup$/i.test(w)) return 'When Askx starts';
  return w[0].toUpperCase() + w.slice(1);
}
const starts = a => a.when.length ? a.when.map(startText).join(' or ') : 'Only when you run it';

// ---- the page: schedule is the list, schedule/new and schedule/edit/NAME the form, schedule/a/NAME one agent

async function drawSchedule(quiet) {
  const page = S.page, sc = $('.scroll'), [, what, name] = page.split('/');
  if (!quiet) { $('#title').textContent = what === 'new' ? 'New scheduled agent' : what === 'edit' ? 'Edit ' + name : name || 'Scheduled agents'; $('#sub').textContent = what ? 'Scheduled agents' : '' }
  let d, s;
  try { [d, s] = await Promise.all([api('schedule'), what === 'new' || what === 'edit' ? api('settings') : null]) } catch (f) { if (S.page === page && f.status !== 401) sc.replaceChildren(el('div', {class: 'set'}, el('p', {class: 'err'}, f.message))); return }
  if (S.page !== page) return;
  const had = document.activeElement && document.activeElement.dataset.f, top = sc.scrollTop, box = el('div', {class: 'set wide'}), a = d.agents.find(x => x.name === name);
  if (what === 'new' || what === 'edit') scheduleForm(box, d, s, what === 'edit' ? name : '');
  else if (what && !a) box.append(el('p', {class: 'none'}, 'This agent has no start any more.'), plain('All scheduled agents', () => go('schedule')));
  else if (what) scheduleOne(box, d, a);
  else scheduleList(box, d);
  sc.replaceChildren(box); sc.scrollTop = quiet ? top : 0;
  const again = had && box.querySelector('[data-f="' + had + '"]');
  if (again) again.focus(); else if (what === 'new' && wide()) box.querySelector('select').focus();
}

// said is where an action on this page answers when it did not work
const said = () => el('p', {class: 'err', role: 'alert', hidden: true});
async function doing(note, f) { note.hidden = true; try { await f() } catch (x) { note.textContent = x.message; note.hidden = false } }

function onOff(d, note) {
  const own = d.agents.filter(a => a.when.length).length;
  const box = el('input', {type: 'checkbox', checked: d.on, 'data-f': 'on', onchange: () => doing(note, async () => { try { await api('settings/events', {on: box.checked}) } catch (x) { box.checked = !box.checked; throw x } drawSchedule(true) })});
  return [el('label', {class: 'chk'}, box, el('span', {}, 'Let agents start by themselves')),
    d.held ? el('p', {class: 'note1 warned'}, d.held + ' Nothing starts by itself until you turn this on. Pause the ones you do not want first.') : !d.on && own ? el('p', {class: 'note1 warned'}, 'This is off, so nothing below starts by itself. Turning it on is for all of them; pause the ones you do not want.') : null];
}
function buttons(a, note, d) {
  const now = a.history[0], r = a.history.find(live);
  return el('div', {class: 'acts'}, r && r.chat ? plain('Open the run', () => go(r.chat), {f: 'run-' + a.name, label: 'Open the run of ' + a.name}) : plain('Run now', () => doing(note, async () => go((await api('schedule/run', {name: a.name})).id)), {f: 'run-' + a.name, label: 'Run ' + a.name + ' now'}),
    a.when.length ? plain(a.paused ? 'Resume' : 'Pause', () => doing(note, async () => { await api('schedule/pause', {name: a.name, on: !a.paused}); drawSchedule(true) }), {f: 'pause-' + a.name, label: (a.paused ? 'Resume ' : 'Pause ') + a.name}) : null,
    plain('Edit', () => go('schedule/edit/' + a.name), {label: 'Edit ' + a.name}));
}
const nextText = (a, d) => !a.when.length ? '' : a.paused ? 'none while paused' : !d.on ? 'none while this is off' : a.full ? 'tomorrow, it has started 24 times today' : a.next ? at(a.next) : 'when it happens';
const stepCount = a => a.steps.length ? a.steps.length === 1 ? '1 step' : a.steps.length + ' steps' : '';

function scheduleList(box, d) {
  const note = said();
  box.append(el('section', {}, el('div', {class: 'sh'}, el('h2', {}, 'Scheduled agents'), plain('New scheduled agent', () => go('schedule/new'), {main: true})),
    el('p', {class: 'note1'}, 'They start by themselves while Askx is running on this computer, and ask before every change.'), onOff(d, note), note),
  el('section', {}, d.agents.length ? d.agents.map(a => {
    const last = a.history.find(r => r.state !== 'skipped');
    return el('div', {class: 'sa'}, el('div', {class: 'top'}, el('button', {type: 'button', 'data-f': 'open-' + a.name, onclick: () => go('schedule/a/' + a.name)}, a.name), live(last) ? stateOf(last) : a.paused ? el('span', {class: 'st off'}, 'Paused') : null),
      el('div', {class: 'm'}, [starts(a), stepCount(a)].filter(Boolean).join(' · ')), a.when.length ? el('div', {class: 'm'}, 'Next: ' + nextText(a, d)) : null,
      el('div', {class: 'm'}, 'Last: ', last ? [at(last.at) + ' · ', stateOf(last)] : 'never'), a.problem ? el('p', {class: 'err'}, a.problem) : null, buttons(a, note, d));
  }) : el('p', {class: 'none'}, 'None yet. Pick an agent, say when it starts and what it should do, step by step.')),
  el('section', {}, el('h2', {}, 'When something needs you'), el('p', {class: 'note1'}, 'With this page in front, a bar shows at its top. Otherwise a card on the desktop asks you (on Linux, a notification). A notification also comes when an agent offers something or could not finish.'), tryNotify()));
}
function tryNotify() {
  const p = el('p', {class: 'note1', role: 'status'});
  return [el('div', {class: 'acts'}, plain('Send a test notification', async () => {
    try { await api('settings/notify', {}); p.className = 'note1'; p.textContent = 'Sent to the computer Askx runs on. If it did not appear, allow notifications for Askx in the system settings.' } catch (f) { p.className = 'err'; p.textContent = f.message }
  })), p];
}
function runNote(r) {
  const bits = [], n = r.step + ' of ' + r.steps;
  if (r.state === 'skipped') return 'The run before was still going' + (r.times > 1 ? ', ' + r.times + ' times' : '');
  if (r.steps > 1) bits.push(r.state === 'finished' ? r.steps + ' steps' : live(r) ? 'step ' + n : 'stopped at step ' + n);
  if (r.allowed) bits.push(r.allowed + ' allowed by you');
  if (r.late) bits.push('late: this computer slept or Askx was off');
  if (!r.why) bits.push('started by you');
  if (r.note) bits.push(r.note);
  const s = bits.join(', ');
  return s && s[0].toUpperCase() + s.slice(1);
}
function scheduleOne(box, d, a) {
  const note = said();
  box.append(el('section', {}, el('p', {class: 'note1'}, starts(a) + (a.when.length ? ' · next: ' + nextText(a, d) : '')), a.problem ? el('p', {class: 'err'}, a.problem) : null, buttons(a, note, d), note),
    a.steps.length ? el('section', {}, el('h2', {}, 'Steps'), el('ol', {class: 'stp'}, a.steps.map((s, i) => el('li', {}, el('span', {class: 'n'}, i + 1), el('div', {class: 'txt2'}, s))))) : null,
    el('section', {}, el('h2', {}, 'Runs'), a.history.length ? el('table', {class: 'hist'}, el('tbody', {}, a.history.map(r => el('tr', {}, el('td', {}, r.chat ? el('button', {type: 'button', onclick: () => go(r.chat)}, at(r.at)) : at(r.at)), el('td', {}, stateOf(r)), el('td', {}, runNote(r)))))) : null,
      el('p', {class: 'note1'}, a.history.length ? 'Each run is a conversation you can open and go on with. The last 20 are listed.' : 'No runs yet.')));
}

// ---- the form

const DAYS = [['daily', 'Every day at'], ['weekdays', 'Weekdays at'], ...['Monday', 'Tuesday', 'Wednesday', 'Thursday', 'Friday', 'Saturday', 'Sunday'].map(x => [x.toLowerCase() + 's', 'Every ' + x + ' at'])];
const KINDS = [...DAYS, ['every', 'Again and again, every'], ['memory', 'When memory is below'], ['startup', 'When Askx starts'], ['other', 'Something else, or several'], ['none', 'Only when I run it']];
// a start as the form shows it: which kind, and what goes with it
function readStart(w) {
  if (!w.length) return ['none', ''];
  const s = w[0].trim().toLowerCase(), [k, v] = [s.split(/\s+/)[0], s.split(/\s+/).slice(1).join(' ')];
  if (w.length === 1) {
    if (DAYS.some(d => d[0] === k) && /^\d\d?:\d\d$/.test(v)) return [k, v.padStart(5, '0')];
    if (k === 'every') return [k, v];
    if (/^memory below /.test(s)) return ['memory', s.slice(13).replace(/\s/g, '').replace('gb', 'GB')];
    if (s === 'startup') return ['startup', ''];
  }
  return ['other', w.join('\n')];
}
function scheduleForm(box, d, s, name) {
  const fresh = !name, own = s.agents.filter(a => !a.project && a.does === 'text' && !a.council && !a.problem), was = own.find(a => a.name === name);
  if (!fresh && !was) { box.append(el('p', {class: 'none'}, 'This agent cannot be changed here. Its file has a problem, or it is gone.'), plain('All scheduled agents', () => go('schedule'))); return }
  let a = was || {name: '', body: '', profile: '', when: ['weekdays 09:00'], steps: []};
  const others = own.filter(x => !(x.when || []).length && !(x.steps || []).length), ps = s.profiles.filter(p => p.does === 'text'), std = ps.find(p => p.default);
  const steps = a.steps && a.steps.length ? [...a.steps] : [''], list = el('div'), err = said(), save = el('button', {class: 'btn main-a'}, fresh ? 'Create' : 'Save');
  const which = el('select', {id: 'fa', onchange: () => { mine.hidden = !!which.value }}, el('option', {value: ''}, 'A new agent'), others.map(x => el('option', {value: x.name}, x.name)));
  const title = el('input', {id: 'fn', maxlength: '60', placeholder: 'Morning tidy', autocomplete: 'off'}), body = el('textarea', {id: 'fb', rows: '3', placeholder: 'You keep this computer tidy. Never touch anything in ~/projects.'}, a.body);
  const prof = el('select', {id: 'fp'}, el('option', {value: ''}, 'Default' + (std ? ' (' + std.name + ')' : '')), ps.map(p => el('option', {value: p.name, selected: p.name === a.profile}, p.name + (p.runs ? ' · ' + p.runs.name : ''))));
  const [kind0, detail0] = readStart(a.when || []), kind = el('select', {id: 'fw'}, KINDS.map(([v, l]) => el('option', {value: v, selected: v === kind0}, l)));
  const time = el('input', {type: 'time', 'aria-label': 'Time', value: /^\d\d:\d\d$/.test(detail0) ? detail0 : '09:00'}), len = el('input', {'aria-label': 'How often', placeholder: '2h', value: kind0 === 'every' ? detail0 : '2h'}), mem = el('input', {'aria-label': 'How much memory', placeholder: '10GB', value: kind0 === 'memory' ? detail0 : '10GB'});
  const other = el('textarea', {rows: '3', 'aria-label': 'Starts, one per line', placeholder: 'daily 09:00\nbattery below 20%'}, kind0 === 'other' ? detail0 : ''), hint = el('p', {class: 'note1'});
  const paintKind = () => {
    const k = kind.value, clock = DAYS.some(x => x[0] === k);
    time.hidden = !clock; len.hidden = k !== 'every'; mem.hidden = k !== 'memory'; other.hidden = k !== 'other';
    hint.textContent = clock ? 'If this computer was asleep or Askx was off, it runs once when it is back, if less than a day late.' : {every: 'Such as 30m or 2h, at least 5m.', memory: 'Such as 10GB or 15%. At most every 30 minutes.', other: 'One per line: daily 09:00, weekdays 18:30, every 2h, startup, wake, idle 10m, memory below 10GB, battery below 20%, network online, screen unlocked, cron 0 9 * * 1-5.', startup: '', none: 'It then waits on this page until you press Run now.'}[k];
  };
  kind.onchange = paintKind; paintKind();
  const chosen = () => { const k = kind.value; return k === 'none' ? [] : k === 'startup' ? ['startup'] : k === 'every' ? ['every ' + len.value.trim()] : k === 'memory' ? ['memory below ' + mem.value.trim()] : k === 'other' ? other.value.split('\n') : [k + ' ' + time.value] };
  const paint = focus => {
    list.replaceChildren(...steps.map((t, i) => el('div', {class: 'ed'}, el('span', {class: 'n'}, i + 1), el('textarea', {rows: '2', 'aria-label': 'Step ' + (i + 1), placeholder: i ? 'Then what?' : 'What should it do first?', oninput: e => { steps[i] = e.target.value }}, t),
      el('span', {class: 'tools2'}, el('button', {class: 'txt', type: 'button', 'aria-label': 'Move step ' + (i + 1) + ' up', disabled: !i, onclick: () => { [steps[i - 1], steps[i]] = [steps[i], steps[i - 1]]; paint(i - 1) }}, '↑'), el('button', {class: 'txt', type: 'button', 'aria-label': 'Remove step ' + (i + 1), disabled: steps.length < 2, onclick: () => { steps.splice(i, 1); paint(Math.max(0, i - 1)) }}, '×')))),
      steps.length < 10 ? plain('Add a step', () => { steps.push(''); paint(steps.length - 1) }) : el('p', {class: 'note1'}, 'Ten is the most.'));
    if (focus != null) list.querySelectorAll('textarea')[focus].focus();
  };
  paint();
  const field = (id, label, x, more) => el('div', {class: 'fld'}, el('label', {for: id}, label), x, more ? typeof more === 'string' ? el('p', {class: 'note1'}, more) : more : null);
  const mine = el('div', {class: 'mine'}, fresh ? field('fn', 'Name', title) : null, field('fb', 'What should it always know?', body, 'Its instructions, as for any agent.' + (fresh ? ' May be empty.' : '')), field('fp', 'Runs on', prof));
  const drop = fresh ? null : el('button', {class: 'btn del', type: 'button', onclick: () => {
    if (!drop.dataset.sure) { drop.dataset.sure = '1'; drop.textContent = 'Take its start and steps away?'; return }
    doing(err, async () => { await api('settings/agent', {...asIs(was), when: [], steps: []}); go('schedule') });
  }}, 'Stop scheduling it');
  box.append(el('form', {onsubmit: async e => {
    e.preventDefault(); err.hidden = true; save.disabled = true;
    const picked = fresh && own.find(x => x.name === which.value), base = picked ? asIs(picked) : fresh ? {new: true, name: title.value, description: '', body: body.value, profile: prof.value, tools: true} : {...asIs(was), body: body.value, profile: prof.value};
    await doing(err, async () => {
      if (!steps.some(x => x.trim()) && (fresh && !picked)) throw new Failure(0, 'Write at least one step.');
      const r = await api('settings/agent', {...base, when: chosen(), steps});
      S.state = await api('state'); keepPick(); go(fresh && d.on ? 'schedule/a/' + r.name : 'schedule');
    });
    save.disabled = false;
  }}, fresh && others.length ? field('fa', 'Which agent?', which, 'A new one, or one you have, now with a start.') : null, mine,
    field('fw', 'When does it start?', el('div', {class: 'two'}, kind, time, len, mem), [other, hint]),
    el('div', {class: 'fld'}, el('b', {}, 'Steps, in order'), list, el('p', {class: 'note1'}, 'Each step sees what came before. If one fails or you decline something, the rest are not run.' + (fresh ? '' : ' Leave them empty and it follows its instructions alone.'))),
    el('p', {class: 'note1'}, 'It asks before every change.'), err, el('div', {class: 'acts'}, save, plain('Cancel', () => go('schedule')), drop)));
}
// an agent as the server takes it back, with nothing changed
const asIs = a => ({name: a.name, description: a.description, body: a.body, profile: a.profile, tools: a.tools});

// ---- a run in its conversation, and the bar for one that waits

let strip = null;
function runStrip() {
  const r = S.chat && S.chat.run;
  if (!r) return null;
  strip = strip || el('section', {class: 'runs', 'aria-label': 'This run'});
  const key = JSON.stringify([S.id, r]);
  if (strip.dataset.key === key) return strip;
  strip.dataset.key = key;
  const mark = i => {
    if (i + 1 < r.step) return ['ok', 'Done'];
    if (i + 1 > r.step) return ['off', live(r) ? 'Next' : 'Not run'];
    return r.state === 'finished' ? ['ok', 'Done'] : RUNS[r.state];
  };
  strip.replaceChildren(el('div', {class: 'top'}, el('b', {}, S.chat.agent), el('span', {class: 'st ' + RUNS[r.state][0]}, RUNS[r.state][1]), el('button', {class: 'txt', type: 'button', onclick: () => go('schedule/a/' + S.chat.agent)}, 'All its runs')),
    r.steps && r.steps.length > 1 ? el('ol', {class: 'stp'}, r.steps.map((s, i) => { const [c, l] = mark(i); return el('li', {class: c === 'off' ? 'off' : null}, el('span', {class: 'n'}, i + 1), el('div', {class: 'txt2'}, s), el('span', {class: 'st ' + c}, l)) })) : '',
    r.note ? el('p', {class: 'note1'}, r.note) : '');
  return strip;
}
let waited = '';
// onRows is told that the list of conversations changed
function onRows() {
  const w = S.rows.filter(r => r.run === 'waiting'), other = w.filter(r => r.id !== S.id), text = !other.length ? '' : other.length === 1 ? other[0].agent + ' is waiting for you' : other.length + ' scheduled agents are waiting for you';
  $('#waits').textContent = w.length ? w.length + ' waiting' : '';
  $('#bar').hidden = !text; $('#bartext').textContent = text;
  $('#barbtn').onclick = () => go(other.length === 1 ? other[0].id : 'schedule');
  if (text && text !== waited) $('#say').textContent = text;
  waited = text;
  if (/^schedule(\/a\/|$)/.test(S.page)) drawSchedule(true);
}
