// Kanban SPA. Talks to /api with the session cookie; the server enforces all
// permissions, the UI just hides what you can't do.
import {
  dropIndex, emptyFilters, filtersActive, formatDue, isOverdue,
  localToday, matchesFilters, moveCardLocally, pruneLabelFilter,
} from './filter.js';

const PALETTE = [
  ['Red', '#d93f3f'], ['Orange', '#d9722b'], ['Yellow', '#b8901a'],
  ['Green', '#3a8f50'], ['Teal', '#1f8a80'], ['Blue', '#2f6fd0'],
  ['Purple', '#7d54c9'], ['Pink', '#c94a8d'], ['Grey', '#6b7280'],
];

const $ = (id) => document.getElementById(id);
const app = $('app');
let view = { kind: 'none' };

async function api(method, path, body) {
  const opts = { method, credentials: 'same-origin', headers: {} };
  if (body !== undefined) {
    opts.headers['Content-Type'] = 'application/json';
    opts.body = JSON.stringify(body);
  }
  let res;
  try {
    res = await fetch(path, opts);
  } catch {
    throw Object.assign(new Error('Could not reach the server.'), { status: 0 });
  }
  if (res.status === 401 && path !== '/api/signout') {
    location.href = '/login?next=' + encodeURIComponent(location.pathname);
    throw Object.assign(new Error('Signed out'), { status: 401 });
  }
  if (res.status === 204) return null;
  const data = await res.json().catch(() => null);
  if (!res.ok) throw Object.assign(new Error(data?.error || `Request failed (${res.status})`), { status: res.status });
  return data;
}

// h('div', {class: 'x', onclick: fn}, ...children). Strings become text nodes,
// so user input is never parsed as HTML. null/false children are skipped.
function h(tag, props, ...children) {
  const el = document.createElement(tag);
  for (const [k, v] of Object.entries(props || {})) {
    if (v == null || v === false) continue;
    if (k === 'class') el.className = v;
    else if (k.startsWith('on')) el.addEventListener(k.slice(2), v);
    else if (k === 'dataset') Object.assign(el.dataset, v);
    else if (k === 'style') for (const [p, val] of Object.entries(v)) el.style.setProperty(p, val);
    else if (k === 'value' || k === 'checked') el[k] = v;
    else el.setAttribute(k, v === true ? '' : v);
  }
  for (const c of children.flat(Infinity)) {
    if (c != null && c !== false) el.append(c instanceof Node ? c : String(c));
  }
  return el;
}

function toast(msg, kind = 'info') {
  const t = h('div', { class: `toast toast-${kind}` }, msg);
  $('toasts').append(t);
  setTimeout(() => t.classList.add('toast-out'), 3600);
  setTimeout(() => t.remove(), 4000);
}

function setCrumbs(parts) {
  $('crumbs').replaceChildren(...parts.flatMap((p, i) => i ? [h('span', { class: 'crumb-sep' }, '/'), p] : [p]));
}

const plural = (n, word) => `${n} ${word}${n === 1 ? '' : 's'}`;

// Dialogs

function openDialog(title, body, wide = false) {
  const dlg = h('dialog', { class: 'dialog' + (wide ? ' dialog-wide' : ''), 'aria-labelledby': 'dlg-title' },
    h('div', { class: 'dialog-inner' },
      h('div', { class: 'dialog-head' },
        h('h2', { id: 'dlg-title' }, title),
        h('button', { type: 'button', class: 'icon-btn', 'aria-label': 'Close', onclick: () => dlg.close() }, '×')),
      body));
  dlg.addEventListener('close', () => dlg.remove());
  dlg.addEventListener('mousedown', (e) => { if (e.target === dlg) dlg.close(); }); // backdrop click
  document.body.append(dlg);
  dlg.showModal();
  return dlg;
}

function confirmDialog(title, message, { confirmText = 'Confirm', danger = false, cancel = true } = {}) {
  return new Promise((resolve) => {
    let ok = false;
    const dlg = openDialog(title, h('div', {},
      h('p', { class: 'dialog-text' }, message),
      h('div', { class: 'dialog-foot' },
        cancel && h('button', { type: 'button', class: 'btn btn-ghost', onclick: () => dlg.close() }, 'Cancel'),
        h('button', {
          type: 'button', class: danger ? 'btn btn-danger' : 'btn btn-primary',
          onclick: () => { ok = true; dlg.close(); },
        }, confirmText))));
    dlg.addEventListener('close', () => resolve(ok));
  });
}

function promptDialog(title, label, { value = '', confirmText = 'Save', maxlength = 100 } = {}) {
  return new Promise((resolve) => {
    let result = null;
    const input = h('input', { value, maxlength, required: true });
    const err = h('p', { class: 'form-error', hidden: true });
    const form = h('form', {
      onsubmit: (e) => {
        e.preventDefault();
        if (!input.value.trim()) {
          showError(err, `${label} is required.`);
          return input.focus();
        }
        result = input.value.trim();
        dlg.close();
      },
    },
    h('label', {}, label, input),
    err,
    h('div', { class: 'dialog-foot' },
      h('button', { type: 'button', class: 'btn btn-ghost', onclick: () => dlg.close() }, 'Cancel'),
      h('button', { type: 'submit', class: 'btn btn-primary' }, confirmText)));
    const dlg = openDialog(title, form);
    input.select();
    dlg.addEventListener('close', () => resolve(result));
  });
}

function showError(el, msg) {
  el.textContent = msg;
  el.hidden = false;
}

// Close open ⋯ menus on any outside click.
document.addEventListener('click', (e) => {
  for (const d of document.querySelectorAll('details.menu[open]')) {
    if (!d.contains(e.target)) d.open = false;
  }
});

// Routing

function navigate(path) {
  history.pushState({}, '', path);
  route();
}

document.addEventListener('click', (e) => {
  const a = e.target.closest('a[data-link]');
  if (!a || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
  e.preventDefault();
  navigate(a.getAttribute('href'));
});
window.addEventListener('popstate', route);

function route() {
  const m = location.pathname.match(/^\/boards\/(\d+)$/);
  if (m) return showBoard(Number(m[1]));
  if (location.pathname !== '/') history.replaceState({}, '', '/');
  return showBoardList();
}

function showProblem(title, msg) {
  setCrumbs([]);
  app.replaceChildren(h('section', { class: 'page problem' },
    h('h1', {}, title),
    h('p', {}, msg),
    h('a', { class: 'btn btn-primary', href: '/', 'data-link': true }, 'Back to your boards')));
}

// Board list

async function showBoardList() {
  view = { kind: 'list' };
  document.title = 'Boards · Kanban';
  setCrumbs([]);
  app.replaceChildren(h('p', { class: 'loading' }, 'Loading…'));
  let boards;
  try {
    boards = await api('GET', '/api/boards');
  } catch (e) {
    return showProblem('Something went wrong', e.message);
  }
  if (view.kind !== 'list') return;

  const input = h('input', { placeholder: 'New board name', maxlength: 100, 'aria-label': 'New board name' });
  const form = h('form', {
    class: 'inline-form',
    onsubmit: async (e) => {
      e.preventDefault();
      const name = input.value.trim();
      if (!name) return toast('Give the board a name first.', 'error');
      try {
        const b = await api('POST', '/api/boards', { name });
        navigate(`/boards/${b.id}`);
      } catch (err) {
        toast(err.message, 'error');
      }
    },
  }, input, h('button', { class: 'btn btn-primary', type: 'submit' }, 'Create board'));

  app.replaceChildren(h('section', { class: 'page' },
    h('div', { class: 'page-head' }, h('h1', {}, 'Your boards'), form),
    boardGrid(boards.filter((b) => b.role === 'owner'), 'No boards yet. Name one above to get started.'),
    h('h2', { class: 'section-title' }, 'Shared with you'),
    boardGrid(boards.filter((b) => b.role !== 'owner'), 'Nobody has added you to a board yet.')));
}

function boardGrid(boards, emptyMsg) {
  if (!boards.length) return h('p', { class: 'empty' }, emptyMsg);
  return h('ul', { class: 'board-grid' }, boards.map((b) => h('li', {},
    h('a', { class: 'board-tile', href: `/boards/${b.id}`, 'data-link': true },
      h('span', { class: 'board-tile-name' }, b.name),
      h('span', { class: 'board-tile-meta' }, b.role === 'owner' ? 'You own this board' : `Owned by ${b.owner.username}`)))));
}

// Board

async function showBoard(id) {
  // Keep filters when re-showing the same board.
  const filters = view.kind === 'board' && view.id === id ? view.filters : emptyFilters();
  view = { kind: 'board', id, board: null, filters, addingTo: null };
  app.replaceChildren(h('p', { class: 'loading' }, 'Loading…'));
  try {
    view.board = await api('GET', `/api/boards/${id}`);
  } catch (e) {
    if (e.status !== 404) return showProblem('Something went wrong', e.message);
    document.title = 'Not found · Kanban';
    return showProblem('Board not found', 'This board does not exist, or you are not a member of it.');
  }
  if (view.kind === 'board' && view.id === id) renderBoard();
}

async function refreshBoard() {
  if (view.kind !== 'board') return;
  const id = view.id;
  try {
    const board = await api('GET', `/api/boards/${id}`);
    if (view.kind !== 'board' || view.id !== id) return;
    view.board = board;
    view.filters = pruneLabelFilter(view.filters, board.labels);
    renderBoard();
  } catch (e) {
    if (e.status === 404) return showBoard(id);
    toast(e.message, 'error');
  }
}

// change runs an API call, toasts any error, and reloads the board either way.
async function change(fn, okMsg) {
  try {
    await fn();
    if (okMsg) toast(okMsg, 'ok');
  } catch (e) {
    toast(e.message, 'error');
  }
  await refreshBoard();
}

const isOwner = () => view.board?.role === 'owner';

function renderBoard() {
  const b = view.board;
  const owner = isOwner();
  const scrollLeft = $('columns')?.scrollLeft || 0;
  view.addingTo = null; // a full redraw closes any open add-card form
  document.title = `${b.name} · Kanban`;
  setCrumbs([h('a', { href: '/', 'data-link': true }, 'Boards'), h('span', { class: 'crumb-current' }, b.name)]);

  const head = h('div', { class: 'board-head' },
    h('h1', { class: 'board-title' }, b.name),
    h('span', { class: `role-badge role-${b.role}` }, owner ? 'Owner' : `Member · owned by ${b.owner.username}`),
    h('div', { class: 'board-actions' },
      h('button', { type: 'button', class: 'btn', onclick: openTeamDialog }, `Team (${b.members.length + 1})`),
      owner && h('button', { type: 'button', class: 'btn', onclick: openLabelsDialog }, 'Labels'),
      owner && h('button', { type: 'button', class: 'btn', onclick: renameBoard }, 'Rename'),
      owner && h('button', { type: 'button', class: 'btn btn-danger-ghost', onclick: deleteBoard }, 'Delete')));

  const columns = h('div', { class: 'columns', id: 'columns' });
  wireColumnDrop(columns);
  app.replaceChildren(h('section', { class: 'board-page' }, head, renderToolbar(), columns));
  renderColumns();
  columns.scrollLeft = scrollLeft;
}

// The toolbar is built once per renderBoard; typing only redraws the columns
// so the search box keeps focus.
function renderToolbar() {
  const f = view.filters;
  const search = h('input', {
    type: 'search', class: 'search', value: f.query,
    placeholder: 'Search titles and descriptions', 'aria-label': 'Search cards',
    oninput: (e) => { view.filters.query = e.target.value; renderColumns(); },
  });

  const chip = (text, pressed, onToggle, cls = '', color) => h('button', {
    type: 'button', class: `chip ${cls}`, 'aria-pressed': String(pressed),
    onclick: (e) => {
      const on = e.currentTarget.getAttribute('aria-pressed') !== 'true';
      e.currentTarget.setAttribute('aria-pressed', String(on));
      onToggle(on);
      renderColumns();
    },
  }, color && h('span', { class: 'swatch', style: { '--label': color } }), text);

  const labelChips = view.board.labels.map((l) => chip(l.name, f.labelIds.includes(l.id), (on) => {
    const rest = view.filters.labelIds.filter((id) => id !== l.id);
    view.filters.labelIds = on ? [...rest, l.id] : rest;
  }, '', l.color));

  const toolbar = h('div', { class: 'toolbar', role: 'search' },
    search,
    h('div', { class: 'filter-chips', role: 'group', 'aria-label': 'Filters (all must match)' },
      labelChips,
      chip('Overdue', f.overdueOnly, (on) => (view.filters.overdueOnly = on), 'chip-overdue')),
    h('span', { class: 'filter-summary', id: 'filter-summary' }),
    h('button', {
      type: 'button', class: 'btn btn-ghost btn-sm', id: 'clear-filters',
      onclick: () => {
        view.filters = emptyFilters();
        search.value = '';
        toolbar.querySelectorAll('.chip').forEach((c) => c.setAttribute('aria-pressed', 'false'));
        renderColumns();
      },
    }, 'Clear filters'));
  return toolbar;
}

function renderColumns() {
  const el = $('columns');
  if (!el) return;
  const today = localToday();
  const labels = new Map(view.board.labels.map((l) => [l.id, l]));
  const active = filtersActive(view.filters);
  let shown = 0, total = 0;

  const cols = view.board.columns.map((col, i) => {
    const visible = col.cards.filter((c) => matchesFilters(c, view.filters, today));
    shown += visible.length;
    total += col.cards.length;
    return renderColumn(col, i, visible, today, labels, active);
  });
  el.replaceChildren(...cols, ...(isOwner() ? [addColumnTile()] : []));

  $('filter-summary').textContent = active ? `Showing ${shown} of ${total} cards` : '';
  $('clear-filters').hidden = !active;
}

function renderColumn(col, index, visible, today, labels, active) {
  const owner = isOwner();
  const head = h('div', { class: 'column-head', draggable: owner && 'true', title: owner && 'Drag to reorder columns' },
    h('h2', { class: 'column-name' }, col.name),
    h('span', { class: 'count' }, active ? `${visible.length}/${col.cards.length}` : col.cards.length),
    owner && columnMenu(col, index));
  if (owner) {
    head.addEventListener('dragstart', (e) => {
      if (e.target === head) startDrag(e, 'column', col.id, head.parentElement);
    });
    head.addEventListener('dragend', endDrag);
  }

  const list = h('ol', { class: 'card-list', 'aria-label': `${col.name} cards` },
    visible.map((c) => renderCard(c, today, labels)),
    active && !visible.length && col.cards.length > 0 && h('li', { class: 'list-note' }, 'No matching cards'));

  const section = h('section', { class: 'column', dataset: { columnId: col.id }, 'aria-label': col.name },
    head, list, addCardForm(col));
  wireCardDrop(section, list, col);
  return section;
}

function columnMenu(col, index) {
  const item = (text, fn, { disabled, danger } = {}) => h('button', {
    type: 'button', class: 'menu-item' + (danger ? ' menu-danger' : ''), disabled,
    onclick: (e) => { e.currentTarget.closest('details').open = false; fn(); },
  }, text);
  return h('details', { class: 'menu' },
    h('summary', { class: 'icon-btn', 'aria-label': `Actions for ${col.name}`, title: 'Column actions' }, '⋯'),
    h('div', { class: 'menu-pop' },
      item('Rename', () => renameColumn(col)),
      item('Move left', () => moveColumn(col, index - 1), { disabled: index === 0 }),
      item('Move right', () => moveColumn(col, index + 1), { disabled: index === view.board.columns.length - 1 }),
      item('Delete', () => deleteColumn(col), { danger: true })));
}

function dueBadge(due, today) {
  if (!due) return null;
  if (due < today) return h('span', { class: 'due due-overdue' }, `Overdue · ${formatDue(due, today)}`);
  if (due === today) return h('span', { class: 'due due-today' }, 'Due today');
  return h('span', { class: 'due' }, `Due ${formatDue(due, today)}`);
}

function renderCard(card, today, labels) {
  const overdue = isOverdue(card, today);
  const cardLabels = card.label_ids.map((id) => labels.get(id)).filter(Boolean);
  const due = dueBadge(card.due_date, today);
  // An li rather than a button: Firefox won't start a drag on a <button>.
  const li = h('li', {
    class: 'card' + (overdue ? ' is-overdue' : ''), draggable: 'true', tabindex: '0', role: 'button',
    'aria-label': `${card.title}${overdue ? ' (overdue)' : ''}. Open to edit or move.`,
    dataset: { cardId: card.id },
    onclick: () => openCardDialog(card.id),
    onkeydown: (e) => {
      if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); openCardDialog(card.id); }
    },
  },
  cardLabels.length > 0 && h('span', { class: 'card-labels' }, cardLabels.map(labelPill)),
  h('span', { class: 'card-title' }, card.title),
  (due || card.description) && h('span', { class: 'card-meta' },
    due,
    card.description && h('span', { class: 'has-desc', title: 'Has a description' }, '¶')));
  li.addEventListener('dragstart', (e) => startDrag(e, 'card', card.id, li));
  li.addEventListener('dragend', endDrag);
  return li;
}

const labelPill = (l) => h('span', { class: 'label-pill', style: { '--label': l.color } }, l.name);

function addCardForm(col) {
  const wrap = h('div', { class: 'add-card' });
  const openBtn = h('button', { type: 'button', class: 'btn-add', onclick: () => open() }, '+ Add a card');

  const close = () => {
    view.addingTo = null;
    wrap.replaceChildren(openBtn);
  };

  // The form stays open after adding (renderColumns rebuilds it via
  // view.addingTo), so you can type several cards in a row.
  function open() {
    view.addingTo = col.id;
    const ta = h('textarea', { rows: '2', placeholder: 'Card title', 'aria-label': `New card title in ${col.name}`, maxlength: 200 });
    const err = h('p', { class: 'form-error', role: 'alert', hidden: true });
    const form = h('form', {
      onsubmit: async (e) => {
        e.preventDefault();
        const title = ta.value.trim();
        if (!title) {
          showError(err, 'A card needs a title.');
          return ta.focus();
        }
        try {
          const card = await api('POST', `/api/columns/${col.id}/cards`, { title });
          col.cards.push(card);
          if (!matchesFilters(card, view.filters, localToday())) toast('Card added, but hidden by the current filters.');
          renderColumns();
        } catch (ex) {
          showError(err, ex.message);
        }
      },
    },
    ta, err,
    h('div', { class: 'row' },
      h('button', { type: 'submit', class: 'btn btn-primary btn-sm' }, 'Add card'),
      h('button', { type: 'button', class: 'btn btn-ghost btn-sm', onclick: close }, 'Cancel')));
    ta.addEventListener('keydown', (e) => {
      if (e.key === 'Enter' && !e.shiftKey) { e.preventDefault(); form.requestSubmit(); }
      if (e.key === 'Escape') close();
    });
    wrap.replaceChildren(form);
    requestAnimationFrame(() => ta.focus());
  }

  if (view.addingTo === col.id) open();
  else wrap.append(openBtn);
  return wrap;
}

function addColumnTile() {
  return h('div', { class: 'column column-new' },
    h('button', {
      type: 'button', class: 'btn-add',
      onclick: async () => {
        const name = await promptDialog('Add column', 'Column name', { confirmText: 'Add column', maxlength: 60 });
        if (name) await change(() => api('POST', `/api/boards/${view.board.id}/columns`, { name }));
      },
    }, '+ Add column'));
}

async function renameBoard() {
  const name = await promptDialog('Rename board', 'Board name', { value: view.board.name });
  if (name && name !== view.board.name) await change(() => api('PATCH', `/api/boards/${view.board.id}`, { name }));
}

async function deleteBoard() {
  const b = view.board;
  const cards = b.columns.reduce((n, c) => n + c.cards.length, 0);
  const ok = await confirmDialog('Delete board?',
    `“${b.name}” and its ${plural(cards, 'card')} will be deleted for everyone. This cannot be undone.`,
    { confirmText: 'Delete board', danger: true });
  if (!ok) return;
  try {
    await api('DELETE', `/api/boards/${b.id}`);
    toast(`Deleted “${b.name}”.`, 'ok');
    navigate('/');
  } catch (e) {
    toast(e.message, 'error');
  }
}

async function renameColumn(col) {
  const name = await promptDialog('Rename column', 'Column name', { value: col.name, maxlength: 60 });
  if (name && name !== col.name) await change(() => api('PATCH', `/api/columns/${col.id}`, { name }));
}

const moveColumn = (col, position) => change(() => api('PATCH', `/api/columns/${col.id}`, { position }));

async function deleteColumn(col) {
  const n = col.cards.length;
  if (n > 0) {
    // The server refuses this too; checking here just saves a round trip.
    await confirmDialog('Column isn’t empty',
      `“${col.name}” still has ${plural(n, 'card')}. Move or delete ${n === 1 ? 'it' : 'them'} first, then delete the column.`,
      { confirmText: 'OK', cancel: false });
    return;
  }
  const ok = await confirmDialog('Delete column?', `Delete the empty column “${col.name}”?`,
    { confirmText: 'Delete column', danger: true });
  if (ok) await change(() => api('DELETE', `/api/columns/${col.id}`));
}

// Drag and drop. A dashed placeholder shows where the drop will land; on drop
// we read the item after the placeholder and turn that into an index.

let drag = null;
let placeholder = null;

function startDrag(e, kind, id, el) {
  drag = { kind, id, el, height: el.getBoundingClientRect().height };
  e.dataTransfer.effectAllowed = 'move';
  e.dataTransfer.setData('text/plain', `${kind}:${id}`);
  requestAnimationFrame(() => el.classList.add('dragging'));
}

function endDrag() {
  drag?.el.classList.remove('dragging');
  placeholder?.remove();
  placeholder = drag = null;
}

function getPlaceholder(kind) {
  if (placeholder?.dataset.kind !== kind) {
    placeholder?.remove();
    placeholder = h(kind === 'card' ? 'li' : 'div', { class: `drop-placeholder drop-${kind}`, dataset: { kind } });
  }
  placeholder.style.setProperty('--ph-height', `${drag.height}px`);
  return placeholder;
}

// First element whose midpoint is past the pointer.
function elementAfter(els, pos, axis) {
  return els.find((el) => {
    const r = el.getBoundingClientRect();
    return axis === 'y' ? pos < r.top + r.height / 2 : pos < r.left + r.width / 2;
  });
}

// Id of the first real item after the placeholder, skipping the dragged one.
function idAfterPlaceholder(key) {
  let next = placeholder.nextElementSibling;
  while (next && (!next.dataset[key] || Number(next.dataset[key]) === drag.id)) next = next.nextElementSibling;
  return next ? Number(next.dataset[key]) : null;
}

function wireCardDrop(section, list, col) {
  section.addEventListener('dragover', (e) => {
    if (drag?.kind !== 'card') return;
    e.preventDefault();
    const after = elementAfter([...list.querySelectorAll('.card:not(.dragging)')], e.clientY, 'y');
    list.insertBefore(getPlaceholder('card'), after || null);
  });
  section.addEventListener('drop', async (e) => {
    if (drag?.kind !== 'card' || !placeholder) return;
    e.preventDefault();
    const cardId = drag.id;
    const index = dropIndex(col.cards.map((c) => c.id), cardId, idAfterPlaceholder('cardId'));
    endDrag();

    const from = view.board.columns.find((c) => c.cards.some((x) => x.id === cardId));
    if (from.id === col.id && from.cards.findIndex((c) => c.id === cardId) === index) return;
    moveCardLocally(view.board, cardId, col.id, index);
    renderColumns();
    try {
      await api('POST', `/api/cards/${cardId}/move`, { column_id: col.id, position: index });
    } catch (ex) {
      toast(ex.message, 'error');
      await refreshBoard();
    }
  });
}

function wireColumnDrop(container) {
  container.addEventListener('dragover', (e) => {
    if (drag?.kind !== 'column') return;
    e.preventDefault();
    const cols = [...container.querySelectorAll('.column:not(.dragging):not(.column-new)')];
    const after = elementAfter(cols, e.clientX, 'x') || container.querySelector('.column-new');
    container.insertBefore(getPlaceholder('column'), after);
  });
  container.addEventListener('drop', async (e) => {
    if (drag?.kind !== 'column' || !placeholder) return;
    e.preventDefault();
    const colId = drag.id;
    const cols = view.board.columns;
    const index = dropIndex(cols.map((c) => c.id), colId, idAfterPlaceholder('columnId'));
    endDrag();

    const from = cols.findIndex((c) => c.id === colId);
    if (from === index) return;
    cols.splice(index, 0, ...cols.splice(from, 1));
    renderColumns();
    try {
      await api('PATCH', `/api/columns/${colId}`, { position: index });
    } catch (ex) {
      toast(ex.message, 'error');
      await refreshBoard();
    }
  });
}

// Card dialog: edit fields, labels, and a column/position picker that doubles
// as the touch-friendly way to move cards.

function openCardDialog(cardId) {
  const b = view.board;
  const fromCol = b.columns.find((c) => c.cards.some((x) => x.id === cardId));
  const card = fromCol.cards.find((x) => x.id === cardId);
  const fromIndex = fromCol.cards.indexOf(card);

  const title = h('input', { value: card.title, maxlength: 200, required: true });
  const description = h('textarea', { rows: '5', maxlength: 10000, placeholder: 'Add more detail…' }, card.description);
  const due = h('input', { type: 'date', value: card.due_date || '' });
  const dueNote = h('span', { class: 'due-note' });
  const updateDueNote = () => {
    const today = localToday();
    const late = due.value && due.value < today;
    dueNote.textContent = late ? 'Overdue' : due.value === today ? 'Due today' : '';
    dueNote.className = 'due-note' + (late ? ' due-overdue' : '');
  };
  due.addEventListener('input', updateDueNote);
  updateDueNote();

  const labelBoxes = b.labels.map((l) => h('label', { class: 'label-check' },
    h('input', { type: 'checkbox', value: l.id, checked: card.label_ids.includes(l.id) }),
    labelPill(l)));

  const columnSelect = h('select', { 'aria-label': 'Column' },
    b.columns.map((c) => h('option', { value: c.id, selected: c.id === fromCol.id }, c.name)));
  const positionSelect = h('select', { 'aria-label': 'Position in column' });
  const fillPositions = () => {
    const target = b.columns.find((c) => c.id === Number(columnSelect.value));
    const same = target.id === fromCol.id;
    const n = target.cards.length + (same ? 0 : 1);
    const selected = same ? fromIndex : n - 1;
    positionSelect.replaceChildren(...Array.from({ length: n }, (_, i) =>
      h('option', { value: i, selected: i === selected },
        i === 0 ? '1 (top)' : i === n - 1 ? `${i + 1} (bottom)` : i + 1)));
  };
  columnSelect.addEventListener('change', fillPositions);
  fillPositions();

  const err = h('p', { class: 'form-error', role: 'alert', hidden: true });

  async function save(e) {
    e.preventDefault();
    if (!title.value.trim()) {
      showError(err, 'A card needs a title.');
      return title.focus();
    }
    const toCol = Number(columnSelect.value);
    const toIndex = Number(positionSelect.value);
    try {
      await api('PATCH', `/api/cards/${cardId}`, {
        title: title.value,
        description: description.value,
        due_date: due.value || null,
        label_ids: labelBoxes.map((l) => l.querySelector('input')).filter((i) => i.checked).map((i) => Number(i.value)),
      });
      if (toCol !== fromCol.id || toIndex !== fromIndex) {
        await api('POST', `/api/cards/${cardId}/move`, { column_id: toCol, position: toIndex });
      }
      dlg.close();
      await refreshBoard();
    } catch (ex) {
      showError(err, ex.message);
    }
  }

  async function remove() {
    const ok = await confirmDialog('Delete card?', `Delete “${card.title}”? This cannot be undone.`,
      { confirmText: 'Delete card', danger: true });
    if (!ok) return;
    dlg.close();
    await change(() => api('DELETE', `/api/cards/${cardId}`));
  }

  const noLabels = isOwner() ? 'No labels yet. Create some with the Labels button.' : 'This board has no labels yet.';
  const form = h('form', { class: 'card-form', onsubmit: save },
    h('label', {}, 'Title', title),
    h('label', {}, 'Description', description),
    h('div', { class: 'field' },
      h('span', { class: 'field-label' }, 'Due date'),
      h('div', { class: 'row' },
        due,
        h('button', { type: 'button', class: 'btn btn-ghost btn-sm', onclick: () => { due.value = ''; updateDueNote(); } }, 'Clear'),
        dueNote)),
    h('fieldset', { class: 'field' },
      h('legend', { class: 'field-label' }, 'Labels'),
      labelBoxes.length ? h('div', { class: 'label-checks' }, labelBoxes) : h('p', { class: 'hint' }, noLabels)),
    h('fieldset', { class: 'field' },
      h('legend', { class: 'field-label' }, 'Move to'),
      h('div', { class: 'row' }, columnSelect, positionSelect)),
    err,
    h('div', { class: 'dialog-foot' },
      h('button', { type: 'button', class: 'btn btn-danger-ghost foot-left', onclick: remove }, 'Delete'),
      h('button', { type: 'button', class: 'btn btn-ghost', onclick: () => dlg.close() }, 'Cancel'),
      h('button', { type: 'submit', class: 'btn btn-primary' }, 'Save')));
  const dlg = openDialog('Edit card', form, true);
  title.focus();
}

// Team dialog. Everyone can see the team; only the owner can change it.

function openTeamDialog() {
  const body = h('div', { class: 'members' });
  openDialog('Team', body);

  function draw() {
    const b = view.board;
    const owner = isOwner();
    const row = (u, tag, removable) => h('li', { class: 'member' },
      h('span', { class: 'avatar' }, u.username[0].toUpperCase()),
      h('span', { class: 'member-name' }, u.username),
      h('span', { class: 'member-tag' }, tag),
      removable && h('button', {
        type: 'button', class: 'btn btn-ghost btn-sm',
        onclick: async () => {
          await change(() => api('DELETE', `/api/boards/${b.id}/members/${u.id}`), `Removed ${u.username}.`);
          draw();
        },
      }, 'Remove'));

    const input = h('input', { placeholder: 'Username', 'aria-label': 'Username to add', autocomplete: 'off', maxlength: 32 });
    const err = h('p', { class: 'form-error', role: 'alert', hidden: true });
    const addForm = owner && h('form', {
      class: 'inline-form',
      onsubmit: async (e) => {
        e.preventDefault();
        const username = input.value.trim();
        if (!username) return input.focus();
        try {
          const u = await api('POST', `/api/boards/${b.id}/members`, { username });
          toast(`Added ${u.username} to the team.`, 'ok');
          await refreshBoard();
          draw();
        } catch (ex) {
          showError(err, ex.message);
        }
      },
    }, input, h('button', { type: 'submit', class: 'btn btn-primary' }, 'Add member'));

    body.replaceChildren(
      h('p', { class: 'hint' }, 'Members can add, edit and move cards. Only ',
        owner ? 'you' : 'the owner', ' can change the board, its columns, labels and team.'),
      h('ul', { class: 'member-list' }, row(b.owner, 'Owner', false), b.members.map((m) => row(m, 'Member', owner))),
      ...(addForm ? [addForm] : []),
      err);
    if (owner) input.focus();
  }
  draw();
}

// Labels dialog (owner only).

function swatchPicker(name, selected) {
  const options = !selected || PALETTE.some(([, hex]) => hex === selected) ? PALETTE : [...PALETTE, ['Custom', selected]];
  return h('div', { class: 'swatches', role: 'radiogroup', 'aria-label': 'Colour' },
    options.map(([label, hex], i) => h('label', { class: 'swatch-opt', title: label },
      h('input', { type: 'radio', name, value: hex, checked: selected ? hex === selected : i === 0, 'aria-label': label }),
      h('span', { class: 'swatch', style: { '--label': hex } }))));
}

function openLabelsDialog() {
  const body = h('div', { class: 'labels-editor' });
  openDialog('Labels', body, true);
  let seq = 0; // radio groups need unique names across redraws

  function labelRow(l) {
    const name = h('input', { value: l.name, maxlength: 40, 'aria-label': 'Label name' });
    const picker = swatchPicker(`lbl-${l.id}-${seq++}`, l.color);
    const save = async () => {
      const color = picker.querySelector('input:checked').value;
      await change(() => api('PATCH', `/api/labels/${l.id}`, { name: name.value, color }), 'Label saved.');
      draw();
    };
    const remove = async () => {
      const ok = await confirmDialog('Delete label?', `Remove “${l.name}” from this board and every card that has it?`,
        { confirmText: 'Delete label', danger: true });
      if (!ok) return;
      await change(() => api('DELETE', `/api/labels/${l.id}`));
      draw();
    };
    return h('li', { class: 'label-row' },
      labelPill(l), name, picker,
      h('button', { type: 'button', class: 'btn btn-sm', onclick: save }, 'Save'),
      h('button', { type: 'button', class: 'btn btn-danger-ghost btn-sm', onclick: remove }, 'Delete'));
  }

  function draw() {
    const b = view.board;
    const newName = h('input', { placeholder: 'New label name', maxlength: 40, 'aria-label': 'New label name' });
    const newPicker = swatchPicker(`new-${seq++}`, null);
    const err = h('p', { class: 'form-error', role: 'alert', hidden: true });
    const create = h('form', {
      class: 'label-new',
      onsubmit: async (e) => {
        e.preventDefault();
        if (!newName.value.trim()) {
          showError(err, 'Give the label a name.');
          return newName.focus();
        }
        try {
          const color = newPicker.querySelector('input:checked').value;
          await api('POST', `/api/boards/${b.id}/labels`, { name: newName.value, color });
          await refreshBoard();
          draw();
        } catch (ex) {
          showError(err, ex.message);
        }
      },
    },
    h('div', { class: 'row' }, newName, h('button', { type: 'submit', class: 'btn btn-primary' }, 'Add label')),
    newPicker, err);

    body.replaceChildren(
      h('p', { class: 'hint' }, 'Labels belong to this board only.'),
      b.labels.length ? h('ul', { class: 'label-rows' }, b.labels.map(labelRow)) : h('p', { class: 'empty' }, 'No labels yet.'),
      h('h3', { class: 'subhead' }, 'New label'),
      create);
    newName.focus();
  }
  draw();
}

$('signout').addEventListener('click', async () => {
  try {
    await api('POST', '/api/signout', {});
  } finally {
    location.href = '/login';
  }
});

api('GET', '/api/me').then((me) => {
  $('whoami').textContent = me.username;
  route();
}, () => {});
