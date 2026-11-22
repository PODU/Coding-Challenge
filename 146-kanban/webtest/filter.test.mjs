// Run with: node --test webtest/filter.test.mjs
import { test } from 'node:test';
import assert from 'node:assert/strict';
import {
  dropIndex,
  emptyFilters,
  filtersActive,
  formatDue,
  isOverdue,
  localToday,
  matchesFilters,
  moveCardLocally,
  pruneLabelFilter,
} from '../internal/server/static/filter.js';

const today = '2026-11-22';
const card = (over) => ({ id: 1, title: '', description: '', due_date: null, label_ids: [], ...over });

test('localToday uses local calendar date', () => {
  assert.equal(localToday(new Date(2026, 0, 5, 23, 59)), '2026-01-05');
});

test('overdue means before today, not on it', () => {
  assert.equal(isOverdue(card({ due_date: '2026-11-21' }), today), true);
  assert.equal(isOverdue(card({ due_date: '2026-11-22' }), today), false);
  assert.equal(isOverdue(card({ due_date: '2026-11-29' }), today), false);
  assert.equal(isOverdue(card({}), today), false);
});

test('search ignores case and covers descriptions', () => {
  const c = card({ title: 'Set up hosting', description: 'Pick a CDN provider' });
  assert.ok(matchesFilters(c, { ...emptyFilters(), query: 'HOSTING' }, today));
  assert.ok(matchesFilters(c, { ...emptyFilters(), query: 'cdn' }, today));
  assert.ok(!matchesFilters(c, { ...emptyFilters(), query: 'copy' }, today));
  assert.ok(matchesFilters(c, { ...emptyFilters(), query: '   ' }, today));
});

test('filters combine with AND', () => {
  const content = 2, bug = 1;
  const cards = [
    card({ id: 1, label_ids: [content], due_date: '2026-11-01' }),
    card({ id: 2, label_ids: [content], due_date: '2026-12-01' }),
    card({ id: 3, label_ids: [], due_date: '2026-11-01' }),
  ];
  const pick = (f) => cards.filter((c) => matchesFilters(c, { ...emptyFilters(), ...f }, today)).map((c) => c.id);
  assert.deepEqual(pick({ labelIds: [content], overdueOnly: true }), [1]);
  assert.deepEqual(pick({ labelIds: [content] }), [1, 2]);
  assert.deepEqual(pick({ overdueOnly: true }), [1, 3]);
  assert.deepEqual(pick({ labelIds: [bug] }), []);
  assert.deepEqual(pick({ labelIds: [bug, content] }), []);
  assert.deepEqual(pick({}), [1, 2, 3]);
});

test('filtersActive and pruneLabelFilter', () => {
  assert.equal(filtersActive(emptyFilters()), false);
  assert.equal(filtersActive({ ...emptyFilters(), overdueOnly: true }), true);
  const f = pruneLabelFilter({ ...emptyFilters(), labelIds: [1, 9] }, [{ id: 1 }]);
  assert.deepEqual(f.labelIds, [1]);
});

test('dropIndex ignores the dragged card and counts hidden ones', () => {
  assert.equal(dropIndex([10, 11, 12], 12, 10), 0); // to the top
  assert.equal(dropIndex([10, 11, 12], 10, null), 2); // to the end
  assert.equal(dropIndex([10, 11, 12], 10, 12), 1);
  assert.equal(dropIndex([], 5, null), 0); // into an empty column
  assert.equal(dropIndex([10, 11], 5, 11), 1); // from another column
});

test('moveCardLocally mirrors server ordering', () => {
  const board = {
    columns: [
      { id: 1, cards: [card({ id: 10 }), card({ id: 11 }), card({ id: 12 })] },
      { id: 2, cards: [] },
    ],
  };
  moveCardLocally(board, 12, 1, 0);
  assert.deepEqual(board.columns[0].cards.map((c) => c.id), [12, 10, 11]);
  moveCardLocally(board, 10, 2, 0);
  assert.deepEqual(board.columns[0].cards.map((c) => c.id), [12, 11]);
  assert.deepEqual(board.columns[1].cards.map((c) => c.id), [10]);
  assert.equal(board.columns[1].cards[0].column_id, 2);
});

test('formatDue', () => {
  assert.equal(formatDue('2026-11-21', today), '21 Nov');
  assert.equal(formatDue('2027-01-03', today), '3 Jan 2027');
});
