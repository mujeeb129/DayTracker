/* daytrack — client. Vanilla JS, no build step, no external requests. */
'use strict';

// --------------------------------------------------------------------- utils

const $ = (sel, root = document) => root.querySelector(sel);
const $$ = (sel, root = document) => Array.from(root.querySelectorAll(sel));

const WEEKDAYS = ['Sun', 'Mon', 'Tue', 'Wed', 'Thu', 'Fri', 'Sat'];
const WEEKDAYS_LONG = ['Sunday', 'Monday', 'Tuesday', 'Wednesday', 'Thursday', 'Friday', 'Saturday'];
const STATUS_GLYPH = { done: '✓', partial: '~', skipped: '✕', missed: '!', pending: '·' };
const STATUS_LABEL = { done: 'Done', partial: 'Partial', skipped: 'Skipped', missed: 'Missed', pending: 'Open' };

const pad = (n) => String(n).padStart(2, '0');
const isoDate = (d) => `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`;
const parseISO = (s) => { const [y, m, d] = s.split('-').map(Number); return new Date(y, m - 1, d); };
const addDays = (iso, n) => { const d = parseISO(iso); d.setDate(d.getDate() + n); return isoDate(d); };
const pct = (v) => `${Math.round((v || 0) * 100)}%`;
const esc = (s) => String(s ?? '').replace(/[&<>"']/g, (c) =>
  ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c]));

function hhmm(mins) {
  const h = Math.floor(mins / 60), m = mins % 60;
  if (!h) return `${m}m`;
  return m ? `${h}h ${m}m` : `${h}h`;
}

function toast(msg, isError = false) {
  const el = $('#toast');
  el.textContent = msg;
  el.classList.toggle('err', isError);
  el.classList.add('on');
  clearTimeout(toast._t);
  toast._t = setTimeout(() => el.classList.remove('on'), 2600);
}

// ----------------------------------------------------------------------- api

async function api(path, { method = 'GET', body } = {}) {
  const res = await fetch(`/api/v1${path}`, {
    method,
    headers: body ? { 'Content-Type': 'application/json' } : undefined,
    body: body ? JSON.stringify(body) : undefined,
    credentials: 'same-origin',
  });
  if (res.status === 401) { state.user = null; showLogin(); throw new Error('signed out'); }
  if (res.status === 204) return null;
  const text = await res.text();
  let data = null;
  try { data = text ? JSON.parse(text) : null; } catch { /* non-JSON body */ }
  if (!res.ok) throw new Error((data && data.error) || `request failed (${res.status})`);
  return data;
}

// --------------------------------------------------------------------- state

const state = {
  user: null,
  today: isoDate(new Date()),
  date: isoDate(new Date()),
  day: null,
  week: [],
  categories: [],
  templates: [],
  activeTemplateId: null,
  selectedTemplateId: null,
  view: 'today',
  rangeDays: 30,
  report: null,
  heatmap: null,
  expanded: new Set(),
};

// ---------------------------------------------------------------------- boot

async function boot() {
  initTheme();
  bindGlobal();
  try {
    const me = await api('/auth/me');
    onSignedIn(me);
  } catch {
    showLogin();
  }
  if ('serviceWorker' in navigator) {
    navigator.serviceWorker.register('/sw.js').catch(() => { /* offline shell is optional */ });
  }
}

function showLogin() {
  $('#app').classList.add('hidden');
  $('#login').classList.remove('hidden');
  $('#login-user').focus();
}

async function onSignedIn(me) {
  state.user = me.user;
  state.today = me.today;
  if (!state.date) state.date = me.today;
  $('#login').classList.add('hidden');
  $('#app').classList.remove('hidden');
  $('#today-label').textContent = me.timezone;
  $('#account-sub').textContent =
    `Signed in as ${me.user.username} · timezone ${me.timezone} · streak target ${pct(me.streak_threshold)}`;
  const chans = me.notifiers || [];
  $('#notify-sub').textContent = chans.length
    ? `Delivering through: ${chans.join(', ')}.`
    : 'No channel configured. Set DAYTRACK_NTFY_URL, DAYTRACK_TELEGRAM_* or DAYTRACK_WEBHOOK_URL and restart.';
  $('#notify-test').disabled = chans.length === 0;

  await Promise.all([loadCategories(), loadTemplates()]);
  await loadDay(state.date);
  switchView('today');
}

// -------------------------------------------------------------------- events

function bindGlobal() {
  $('#login-form').addEventListener('submit', async (e) => {
    e.preventDefault();
    $('#login-error').textContent = '';
    try {
      await api('/auth/login', {
        method: 'POST',
        body: { username: $('#login-user').value, password: $('#login-pass').value },
      });
      onSignedIn(await api('/auth/me'));
    } catch (err) {
      $('#login-error').textContent = err.message;
    }
  });

  $$('.tabs button').forEach((b) => b.addEventListener('click', () => switchView(b.dataset.view)));
  $('#theme-toggle').addEventListener('click', cycleTheme);

  $('#day-prev').addEventListener('click', () => loadDay(addDays(state.date, -1)));
  $('#day-next').addEventListener('click', () => loadDay(addDays(state.date, 1)));
  $('#day-today').addEventListener('click', () => loadDay(state.today));
  $('#day-regen').addEventListener('click', async () => {
    state.day = await api(`/days/${state.date}/regenerate`, { method: 'POST' });
    renderDay();
    loadWeek();
    toast('Plan re-applied to this day');
  });
  $('#entry-add').addEventListener('click', () => openEntryDialog());
  $('#day-save').addEventListener('click', saveDayMeta);

  $('#tpl-new').addEventListener('click', newTemplate);
  $('#tpl-activate').addEventListener('click', activateTemplate);
  $('#tpl-duplicate').addEventListener('click', duplicateTemplate);
  $('#tpl-delete').addEventListener('click', deleteTemplate);
  $('#block-add').addEventListener('click', () => openBlockDialog());
  $('#cat-add').addEventListener('click', () => openCategoryDialog());

  $$('#range-pills button').forEach((b) => b.addEventListener('click', () => {
    state.rangeDays = Number(b.dataset.days);
    $$('#range-pills button').forEach((x) => x.setAttribute('aria-pressed', String(x === b)));
    loadInsights();
  }));
  $$('[data-table]').forEach((b) => b.addEventListener('click', () => {
    const el = $(`#table-${b.dataset.table}`);
    const shown = !el.classList.toggle('hidden');
    b.textContent = shown ? 'Hide data' : 'Show data';
  }));

  $('#password-form').addEventListener('submit', async (e) => {
    e.preventDefault();
    try {
      await api('/auth/password', {
        method: 'POST',
        body: { current: $('#pw-current').value, new: $('#pw-new').value },
      });
      $('#pw-current').value = ''; $('#pw-new').value = '';
      toast('Password updated');
    } catch (err) { toast(err.message, true); }
  });
  $('#logout').addEventListener('click', async () => {
    await api('/auth/logout', { method: 'POST' });
    state.user = null;
    showLogin();
  });
  $('#notify-test').addEventListener('click', async () => {
    try {
      const r = await api('/notifications/test', { method: 'POST' });
      toast(`Test sent via ${r.channel}`);
      loadNotifications();
    } catch (err) { toast(err.message, true); }
  });
  $$('[data-export]').forEach((b) => b.addEventListener('click', () => {
    window.location.href = `/api/v1/export.${b.dataset.export}?days=3650`;
  }));

  document.addEventListener('keydown', (e) => {
    if (e.target.matches('input, textarea, select') || state.view !== 'today') return;
    if (e.key === 'ArrowLeft') loadDay(addDays(state.date, -1));
    if (e.key === 'ArrowRight') loadDay(addDays(state.date, 1));
    if (e.key === 't') loadDay(state.today);
  });

  let resizeTimer;
  window.addEventListener('resize', () => {
    clearTimeout(resizeTimer);
    resizeTimer = setTimeout(() => { if (state.view === 'insights' && state.report) renderInsights(); }, 180);
  });
}

function switchView(view) {
  state.view = view;
  $$('.tabs button').forEach((b) => b.setAttribute('aria-selected', String(b.dataset.view === view)));
  $$('.view').forEach((v) => v.classList.toggle('hidden', v.id !== `view-${view}`));
  if (view === 'insights') loadInsights();
  if (view === 'plan') renderPlan();
  if (view === 'settings') loadNotifications();
}

function initTheme() {
  let saved = null;
  try { saved = localStorage.getItem('daytrack.theme'); } catch { /* storage may be blocked */ }
  if (saved === 'light' || saved === 'dark') document.documentElement.dataset.theme = saved;
}

function cycleTheme() {
  const cur = document.documentElement.dataset.theme;
  const next = cur === 'dark' ? 'light' : cur === 'light' ? '' : 'dark';
  if (next) document.documentElement.dataset.theme = next;
  else delete document.documentElement.dataset.theme;
  try {
    if (next) localStorage.setItem('daytrack.theme', next);
    else localStorage.removeItem('daytrack.theme');
  } catch { /* ignore */ }
  if (state.view === 'insights' && state.report) renderInsights();
  toast(next ? `${next[0].toUpperCase()}${next.slice(1)} theme` : 'Following system theme');
}

// ------------------------------------------------------------------ today view

async function loadDay(date) {
  state.date = date;
  state.day = await api(`/days/${date}`);
  renderDay();
  loadWeek();
}

async function loadWeek() {
  const start = addDays(state.date, -3);
  state.week = await api(`/days/${start}/range?days=7`);
  renderWeek();
}

function renderWeek() {
  const el = $('#weekstrip');
  el.innerHTML = '';
  state.week.forEach((d) => {
    const date = parseISO(d.day);
    const b = document.createElement('button');
    if (d.day === state.date) b.setAttribute('aria-current', 'date');
    const rate = d.stats.total ? d.stats.completion_rate : null;
    b.innerHTML = `<span class="wd">${WEEKDAYS[date.getDay()]}</span>
      <span class="dn">${date.getDate()}</span>
      <span class="bar" style="background:${heatColor(rate)}"></span>`;
    b.title = rate === null ? 'Nothing planned' : `${pct(rate)} complete`;
    b.addEventListener('click', () => loadDay(d.day));
    el.appendChild(b);
  });
}

function renderDay() {
  const d = state.day, s = d.stats;
  const date = parseISO(d.day);
  const isToday = d.day === state.today;

  $('#day-rate').textContent = s.total ? pct(s.completion_rate) : '—';
  $('#day-name').textContent =
    `${isToday ? 'Today · ' : ''}${WEEKDAYS_LONG[date.getDay()]} ${date.getDate()} ` +
    `${date.toLocaleString(undefined, { month: 'long' })}`;

  $('#day-stats').innerHTML = s.total ? `
    <span><b>${s.done}</b> done</span>
    <span><b>${s.partial}</b> partial</span>
    <span><b>${s.pending}</b> open</span>
    <span><b>${s.missed}</b> missed</span>
    <span><b>${s.skipped}</b> skipped</span>
    <span><b>${hhmm(s.actual_minutes)}</b> logged of ${hhmm(s.planned_minutes)} planned</span>`
    : '<span>Nothing planned for this day yet.</span>';

  const list = $('#entries');
  list.innerHTML = '';
  if (!d.entries.length) {
    list.innerHTML = `<div class="empty">No blocks for this day.<br>
      Add a one-off entry, or build a weekly template under <b>Plan</b>.</div>`;
  }
  d.entries.forEach((e) => list.appendChild(entryRow(e)));

  $('#day-note').value = d.note || '';
  renderRating($('#day-mood'), d.mood);
  renderRating($('#day-energy'), d.energy);
}

function entryRow(e) {
  const wrap = document.createElement('div');
  wrap.className = `entry ${e.status}`;
  const cat = e.category_name
    ? `<span class="chip"><i class="swatch" style="background:${esc(e.category_color)}"></i>${esc(e.category_name)}</span>` : '';
  const tags = (e.tags || []).map((t) => `<span class="chip tag">${esc(t)}</span>`).join('');
  const optional = e.is_required ? '' : '<span class="chip optional">optional</span>';
  const logged = e.actual_minutes != null ? `<span class="chip">${hhmm(e.actual_minutes)} logged</span>` : '';

  wrap.innerHTML = `
    <div class="entry-main">
      <div class="entry-time">${e.start_time}–${e.end_time}</div>
      <div class="entry-body">
        <div class="entry-title">${esc(e.title)}</div>
        <div class="entry-meta">
          <span class="status ${e.status}"><span class="glyph" aria-hidden="true">${STATUS_GLYPH[e.status]}</span>${STATUS_LABEL[e.status]}</span>
          ${cat}${tags}${optional}${logged}
        </div>
      </div>
      <div class="entry-actions">
        <button class="act" data-set="done" aria-pressed="${e.status === 'done'}" title="Done">✓</button>
        <button class="act" data-set="partial" aria-pressed="${e.status === 'partial'}" title="Partial">~</button>
        <button class="act" data-set="skipped" aria-pressed="${e.status === 'skipped'}" title="Skipped">✕</button>
        <button class="act" data-toggle title="Details">⋯</button>
      </div>
    </div>`;

  wrap.querySelectorAll('[data-set]').forEach((btn) => {
    btn.addEventListener('click', async () => {
      const next = e.status === btn.dataset.set ? 'pending' : btn.dataset.set;
      await patchEntry(e.id, { status: next });
    });
  });
  wrap.querySelector('[data-toggle]').addEventListener('click', () => {
    if (state.expanded.has(e.id)) state.expanded.delete(e.id); else state.expanded.add(e.id);
    renderDay();
  });
  wrap.querySelector('.entry-body').addEventListener('click', () => {
    if (state.expanded.has(e.id)) state.expanded.delete(e.id); else state.expanded.add(e.id);
    renderDay();
  });

  if (state.expanded.has(e.id)) wrap.appendChild(entryDetail(e));
  return wrap;
}

function entryDetail(e) {
  const box = document.createElement('div');
  box.className = 'entry-detail';
  box.innerHTML = `
    <div class="inline-fields">
      <label class="field"><span>Minutes actually spent</span>
        <input type="number" min="0" max="1440" step="5" data-f="actual" value="${e.actual_minutes ?? ''}" placeholder="${e.planned_minutes}"></label>
      <div class="field"><span>Mood</span><div class="rating" data-f="mood"></div></div>
      <div class="field"><span>Energy</span><div class="rating" data-f="energy"></div></div>
    </div>
    <label class="field"><span>Note</span><textarea data-f="note" placeholder="What actually happened?">${esc(e.note || '')}</textarea></label>
    <div class="row">
      <button class="btn small primary" data-a="save">Save</button>
      <button class="btn small" data-a="edit">Edit block</button>
      <button class="btn small" data-a="missed">Mark missed</button>
      <div style="flex:1"></div>
      <button class="btn small danger" data-a="delete">Delete</button>
    </div>`;

  let mood = e.mood, energy = e.energy;
  renderRating($('[data-f="mood"]', box), mood, (v) => { mood = v; });
  renderRating($('[data-f="energy"]', box), energy, (v) => { energy = v; });

  $('[data-a="save"]', box).addEventListener('click', async () => {
    const raw = $('[data-f="actual"]', box).value;
    await patchEntry(e.id, {
      actual_minutes: raw === '' ? null : Number(raw),
      mood: mood ?? null,
      energy: energy ?? null,
      note: $('[data-f="note"]', box).value,
    });
    toast('Entry saved');
  });
  $('[data-a="missed"]', box).addEventListener('click', () => patchEntry(e.id, { status: 'missed' }));
  $('[data-a="edit"]', box).addEventListener('click', () => openEntryDialog(e));
  $('[data-a="delete"]', box).addEventListener('click', async () => {
    await api(`/entries/${e.id}`, { method: 'DELETE' });
    state.expanded.delete(e.id);
    await loadDay(state.date);
    toast('Entry deleted');
  });
  return box;
}

function renderRating(el, value, onPick) {
  el.innerHTML = '';
  for (let i = 1; i <= 5; i++) {
    const b = document.createElement('button');
    b.type = 'button';
    b.textContent = i;
    b.setAttribute('aria-pressed', String(value === i));
    b.setAttribute('aria-label', `${el.dataset.field || 'rating'} ${i} of 5`);
    b.addEventListener('click', () => {
      value = value === i ? null : i;
      renderRating(el, value, onPick);
      if (onPick) onPick(value);
    });
    el.appendChild(b);
  }
  el._value = value;
}

async function patchEntry(id, patch) {
  try {
    await api(`/entries/${id}`, { method: 'PATCH', body: patch });
    await loadDay(state.date);
  } catch (err) { toast(err.message, true); }
}

async function saveDayMeta() {
  try {
    state.day = await api(`/days/${state.date}`, {
      method: 'PATCH',
      body: {
        note: $('#day-note').value,
        mood: $('#day-mood')._value ?? null,
        energy: $('#day-energy')._value ?? null,
      },
    });
    renderDay();
    toast('Day saved');
  } catch (err) { toast(err.message, true); }
}

// ------------------------------------------------------------------- plan view

async function loadCategories() {
  state.categories = await api('/categories');
}

async function loadTemplates() {
  state.templates = await api('/templates');
  const active = state.templates.find((t) => t.is_active);
  state.activeTemplateId = active ? active.id : null;
  if (!state.templates.some((t) => t.id === state.selectedTemplateId)) {
    state.selectedTemplateId = active ? active.id : (state.templates[0]?.id ?? null);
  }
}

function renderPlan() {
  const list = $('#tpl-list');
  list.innerHTML = '';
  state.templates.forEach((t) => {
    const b = document.createElement('button');
    b.textContent = t.is_active ? `${t.name} · active` : t.name;
    b.setAttribute('aria-pressed', String(t.id === state.selectedTemplateId));
    b.addEventListener('click', () => { state.selectedTemplateId = t.id; renderPlan(); });
    list.appendChild(b);
  });
  if (!state.templates.length) {
    list.innerHTML = '<div class="empty">No templates yet — create one to start generating days.</div>';
  }

  const tpl = state.templates.find((t) => t.id === state.selectedTemplateId);
  $('#tpl-detail').classList.toggle('hidden', !tpl);
  if (tpl) {
    $('#tpl-name').textContent = tpl.name;
    const mins = tpl.blocks.reduce((a, b) => a + blockMinutes(b), 0);
    $('#tpl-sub').textContent =
      `${tpl.blocks.length} block${tpl.blocks.length === 1 ? '' : 's'} · ${hhmm(mins)} scheduled per full week pass` +
      (tpl.is_active ? ' · generating new days' : ' · inactive');
    $('#tpl-activate').disabled = tpl.is_active;
    renderBlocks(tpl);
  }
  renderCategories();
}

function blockMinutes(b) {
  const [sh, sm] = b.start_time.split(':').map(Number);
  const [eh, em] = b.end_time.split(':').map(Number);
  let d = (eh * 60 + em) - (sh * 60 + sm);
  if (d <= 0) d += 1440;
  return d * (b.days?.length || 1);
}

function renderBlocks(tpl) {
  const el = $('#blocks');
  el.innerHTML = '';
  if (!tpl.blocks.length) {
    el.innerHTML = '<div class="empty">No blocks yet. Add the fixed points of your day first — wake, work, gym, wind-down.</div>';
    return;
  }
  tpl.blocks.forEach((b) => {
    const cat = state.categories.find((c) => c.id === b.category_id);
    const row = document.createElement('div');
    row.className = `block-row${b.active ? '' : ' inactive'}`;
    row.innerHTML = `
      <span class="t">${b.start_time}–${b.end_time}</span>
      <span class="n">${esc(b.title)}
        ${cat ? `<span class="chip"><i class="swatch" style="background:${esc(cat.color)}"></i>${esc(cat.name)}</span>` : ''}
        ${b.is_required ? '' : '<span class="chip optional">optional</span>'}</span>
      <span class="dayflags">${WEEKDAYS.map((w, i) =>
        `<i class="${b.days.includes(i) ? 'on' : ''}" title="${WEEKDAYS_LONG[i]}">${w[0]}</i>`).join('')}</span>
      <button class="btn small" data-a="edit">Edit</button>
      <button class="btn small danger" data-a="del" aria-label="Delete block">✕</button>`;
    $('[data-a="edit"]', row).addEventListener('click', () => openBlockDialog(b));
    $('[data-a="del"]', row).addEventListener('click', async () => {
      await api(`/blocks/${b.id}`, { method: 'DELETE' });
      await loadTemplates(); renderPlan();
      toast('Block removed — run “Sync plan” on a day to drop it there too');
    });
    el.appendChild(row);
  });
}

function renderCategories() {
  const el = $('#categories');
  el.innerHTML = '';
  state.categories.forEach((c) => {
    const row = document.createElement('div');
    row.className = 'block-row';
    row.innerHTML = `
      <span class="t" style="min-width:0"><i style="display:inline-block;width:11px;height:11px;border-radius:50%;background:${esc(c.color)}"></i></span>
      <span class="n">${esc(c.name)}</span>
      <button class="btn small" data-a="edit">Edit</button>
      <button class="btn small danger" data-a="del" aria-label="Delete category">✕</button>`;
    $('[data-a="edit"]', row).addEventListener('click', () => openCategoryDialog(c));
    $('[data-a="del"]', row).addEventListener('click', async () => {
      await api(`/categories/${c.id}`, { method: 'DELETE' });
      await loadCategories(); renderPlan();
      toast('Category deleted — past entries keep their history');
    });
    el.appendChild(row);
  });
  if (!state.categories.length) el.innerHTML = '<div class="empty">No categories.</div>';
}

async function newTemplate() {
  const name = await prompt1('New template', 'Name', '');
  if (!name) return;
  const t = await api('/templates', { method: 'POST', body: { name, activate: !state.activeTemplateId } });
  await loadTemplates();
  state.selectedTemplateId = t.id;
  renderPlan();
}

async function activateTemplate() {
  await api(`/templates/${state.selectedTemplateId}/activate`, { method: 'POST' });
  await loadTemplates(); renderPlan();
  toast('Template activated — new days generate from it');
}

async function duplicateTemplate() {
  const tpl = state.templates.find((t) => t.id === state.selectedTemplateId);
  const name = await prompt1('Duplicate template', 'New name', `${tpl.name} copy`);
  if (!name) return;
  const t = await api(`/templates/${tpl.id}/duplicate`, { method: 'POST', body: { name } });
  await loadTemplates();
  state.selectedTemplateId = t.id;
  renderPlan();
}

async function deleteTemplate() {
  const tpl = state.templates.find((t) => t.id === state.selectedTemplateId);
  if (!window.confirm(`Delete “${tpl.name}”? Days already generated keep their entries.`)) return;
  await api(`/templates/${tpl.id}`, { method: 'DELETE' });
  await loadTemplates(); renderPlan();
}

// ---------------------------------------------------------------- dialogs

function openDialog(title, html, onOk) {
  $('#dlg-title').textContent = title;
  $('#dlg-content').innerHTML = html;
  const dlg = $('#dlg');
  dlg.returnValue = '';
  const handler = async () => {
    dlg.removeEventListener('close', handler);
    if (dlg.returnValue !== 'ok') return;
    try { await onOk(); } catch (err) { toast(err.message, true); }
  };
  dlg.addEventListener('close', handler);
  dlg.showModal();
  return dlg;
}

function prompt1(title, label, value) {
  return new Promise((resolve) => {
    openDialog(title, `<label class="field"><span>${esc(label)}</span>
      <input type="text" id="p1" value="${esc(value)}"></label>`, () => resolve($('#p1').value.trim()));
    const dlg = $('#dlg');
    dlg.addEventListener('close', () => { if (dlg.returnValue !== 'ok') resolve(null); }, { once: true });
    setTimeout(() => $('#p1')?.focus(), 30);
  });
}

function categoryOptions(selected) {
  return ['<option value="">No category</option>']
    .concat(state.categories.map((c) =>
      `<option value="${c.id}"${c.id === selected ? ' selected' : ''}>${esc(c.name)}</option>`)).join('');
}

function dayPickerHTML(days) {
  return `<div class="daypicker" id="days">${WEEKDAYS.map((w, i) =>
    `<button type="button" data-d="${i}" aria-pressed="${days.includes(i)}">${w}</button>`).join('')}</div>`;
}

function wireDayPicker() {
  $$('#days button').forEach((b) => b.addEventListener('click', () => {
    b.setAttribute('aria-pressed', b.getAttribute('aria-pressed') === 'true' ? 'false' : 'true');
  }));
}

function pickedDays() {
  return $$('#days button').filter((b) => b.getAttribute('aria-pressed') === 'true').map((b) => Number(b.dataset.d));
}

function openBlockDialog(block) {
  const b = block || {
    title: '', start_time: '09:00', end_time: '10:00', days: [1, 2, 3, 4, 5],
    category_id: null, tags: [], is_required: true, remind_at_start: true, remind_if_missed: true, active: true,
  };
  openDialog(block ? 'Edit block' : 'New block', `
    <label class="field"><span>Title</span><input type="text" id="b-title" value="${esc(b.title)}" placeholder="Deep work"></label>
    <div class="inline-fields">
      <label class="field"><span>Start</span><input type="time" id="b-start" value="${b.start_time}"></label>
      <label class="field"><span>End</span><input type="time" id="b-end" value="${b.end_time}"></label>
    </div>
    <label class="field"><span>Repeats on</span></label>
    ${dayPickerHTML(b.days)}
    <label class="field" style="margin-top:12px"><span>Category</span>
      <select id="b-cat">${categoryOptions(b.category_id)}</select></label>
    <label class="field"><span>Tags (comma separated)</span>
      <input type="text" id="b-tags" value="${esc((b.tags || []).join(', '))}" placeholder="focus, health"></label>
    <div class="row" style="gap:16px">
      <label class="switch"><input type="checkbox" id="b-req" ${b.is_required ? 'checked' : ''}> Counts toward completion</label>
      <label class="switch"><input type="checkbox" id="b-r1" ${b.remind_at_start ? 'checked' : ''}> Remind at start</label>
      <label class="switch"><input type="checkbox" id="b-r2" ${b.remind_if_missed ? 'checked' : ''}> Nudge if still open</label>
      <label class="switch"><input type="checkbox" id="b-active" ${b.active !== false ? 'checked' : ''}> Active</label>
    </div>`, async () => {
    const body = {
      title: $('#b-title').value.trim(),
      start_time: $('#b-start').value,
      end_time: $('#b-end').value,
      days: pickedDays(),
      category_id: $('#b-cat').value ? Number($('#b-cat').value) : null,
      tags: splitTags($('#b-tags').value),
      is_required: $('#b-req').checked,
      remind_at_start: $('#b-r1').checked,
      remind_if_missed: $('#b-r2').checked,
      active: $('#b-active').checked,
    };
    if (block) await api(`/blocks/${block.id}`, { method: 'PATCH', body });
    else await api(`/templates/${state.selectedTemplateId}/blocks`, { method: 'POST', body });
    await loadTemplates();
    renderPlan();
    toast(block ? 'Block updated' : 'Block added');
  });
  wireDayPicker();
}

function openEntryDialog(entry) {
  const e = entry || {
    title: '', start_time: '09:00', end_time: '10:00', category_id: null,
    tags: [], is_required: true,
  };
  openDialog(entry ? 'Edit entry' : `New entry · ${state.date}`, `
    <label class="field"><span>Title</span><input type="text" id="e-title" value="${esc(e.title)}"></label>
    <div class="inline-fields">
      <label class="field"><span>Start</span><input type="time" id="e-start" value="${e.start_time}"></label>
      <label class="field"><span>End</span><input type="time" id="e-end" value="${e.end_time}"></label>
    </div>
    <label class="field"><span>Category</span><select id="e-cat">${categoryOptions(e.category_id)}</select></label>
    <label class="field"><span>Tags (comma separated)</span>
      <input type="text" id="e-tags" value="${esc((e.tags || []).join(', '))}"></label>
    <label class="switch"><input type="checkbox" id="e-req" ${e.is_required ? 'checked' : ''}> Counts toward completion</label>
    `, async () => {
    const common = {
      title: $('#e-title').value.trim(),
      start_time: $('#e-start').value,
      end_time: $('#e-end').value,
      category_id: $('#e-cat').value ? Number($('#e-cat').value) : null,
      tags: splitTags($('#e-tags').value),
      is_required: $('#e-req').checked,
    };
    if (entry) await api(`/entries/${entry.id}`, { method: 'PATCH', body: common });
    else await api('/entries', { method: 'POST', body: { day: state.date, ...common } });
    await loadDay(state.date);
    toast(entry ? 'Entry updated' : 'Entry added');
  });
  setTimeout(() => $('#e-title')?.focus(), 30);
}

function openCategoryDialog(cat) {
  const c = cat || { name: '', color: '#4f7cff', archived: false, position: state.categories.length };
  openDialog(cat ? 'Edit category' : 'New category', `
    <label class="field"><span>Name</span><input type="text" id="c-name" value="${esc(c.name)}"></label>
    <label class="field"><span>Colour</span><input type="color" id="c-color" value="${esc(c.color)}" style="height:38px;padding:3px"></label>`,
    async () => {
      const body = { id: c.id ?? 0, name: $('#c-name').value.trim(), color: $('#c-color').value, archived: false, position: c.position ?? 0 };
      if (cat) await api(`/categories/${cat.id}`, { method: 'PATCH', body });
      else await api('/categories', { method: 'POST', body });
      await loadCategories();
      renderPlan();
    });
}

const splitTags = (s) => s.split(',').map((t) => t.trim().toLowerCase()).filter(Boolean);

// --------------------------------------------------------------- insights

async function loadInsights() {
  const days = state.rangeDays;
  $('#range-sub').textContent = `Last ${days} days, ending ${state.today}.`;
  const [report, heat] = await Promise.all([
    api(`/analytics?days=${days}`),
    api('/analytics/heatmap?days=365'),
  ]);
  state.report = report;
  state.heatmap = heat;
  renderInsights();
}

function renderInsights() {
  const r = state.report;
  const s = r.summary, st = r.streaks;

  $('#tiles').innerHTML = [
    tile('Completion', pct(s.completion_rate), `${s.done} done · ${s.partial} partial of ${s.total_entries} entries`),
    tile('Current streak', `${st.current}d`, `Best ${st.longest}d · target ${pct(st.threshold)} of a day`),
    tile('Days on target', `${s.days_hit_target}/${s.days_tracked}`, `Days where you hit ${pct(st.threshold)}`),
    tile('Time logged', hhmm(s.actual_minutes), `${pct(s.adherence_minutes)} of ${hhmm(s.planned_minutes)} planned`),
    tile('Avg mood', s.avg_mood ? s.avg_mood.toFixed(1) : '—', s.avg_energy ? `Energy ${s.avg_energy.toFixed(1)}` : 'Rate a few entries'),
  ].join('');

  lineChart($('#chart-trend'), r.daily);
  dataTable($('#table-trend'),
    ['Day', 'Done', 'Partial', 'Missed', 'Open', 'Rate'],
    r.daily.map((d) => [d.day, d.done, d.partial, d.missed, d.pending, pct(d.completion_rate)]));

  const cats = r.categories.filter((c) => c.total > 0);
  barChart($('#chart-cat'), cats.map((c) => ({
    label: c.label, value: c.completion_rate, swatch: c.color, empty: c.scored === 0,
    note: `${c.done}/${c.total} done · ${hhmm(c.planned_minutes)} planned`,
  })), { horizontal: true });
  dataTable($('#table-cat'), ['Category', 'Entries', 'Done', 'Rate', 'Planned'],
    cats.map((c) => [c.label, c.total, c.done, rateText(c), hhmm(c.planned_minutes)]));

  // Weekdays and hours get a complete axis: an untouched Tuesday is an empty
  // slot, not a zero — collapsing the axis to the buckets that happen to have
  // data would space them evenly and imply a rhythm that isn't there.
  const byKey = (rows) => Object.fromEntries(rows.map((x) => [Number(x.key), x]));

  const wdRows = byKey(r.weekdays);
  const wd = WEEKDAYS.map((label, i) => {
    const w = wdRows[i];
    return w && w.scored
      ? { label, value: w.completion_rate, note: `${w.done}/${w.total} done` }
      : { label, value: 0, empty: true };
  });
  barChart($('#chart-weekday'), wd, { horizontal: false });
  dataTable($('#table-wd'), ['Day', 'Entries', 'Done', 'Rate'],
    r.weekdays.map((w) => [WEEKDAYS[Number(w.key)] || w.label, w.total, w.done, rateText(w)]));

  const hourRows = byKey(r.hours);
  const hours = Array.from({ length: 24 }, (_, i) => {
    const h = hourRows[i];
    const label = `${pad(i)}:00`;
    return h && h.scored
      ? { label, value: h.completion_rate, note: `${h.done}/${h.total} done` }
      : { label, value: 0, empty: true };
  });
  barChart($('#chart-hour'), hours, { horizontal: false, sparseLabels: true });
  dataTable($('#table-hour'), ['Hour', 'Entries', 'Done', 'Rate'],
    r.hours.map((h) => [h.label, h.total, h.done, rateText(h)]));

  renderHeatmap();

  const tags = r.tags.filter((t) => t.total > 0).slice(0, 20);
  if (tags.length) {
    dataTable($('#tags-table'), ['Tag', 'Entries', 'Done', 'Rate', 'Logged'],
      tags.map((t) => [`#${t.label}`, t.total, t.done, rateText(t), hhmm(t.actual_minutes)]));
  } else {
    $('#tags-table').innerHTML = '<div class="empty">No tags used in this range.</div>';
  }
}

/** A group with nothing scored (all optional, or all skipped) has no rate. */
const rateText = (g) => (g.scored ? pct(g.completion_rate) : '—');

const tile = (k, v, n) =>
  `<div class="tile"><div class="k">${esc(k)}</div><div class="v">${esc(v)}</div><div class="n">${esc(n)}</div></div>`;

function dataTable(el, headers, rows) {
  if (!rows.length) { el.innerHTML = '<div class="empty">No data in this range.</div>'; return; }
  el.innerHTML = `<table class="data"><thead><tr>${headers.map((h, i) =>
    `<th class="${i ? 'num' : ''}">${esc(h)}</th>`).join('')}</tr></thead><tbody>${rows.map((r) =>
    `<tr>${r.map((c, i) => `<td class="${i ? 'num' : ''}">${esc(c)}</td>`).join('')}</tr>`).join('')}</tbody></table>`;
}

// ------------------------------------------------------------------ charts

const NS = 'http://www.w3.org/2000/svg';
const mk = (tag, attrs = {}) => {
  const el = document.createElementNS(NS, tag);
  for (const [k, v] of Object.entries(attrs)) el.setAttribute(k, v);
  return el;
};
const css = (name) => getComputedStyle(document.documentElement).getPropertyValue(name).trim();

function chartFrame(host, height) {
  host.innerHTML = '';
  const width = Math.max(host.clientWidth || 640, 320);
  const svg = mk('svg', { class: 'chart', width, height, viewBox: `0 0 ${width} ${height}`, role: 'img' });
  host.appendChild(svg);
  const tip = document.createElement('div');
  tip.className = 'tooltip';
  host.appendChild(tip);
  return { svg, tip, width, height };
}

function showTip(tip, host, x, y, html) {
  tip.innerHTML = html;
  tip.style.left = `${Math.min(Math.max(x, 60), host.clientWidth - 60)}px`;
  tip.style.top = `${y}px`;
  tip.classList.add('on');
}

/** Single-series line chart of completion rate over time, with a crosshair. */
function lineChart(host, daily) {
  if (!daily.length) { host.innerHTML = '<div class="empty">No days tracked in this range.</div>'; return; }
  const H = 220, padL = 44, padR = 18, padT = 14, padB = 26;
  const { svg, tip, width } = chartFrame(host, H);
  const plotW = width - padL - padR, plotH = H - padT - padB;

  const n = daily.length;
  const x = (i) => padL + (n === 1 ? plotW / 2 : (i / (n - 1)) * plotW);
  const y = (v) => padT + plotH - v * plotH;

  // Recessive solid hairline grid.
  [0, 0.25, 0.5, 0.75, 1].forEach((v) => {
    svg.appendChild(mk('line', {
      x1: padL, x2: width - padR, y1: y(v), y2: y(v),
      stroke: v === 0 ? css('--axis') : css('--grid'), 'stroke-width': 1,
    }));
    const t = mk('text', { x: padL - 8, y: y(v) + 4, 'text-anchor': 'end', fill: css('--muted'), 'font-size': 10.5 });
    t.textContent = `${v * 100}%`;
    svg.appendChild(t);
  });

  const pts = daily.map((d, i) => [x(i), y(d.completion_rate)]);
  const path = pts.map((p, i) => `${i ? 'L' : 'M'}${p[0].toFixed(1)},${p[1].toFixed(1)}`).join(' ');
  svg.appendChild(mk('path', {
    d: `${path} L${pts[n - 1][0].toFixed(1)},${y(0)} L${pts[0][0].toFixed(1)},${y(0)} Z`,
    fill: css('--series-1-soft'), stroke: 'none',
  }));
  svg.appendChild(mk('path', {
    d: path, fill: 'none', stroke: css('--series-1'),
    'stroke-width': 2, 'stroke-linejoin': 'round', 'stroke-linecap': 'round',
  }));

  // Markers only where they can breathe — on a narrow phone a month of points
  // would smear into a solid band.
  if (n > 1 && plotW / (n - 1) >= 14) {
    pts.forEach(([px, py]) => svg.appendChild(mk('circle', {
      cx: px, cy: py, r: 3, fill: css('--series-1'), stroke: css('--surface'), 'stroke-width': 2,
    })));
  }

  // Direct-label the last point only — never a number on every point.
  const last = daily[n - 1];
  const lbl = mk('text', {
    x: width - padR, y: Math.max(pts[n - 1][1] - 11, padT + 9),
    'text-anchor': 'end', fill: css('--ink-2'), 'font-size': 11, 'font-weight': 600,
  });
  lbl.textContent = pct(last.completion_rate);
  svg.appendChild(lbl);

  // x axis: first, middle, last
  [0, Math.floor((n - 1) / 2), n - 1].filter((v, i, a) => a.indexOf(v) === i).forEach((i) => {
    const t = mk('text', { x: x(i), y: H - 8, 'text-anchor': 'middle', fill: css('--muted'), 'font-size': 10.5 });
    t.textContent = daily[i].day.slice(5);
    svg.appendChild(t);
  });

  const cross = mk('line', {
    y1: padT, y2: padT + plotH, stroke: css('--axis'), 'stroke-width': 1, opacity: 0,
  });
  svg.appendChild(cross);

  const onMove = (ev) => {
    const rect = svg.getBoundingClientRect();
    const cx = (ev.touches ? ev.touches[0].clientX : ev.clientX) - rect.left;
    let i = n === 1 ? 0 : Math.round(((cx - padL) / plotW) * (n - 1));
    i = Math.max(0, Math.min(n - 1, i));
    const d = daily[i];
    cross.setAttribute('x1', x(i)); cross.setAttribute('x2', x(i)); cross.setAttribute('opacity', 1);
    showTip(tip, host, x(i), y(d.completion_rate) - 4,
      `<b>${d.day}</b> · ${WEEKDAYS[d.weekday]}<br>${pct(d.completion_rate)} — ${d.done} done, ${d.partial} partial, ${d.missed} missed`);
  };
  svg.addEventListener('mousemove', onMove);
  svg.addEventListener('touchstart', onMove, { passive: true });
  svg.addEventListener('touchmove', onMove, { passive: true });
  svg.addEventListener('mouseleave', () => { cross.setAttribute('opacity', 0); tip.classList.remove('on'); });
}

/** Single-series bar chart, horizontal (long labels) or vertical. */
function barChart(host, items, { horizontal = false, sparseLabels = false } = {}) {
  if (!items.length) { host.innerHTML = '<div class="empty">Nothing to compare yet.</div>'; return; }
  const color = css('--series-1');

  if (horizontal) {
    const rowH = 30, padL = 4, padR = 46, H = items.length * rowH + 8;
    const { svg, tip, width } = chartFrame(host, H);
    const labelW = Math.min(140, Math.max(72, width * 0.3));
    const trackW = width - labelW - padL - padR;

    items.forEach((it, i) => {
      const cy = i * rowH + 6;
      if (it.swatch) {
        svg.appendChild(mk('circle', { cx: padL + 5, cy: cy + 9, r: 4, fill: it.swatch }));
      }
      const t = mk('text', {
        x: padL + (it.swatch ? 15 : 0), y: cy + 13, fill: css('--ink-2'), 'font-size': 12,
      });
      t.textContent = it.label.length > 18 ? `${it.label.slice(0, 17)}…` : it.label;
      svg.appendChild(t);

      svg.appendChild(mk('rect', {
        x: labelW, y: cy + 4, width: trackW, height: 12, rx: 4, fill: css('--grid'),
      }));
      if (!it.empty) {
        svg.appendChild(mk('rect', {
          x: labelW, y: cy + 4, width: Math.max(2, it.value * trackW),
          height: 12, rx: 4, fill: color,
        }));
      }

      const v = mk('text', {
        x: width - 4, y: cy + 14, 'text-anchor': 'end',
        fill: it.empty ? css('--muted') : css('--ink'),
        'font-size': 11.5, 'font-weight': 600,
      });
      v.textContent = it.empty ? '—' : pct(it.value);
      svg.appendChild(v);

      const hit = mk('rect', { x: 0, y: cy, width, height: rowH - 2, fill: 'transparent' });
      hit.addEventListener('mousemove', (ev) => {
        const r = svg.getBoundingClientRect();
        showTip(tip, host, ev.clientX - r.left, cy + 6,
          it.empty
            ? `<b>${esc(it.label)}</b><br>Nothing scored — ${esc(it.note || '')}`
            : `<b>${esc(it.label)}</b><br>${pct(it.value)} — ${esc(it.note || '')}`);
      });
      hit.addEventListener('mouseleave', () => tip.classList.remove('on'));
      svg.appendChild(hit);
    });
    return;
  }

  const H = 190, padT = 12, padB = 26, padL = 44, padR = 10;
  const { svg, tip, width } = chartFrame(host, H);
  const plotH = H - padT - padB, plotW = width - padL - padR;
  const band = plotW / items.length;
  const barW = Math.max(4, Math.min(38, band - 4)); // 2px surface gap either side

  [0, 0.5, 1].forEach((v) => {
    const yy = padT + plotH - v * plotH;
    svg.appendChild(mk('line', {
      x1: padL, x2: width - padR, y1: yy, y2: yy,
      stroke: v === 0 ? css('--axis') : css('--grid'), 'stroke-width': 1,
    }));
    const t = mk('text', { x: padL - 8, y: yy + 4, 'text-anchor': 'end', fill: css('--muted'), 'font-size': 10.5 });
    t.textContent = `${v * 100}%`;
    svg.appendChild(t);
  });

  items.forEach((it, i) => {
    const cx = padL + i * band + band / 2;
    const baseline = padT + plotH;
    if (it.empty) {
      // No entries in this bucket: an empty slot, not a zero result.
      svg.appendChild(mk('line', {
        x1: cx - barW / 2, x2: cx + barW / 2, y1: baseline, y2: baseline,
        stroke: css('--axis'), 'stroke-width': 2, 'stroke-linecap': 'round',
      }));
    } else {
      const h = Math.max(2, it.value * plotH);
      svg.appendChild(mk('path', {
        d: topRoundedBar(cx - barW / 2, baseline - h, barW, h, 4), fill: color,
      }));
    }
    if (!sparseLabels || i % 3 === 0) {
      const t = mk('text', { x: cx, y: H - 8, 'text-anchor': 'middle', fill: css('--muted'), 'font-size': 10.5 });
      t.textContent = it.label;
      svg.appendChild(t);
    }
    const hit = mk('rect', { x: cx - band / 2, y: padT, width: band, height: plotH, fill: 'transparent' });
    hit.addEventListener('mousemove', () => showTip(tip, host, cx, baseline - (it.empty ? 0 : it.value * plotH),
      it.empty
        ? `<b>${esc(it.label)}</b><br>No entries in this range`
        : `<b>${esc(it.label)}</b><br>${pct(it.value)} — ${esc(it.note || '')}`));
    hit.addEventListener('mouseleave', () => tip.classList.remove('on'));
    svg.appendChild(hit);
  });
}

/** Bar path with only the data end (the top) rounded, anchored to the baseline. */
function topRoundedBar(x, y, w, h, r) {
  const rr = Math.min(r, w / 2, h);
  return `M${x},${y + h} L${x},${y + rr} Q${x},${y} ${x + rr},${y} ` +
         `L${x + w - rr},${y} Q${x + w},${y} ${x + w},${y + rr} L${x + w},${y + h} Z`;
}

function heatColor(rate) {
  if (rate === null || rate === undefined) return css('--heat-0') || '#eceae3';
  if (rate <= 0) return css('--heat-1');
  if (rate < 0.4) return css('--heat-2');
  if (rate < 0.7) return css('--heat-3');
  if (rate < 0.9) return css('--heat-4');
  return css('--heat-5');
}

function renderHeatmap() {
  const el = $('#heatmap');
  el.innerHTML = '';
  const days = state.heatmap.days || {};
  const end = parseISO(state.heatmap.to);
  const start = parseISO(state.heatmap.from);
  // Start on the Sunday on or before `from` so weeks line up in columns.
  start.setDate(start.getDate() - start.getDay());

  for (let d = new Date(start); d <= end; d.setDate(d.getDate() + 1)) {
    const iso = isoDate(d);
    const rate = Object.prototype.hasOwnProperty.call(days, iso) ? days[iso] : null;
    const cell = document.createElement('i');
    cell.style.background = heatColor(rate);
    cell.title = rate === null ? `${iso} · nothing tracked` : `${iso} · ${pct(rate)} complete`;
    if (iso === state.today) cell.style.boxShadow = `0 0 0 1.5px ${css('--ink')}`;
    el.appendChild(cell);
  }

  $('#heat-scale').innerHTML =
    `<span>Less</span>` +
    ['--heat-1', '--heat-2', '--heat-3', '--heat-4', '--heat-5']
      .map((v) => `<i style="background:${css(v)}"></i>`).join('') +
    `<span>More</span><span style="margin-left:10px"><i style="background:${css('--heat-0')};display:inline-block;vertical-align:-2px"></i> nothing tracked</span>`;
}

// ------------------------------------------------------------- notifications

async function loadNotifications() {
  try {
    const list = await api('/notifications?limit=25');
    const el = $('#notify-log');
    if (!list.length) { el.innerHTML = '<div class="empty">No reminders sent yet.</div>'; return; }
    dataTable(el, ['When', 'Kind', 'Title', 'Result'], list.map((n) => [
      new Date(n.sent_at).toLocaleString(undefined, { month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit' }),
      n.kind, n.title, n.ok ? `sent (${n.detail})` : `failed: ${n.detail || 'unknown'}`,
    ]));
  } catch { /* settings tab may open before sign-in completes */ }
}

boot();
