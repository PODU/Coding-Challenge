package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"kanban/internal/store"
)

func newTestServer(t *testing.T) *httptest.Server {
	return newTestServerWith(t, Options{})
}

func newTestServerWith(t *testing.T, opts Options) *httptest.Server {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "api.db"))
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(New(st, opts))
	t.Cleanup(func() {
		ts.Close()
		st.Close()
	})
	return ts
}

// client is one browser: its own cookie jar, no automatic redirects.
type client struct {
	t    *testing.T
	base string
	http *http.Client
}

func newClient(t *testing.T, ts *httptest.Server) *client {
	jar, _ := cookiejar.New(nil)
	return &client{t: t, base: ts.URL, http: &http.Client{
		Jar:           jar,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

// do sends a JSON request and decodes a JSON response into out (if non-nil).
func (c *client) do(method, path string, body any, out any) int {
	c.t.Helper()
	var r io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		r = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, c.base+path, r)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := c.http.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer res.Body.Close()
	if out != nil && res.StatusCode < 300 {
		if err := json.NewDecoder(res.Body).Decode(out); err != nil {
			c.t.Fatalf("%s %s: decode: %v", method, path, err)
		}
	}
	return res.StatusCode
}

func (c *client) expect(want int, method, path string, body any, out any) {
	c.t.Helper()
	if got := c.do(method, path, body, out); got != want {
		c.t.Fatalf("%s %s = %d, want %d", method, path, got, want)
	}
}

func signUp(t *testing.T, ts *httptest.Server, name string) *client {
	c := newClient(t, ts)
	c.expect(200, "POST", "/api/signup", map[string]string{"username": name, "password": "password123"}, nil)
	return c
}

type boardJSON struct {
	ID      int64  `json:"id"`
	Name    string `json:"name"`
	Role    string `json:"role"`
	Columns []struct {
		ID    int64  `json:"id"`
		Name  string `json:"name"`
		Cards []struct {
			ID          int64   `json:"id"`
			Title       string  `json:"title"`
			Description string  `json:"description"`
			DueDate     *string `json:"due_date"`
			LabelIDs    []int64 `json:"label_ids"`
		} `json:"cards"`
	} `json:"columns"`
	Labels []struct {
		ID   int64  `json:"id"`
		Name string `json:"name"`
	} `json:"labels"`
	Members []store.User `json:"members"`
}

func (c *client) board(id int64) boardJSON {
	c.t.Helper()
	var b boardJSON
	c.expect(200, "GET", fmt.Sprintf("/api/boards/%d", id), nil, &b)
	return b
}

func TestSignedOutSeesNothing(t *testing.T) {
	ts := newTestServer(t)
	anon := newClient(t, ts)

	for _, path := range []string{"/", "/boards/1"} {
		req, _ := http.NewRequest("GET", ts.URL+path, nil)
		res, err := anon.http.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != http.StatusSeeOther || !strings.HasPrefix(res.Header.Get("Location"), "/login") {
			t.Fatalf("GET %s = %d %q, want redirect to /login", path, res.StatusCode, res.Header.Get("Location"))
		}
	}
	anon.expect(401, "GET", "/api/boards", nil, nil)
	anon.expect(401, "GET", "/api/boards/1", nil, nil)
	anon.expect(401, "POST", "/api/boards", map[string]string{"name": "x"}, nil)
	anon.expect(200, "GET", "/login", nil, nil)

	// After signing out, the old cookie no longer works.
	alice := signUp(t, ts, "alice")
	alice.expect(200, "GET", "/api/boards", nil, nil)
	alice.expect(204, "POST", "/api/signout", map[string]any{}, nil)
	alice.expect(401, "GET", "/api/boards", nil, nil)
	alice.expect(200, "POST", "/api/signin", map[string]string{"username": "alice", "password": "password123"}, nil)
	alice.expect(200, "GET", "/api/boards", nil, nil)
	alice.expect(401, "POST", "/api/signin", map[string]string{"username": "alice", "password": "nope-nope"}, nil)
}

func TestWorkflowAndBoardRules(t *testing.T) {
	ts := newTestServer(t)
	alice, bob, carol := signUp(t, ts, "alice"), signUp(t, ts, "bob"), signUp(t, ts, "carol")

	// Alice creates a board with a few cards and adds Bob.
	var created struct{ ID int64 }
	alice.expect(201, "POST", "/api/boards", map[string]string{"name": "Website Relaunch"}, &created)
	b := alice.board(created.ID)
	if b.Role != "owner" || len(b.Columns) != 3 || b.Columns[0].Name != "To Do" {
		t.Fatalf("new board = %+v", b)
	}
	todo, doing := b.Columns[0].ID, b.Columns[1].ID
	var card struct{ ID int64 }
	alice.expect(201, "POST", fmt.Sprintf("/api/columns/%d/cards", todo), map[string]string{"title": "Write copy"}, &card)
	alice.expect(201, "POST", fmt.Sprintf("/api/columns/%d/cards", todo), map[string]string{"title": "Set up hosting"}, nil)
	alice.expect(400, "POST", fmt.Sprintf("/api/columns/%d/cards", todo), map[string]string{"title": ""}, nil)
	alice.expect(409, "DELETE", fmt.Sprintf("/api/columns/%d", todo), nil, nil)
	alice.expect(201, "POST", fmt.Sprintf("/api/boards/%d/members", b.ID), map[string]string{"username": "bob"}, nil)

	// Bob sees it and can create, edit and move cards.
	var bobBoards []struct {
		ID   int64
		Role string
	}
	bob.expect(200, "GET", "/api/boards", nil, &bobBoards)
	if len(bobBoards) != 1 || bobBoards[0].ID != b.ID || bobBoards[0].Role != "member" {
		t.Fatalf("bob's boards = %+v", bobBoards)
	}
	bob.expect(201, "POST", fmt.Sprintf("/api/columns/%d/cards", todo), map[string]string{"title": "Bob's card"}, nil)
	bob.expect(200, "PATCH", fmt.Sprintf("/api/cards/%d", card.ID),
		map[string]any{"description": "Edited by Bob", "due_date": "2026-11-01"}, nil)
	bob.expect(204, "POST", fmt.Sprintf("/api/cards/%d/move", card.ID), map[string]any{"column_id": doing, "position": 0}, nil)

	// Bob calls the API directly to change the board: every attempt is refused.
	path := func(f string, a ...any) string { return fmt.Sprintf(f, a...) }
	refusals := []struct {
		method, path string
		body         any
	}{
		{"PATCH", path("/api/boards/%d", b.ID), map[string]string{"name": "Bob's board"}},
		{"DELETE", path("/api/boards/%d", b.ID), nil},
		{"POST", path("/api/boards/%d/columns", b.ID), map[string]string{"name": "Review"}},
		{"PATCH", path("/api/columns/%d", todo), map[string]any{"position": 2}},
		{"DELETE", path("/api/columns/%d", b.Columns[2].ID), nil},
		{"POST", path("/api/boards/%d/labels", b.ID), map[string]string{"name": "Bug", "color": "#d93f3f"}},
		{"POST", path("/api/boards/%d/members", b.ID), map[string]string{"username": "carol"}},
	}
	for _, r := range refusals {
		if got := bob.do(r.method, r.path, r.body, nil); got != http.StatusForbidden {
			t.Errorf("bob %s %s = %d, want 403", r.method, r.path, got)
		}
	}

	// Carol has no boards and is refused Alice's board even with its address.
	var carolBoards []any
	carol.expect(200, "GET", "/api/boards", nil, &carolBoards)
	if len(carolBoards) != 0 {
		t.Fatalf("carol's boards = %v", carolBoards)
	}
	carol.expect(404, "GET", path("/api/boards/%d", b.ID), nil, nil)
	carol.expect(404, "PATCH", path("/api/cards/%d", card.ID), map[string]string{"title": "x"}, nil)
	carol.expect(404, "POST", path("/api/columns/%d/cards", todo), map[string]string{"title": "x"}, nil)
	// The page itself loads (it is the app shell), but holds no board data.
	carol.expect(200, "GET", path("/boards/%d", b.ID), nil, nil)

	// Alice sees Bob's changes and still manages the board.
	b = alice.board(b.ID)
	if b.Name != "Website Relaunch" || len(b.Columns) != 3 {
		t.Fatalf("board after bob = %+v", b)
	}
	if got := b.Columns[1].Cards; len(got) != 1 || got[0].Description != "Edited by Bob" || *got[0].DueDate != "2026-11-01" {
		t.Fatalf("in progress = %+v", got)
	}
	if got := b.Columns[0].Cards; len(got) != 2 || got[1].Title != "Bob's card" {
		t.Fatalf("to do = %+v", got)
	}
	alice.expect(204, "PATCH", path("/api/boards/%d", b.ID), map[string]string{"name": "Relaunch"}, nil)
	alice.expect(201, "POST", path("/api/boards/%d/columns", b.ID), map[string]string{"name": "Review"}, nil)

	// Clearing a due date uses an explicit null; omitting it keeps the date.
	alice.expect(200, "PATCH", path("/api/cards/%d", card.ID), map[string]any{"title": "Write copy!"}, nil)
	if d := alice.board(b.ID).Columns[1].Cards[0].DueDate; d == nil {
		t.Fatal("due date dropped when field omitted")
	}
	alice.expect(200, "PATCH", path("/api/cards/%d", card.ID), map[string]any{"due_date": nil}, nil)
	if d := alice.board(b.ID).Columns[1].Cards[0].DueDate; d != nil {
		t.Fatalf("due date after null = %v", *d)
	}
}

func TestRequestHygiene(t *testing.T) {
	ts := newTestServer(t)
	alice := signUp(t, ts, "alice")

	// State-changing requests must be JSON (CSRF defence).
	req, _ := http.NewRequest("POST", ts.URL+"/api/boards", strings.NewReader("name=x"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := alice.http.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusUnsupportedMediaType {
		t.Fatalf("form POST = %d, want 415", res.StatusCode)
	}

	alice.expect(400, "POST", "/api/boards", map[string]any{"name": "x", "owner_id": 2}, nil) // unknown field
	alice.expect(404, "GET", "/api/boards/abc", nil, nil)
	alice.expect(404, "GET", "/api/nope", nil, nil)
	alice.expect(409, "POST", "/api/signup", map[string]string{"username": "ALICE", "password": "password123"}, nil)

	// Signed-in visitors to /login go to a safe next page only.
	for next, want := range map[string]string{"/boards/3": "/boards/3", "//evil.example": "/", "https://evil.example": "/"} {
		req, _ := http.NewRequest("GET", ts.URL+"/login?next="+next, nil)
		res, err := alice.http.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if got := res.Header.Get("Location"); got != want {
			t.Errorf("next=%s redirected to %q, want %q", next, got, want)
		}
	}
}

func TestSignInRateLimit(t *testing.T) {
	ts := newTestServerWith(t, Options{AuthAttempts: 3})
	c := newClient(t, ts)
	creds := map[string]string{"username": "alice", "password": "wrong-password"}
	for i := 0; i < 3; i++ {
		c.expect(401, "POST", "/api/signin", creds, nil)
	}
	c.expect(429, "POST", "/api/signin", creds, nil)
	c.expect(429, "POST", "/api/signup", map[string]string{"username": "bob", "password": "password123"}, nil)
}

func TestLimiterWindow(t *testing.T) {
	l := newLimiter(2, time.Minute)
	now := time.Unix(0, 0)
	l.now = func() time.Time { return now }
	for i, want := range []bool{true, true, false} {
		if ok, _ := l.allow("ip"); ok != want {
			t.Fatalf("hit %d: allowed = %v", i+1, ok)
		}
	}
	if ok, _ := l.allow("other-ip"); !ok {
		t.Fatal("limit leaked across keys")
	}
	now = now.Add(time.Minute)
	if ok, _ := l.allow("ip"); !ok {
		t.Fatal("window did not reset")
	}
}

func TestSecureCookies(t *testing.T) {
	for _, secure := range []bool{false, true} {
		ts := newTestServerWith(t, Options{SecureCookies: secure})
		body := strings.NewReader(`{"username":"alice","password":"password123"}`)
		res, err := http.Post(ts.URL+"/api/signup", "application/json", body)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		cookies := res.Cookies()
		if len(cookies) != 1 || cookies[0].Secure != secure {
			t.Fatalf("SecureCookies=%v: cookies = %+v", secure, cookies)
		}
	}
}

func TestStaticHasNoDirectoryListing(t *testing.T) {
	ts := newTestServer(t)
	for path, want := range map[string]int{"/static/": 404, "/static/app.js": 200, "/static/nope.js": 404} {
		res, err := http.Get(ts.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != want {
			t.Errorf("GET %s = %d, want %d", path, res.StatusCode, want)
		}
	}
}
