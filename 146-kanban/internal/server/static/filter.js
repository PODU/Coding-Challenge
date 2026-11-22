// Pure helpers for search, filters, due dates and drop positions. Kept free
// of the DOM so they can be tested with `node --test`.

/** Today's date in the viewer's time zone as YYYY-MM-DD. */
export function localToday(now = new Date()) {
  const pad = (n) => String(n).padStart(2, '0');
  return `${now.getFullYear()}-${pad(now.getMonth() + 1)}-${pad(now.getDate())}`;
}

/** A card is overdue once its due date is before today. Due today is not late. */
export function isOverdue(card, today) {
  return card.due_date != null && card.due_date < today;
}

export function emptyFilters() {
  return { query: '', labelIds: [], overdueOnly: false };
}

export function filtersActive(f) {
  return f.query.trim() !== '' || f.labelIds.length > 0 || f.overdueOnly;
}

/**
 * Every active filter must match (AND). The search is a case-insensitive
 * substring match on the title or description.
 */
export function matchesFilters(card, f, today) {
  const q = f.query.trim().toLocaleLowerCase();
  if (q !== '') {
    const hay = `${card.title}\n${card.description ?? ''}`.toLocaleLowerCase();
    if (!hay.includes(q)) return false;
  }
  for (const id of f.labelIds) {
    if (!card.label_ids.includes(id)) return false;
  }
  if (f.overdueOnly && !isOverdue(card, today)) return false;
  return true;
}

/** Drops filter labels that no longer exist on the board. */
export function pruneLabelFilter(f, labels) {
  const ids = new Set(labels.map((l) => l.id));
  return { ...f, labelIds: f.labelIds.filter((id) => ids.has(id)) };
}

/**
 * Converts "drop the dragged item just before beforeId" (null = at the end)
 * into the zero-based index the server expects: a position in the list with
 * the dragged item removed. Items hidden by a filter still count, so a drop
 * between two visible cards lands between them on the real board too.
 */
export function dropIndex(ids, draggedId, beforeId) {
  const rest = ids.filter((id) => id !== draggedId);
  if (beforeId == null) return rest.length;
  const i = rest.indexOf(beforeId);
  return i === -1 ? rest.length : i;
}

/** Moves a card within a board snapshot, mirroring the server's MoveCard. */
export function moveCardLocally(board, cardId, toColumnId, index) {
  let card = null;
  for (const col of board.columns) {
    const i = col.cards.findIndex((c) => c.id === cardId);
    if (i !== -1) [card] = col.cards.splice(i, 1);
  }
  const target = board.columns.find((c) => c.id === toColumnId);
  if (!card || !target) return false;
  card.column_id = toColumnId;
  target.cards.splice(Math.max(0, Math.min(index, target.cards.length)), 0, card);
  return true;
}

/** Short human date: "21 Nov", plus the year when it isn't this year's. */
export function formatDue(due, today) {
  const [y, m, d] = due.split('-').map(Number);
  const months = ['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', 'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec'];
  const sameYear = today.slice(0, 4) === String(y);
  return `${d} ${months[m - 1]}${sameYear ? '' : ` ${y}`}`;
}
