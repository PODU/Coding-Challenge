# Kanban — Coding Challenge #146

A multi-user Kanban board web app. Users have boards, columns and cards,
with due dates, labels, search and filters. Each board has an owner and team
members. All the rules are enforced on the server.

Source: https://codingchallenges.substack.com/p/coding-challenge-146-kanban

## Build, run & test

```sh
go build -o kanban ./cmd/kanban          # kanban.exe on Windows
./kanban -addr localhost:8080 -db kanban.db
# open http://localhost:8080, create an account

go vet ./...
go test ./...                            # store rules + HTTP API (incl. the Step 5 script)
node --test webtest/filter.test.mjs      # search / filter / drop-position logic
```

Requires Go 1.24+. It uses SQLite through `modernc.org/sqlite`, which is pure
Go, so cgo isn't needed. Passwords are hashed with bcrypt from
`golang.org/x/crypto`. The browser app is plain HTML, CSS and ES modules
embedded in the binary, with no build step. Node 22+ is needed only for the
JS tests.

| Flag    | Default          | Meaning                 |
|---------|------------------|-------------------------|
| `-addr` | `localhost:8080` | Address to listen on    |
| `-db`   | `kanban.db`      | SQLite database file    |
| `-secure-cookies` | off     | Mark the session cookie `Secure` (use behind an HTTPS reverse proxy) |

## Features by step

1. **Boards and columns.** You can create, rename and delete boards. A new
   board starts with *To Do / In Progress / Done*. You can add, rename,
   reorder and delete columns. To reorder, drag a column header or use the ⋯
   menu's Move left/right.
2. **Cards.** Every card needs a title, and empty titles are refused by both
   the client and the server. Descriptions are optional. You can edit and
   delete cards. Drag and drop moves a card within a column or between
   columns. The card dialog also has a *Move to* column/position control for
   touch and keyboard users. Order is stored server-side, so it survives a
   reload. A column that still has cards can't be deleted: the server answers
   `409` and the UI tells you to move the cards first.
3. **Due dates and labels.** A card can have an optional due date. A card
   due before today, in the viewer's local time zone, gets a red edge and an
   *Overdue* badge. A card due today gets an amber badge. Labels have a name
   and a colour and belong to one board, so "Bug" can exist on two boards
   independently. A card can't get a label from another board.
4. **Search and filters.** Search is a case-insensitive substring match on
   titles and descriptions. You can filter by one or more labels and by
   overdue. All active filters must match (AND), and *Clear filters* resets
   them. Drag and drop still works while filtering, because hidden cards keep
   their place.
5. **Accounts and team boards.** You can sign up, sign in and sign out.
   Signed-out page requests redirect to `/login`, and API calls return `401`.
   The creator of a board owns it and can add or remove members by username.
   Members can create, edit, move and delete cards. Only the owner can change
   the board's name, columns, labels or team.

## Security model

- **Authorization lives in the store.** Every store operation takes the
  acting user's id and checks their role inside the same transaction as the
  write (`requireRole` in `internal/store/store.go`). No HTTP handler can skip
  it, and the UI hiding a button is only a convenience.
- **Outsiders get `404` and members get `403`.** For someone who isn't on a
  board, a missing board and a forbidden board look the same, so guessing ids
  reveals nothing. Members who try an owner-only action get `403`.
- **Sessions.** Each session is a random 256-bit token in an `HttpOnly`,
  `SameSite=Lax` cookie. It is `Secure` when served over TLS or run with
  `-secure-cookies`. Only the
  SHA-256 of the token is stored. Sessions expire after 30 days and are
  deleted on sign-out.
- **CSRF.** State-changing requests must use `Content-Type: application/json`.
  A browser can't send that cross-site without a CORS preflight, and this
  server never approves one.
- **Passwords** are hashed with bcrypt. Sign-in takes the same time whether
  or not the username exists. Sign-in and sign-up are limited to 10 requests
  per minute per IP, and the server answers `429` beyond that.
- **Content Security Policy** is `default-src 'self'`, and the UI builds every
  element through DOM APIs, never `innerHTML`, so user text is never parsed as
  HTML.

The challenge recommends a platform's built-in authentication. A plain Go
server has none, so this app uses standard, well-tested pieces: bcrypt, random
session tokens and secure cookies. It does not implement its own crypto.

## API

All bodies are JSON. Errors look like `{"error": "..."}`.

| Method & path                          | Who    | Notes |
|----------------------------------------|--------|-------|
| `POST /api/signup`, `/api/signin`      | anyone | `{username, password}`; sets the session cookie |
| `POST /api/signout`, `GET /api/me`     | user   | |
| `GET /api/boards`                      | user   | Boards you own or are a member of |
| `POST /api/boards`                     | user   | `{name}`; creates the default columns |
| `GET /api/boards/{id}`                 | member | Whole board: columns → cards, labels, members, your role |
| `PATCH /api/boards/{id}`               | owner  | `{name}` |
| `DELETE /api/boards/{id}`              | owner  | |
| `POST /api/boards/{id}/members`        | owner  | `{username}` |
| `DELETE /api/boards/{id}/members/{uid}`| owner  | |
| `POST /api/boards/{id}/columns`        | owner  | `{name}` |
| `PATCH /api/columns/{id}`              | owner  | `{name?, position?}` (zero-based) |
| `DELETE /api/columns/{id}`             | owner  | `409` if the column has cards |
| `POST /api/boards/{id}/labels`         | owner  | `{name, color: "#rrggbb"}` |
| `PATCH` / `DELETE /api/labels/{id}`    | owner  | |
| `POST /api/columns/{id}/cards`         | member | `{title, description?, due_date?, label_ids?}` |
| `PATCH /api/cards/{id}`                | member | Any of `title, description, due_date, label_ids`; `"due_date": null` clears it |
| `POST /api/cards/{id}/move`            | member | `{column_id, position}` |
| `DELETE /api/cards/{id}`               | member | |

## Layout

```
cmd/kanban/            entry point (flags, graceful shutdown, session purge)
internal/store/        SQLite schema + migrations, all data access and permission checks
internal/server/       HTTP routes, sessions, JSON handling, page redirects
internal/server/static app.js (UI), filter.js (pure logic), login page, CSS
webtest/               node:test tests for filter.js
```

## Notes and limits

- Positions are dense integers. A move renumbers the affected columns in one
  transaction. That is simple and correct at Kanban scale. Fractional sort
  keys, such as LexoRank, would make each move a single-row write, which
  would help if live multi-user updates were added.
- There are no live updates: other people's changes appear when you reload.
  When two people edit at the same time, the last write wins.
- The sign-in limit is per connection IP and kept in memory. Behind a
  reverse proxy every request shares the proxy's IP, so let the proxy do the
  limiting there.
