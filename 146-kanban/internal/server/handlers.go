package server

import (
	"encoding/json"
	"net/http"

	"kanban/internal/store"
)

type credentials struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

func (s *Server) signUp(w http.ResponseWriter, r *http.Request) {
	var c credentials
	if !requireJSON(w, r) || !decode(w, r, &c) {
		return
	}
	u, err := s.store.SignUp(r.Context(), c.Username, c.Password)
	if err != nil {
		fail(w, err)
		return
	}
	s.startSession(w, r, u)
}

func (s *Server) signIn(w http.ResponseWriter, r *http.Request) {
	var c credentials
	if !requireJSON(w, r) || !decode(w, r, &c) {
		return
	}
	u, err := s.store.SignIn(r.Context(), c.Username, c.Password)
	if err != nil {
		fail(w, err)
		return
	}
	s.startSession(w, r, u)
}

func (s *Server) signOut(w http.ResponseWriter, r *http.Request) {
	if !requireJSON(w, r) {
		return
	}
	if c, err := r.Cookie(cookieName); err == nil {
		if err := s.store.DeleteSession(r.Context(), c.Value); err != nil {
			serverError(w, err)
			return
		}
	}
	http.SetCookie(w, &http.Cookie{
		Name: cookieName, Value: "", Path: "/", MaxAge: -1,
		HttpOnly: true, Secure: s.secure(r), SameSite: http.SameSiteLaxMode,
	})
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) me(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, currentUser(r))
}

type nameBody struct {
	Name string `json:"name"`
}

func (s *Server) listBoards(w http.ResponseWriter, r *http.Request) {
	boards, err := s.store.ListBoards(r.Context(), currentUser(r).ID)
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, boards)
}

func (s *Server) createBoard(w http.ResponseWriter, r *http.Request) {
	var b nameBody
	if !decode(w, r, &b) {
		return
	}
	board, err := s.store.CreateBoard(r.Context(), currentUser(r).ID, b.Name)
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, board)
}

func (s *Server) getBoard(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	board, err := s.store.GetBoard(r.Context(), currentUser(r).ID, id)
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, board)
}

func (s *Server) renameBoard(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	var b nameBody
	if !ok || !decode(w, r, &b) {
		return
	}
	if err := s.store.RenameBoard(r.Context(), currentUser(r).ID, id, b.Name); err != nil {
		fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) deleteBoard(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	if err := s.store.DeleteBoard(r.Context(), currentUser(r).ID, id); err != nil {
		fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) addMember(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	var b struct {
		Username string `json:"username"`
	}
	if !ok || !decode(w, r, &b) {
		return
	}
	u, err := s.store.AddMember(r.Context(), currentUser(r).ID, id, b.Username)
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, u)
}

func (s *Server) removeMember(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	userID, ok := pathID(w, r, "userID")
	if !ok {
		return
	}
	if err := s.store.RemoveMember(r.Context(), currentUser(r).ID, id, userID); err != nil {
		fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) addColumn(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	var b nameBody
	if !ok || !decode(w, r, &b) {
		return
	}
	col, err := s.store.AddColumn(r.Context(), currentUser(r).ID, id, b.Name)
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, col)
}

func (s *Server) updateColumn(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	var b struct {
		Name     *string `json:"name"`
		Position *int    `json:"position"`
	}
	if !ok || !decode(w, r, &b) {
		return
	}
	err := s.store.UpdateColumn(r.Context(), currentUser(r).ID, id,
		store.ColumnUpdate{Name: b.Name, Position: b.Position})
	if err != nil {
		fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) deleteColumn(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	if err := s.store.DeleteColumn(r.Context(), currentUser(r).ID, id); err != nil {
		fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type labelBody struct {
	Name  *string `json:"name"`
	Color *string `json:"color"`
}

func (s *Server) createLabel(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	var b labelBody
	if !ok || !decode(w, r, &b) {
		return
	}
	if b.Name == nil || b.Color == nil {
		writeError(w, http.StatusBadRequest, "name and color are required")
		return
	}
	l, err := s.store.CreateLabel(r.Context(), currentUser(r).ID, id, *b.Name, *b.Color)
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, l)
}

func (s *Server) updateLabel(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	var b labelBody
	if !ok || !decode(w, r, &b) {
		return
	}
	l, err := s.store.UpdateLabel(r.Context(), currentUser(r).ID, id, b.Name, b.Color)
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, l)
}

func (s *Server) deleteLabel(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	if err := s.store.DeleteLabel(r.Context(), currentUser(r).ID, id); err != nil {
		fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// optional records whether a JSON field was present, so that "due_date": null
// (clear it) differs from leaving due_date out (keep it).
type optional[T any] struct {
	Set   bool
	Value *T
}

func (o *optional[T]) UnmarshalJSON(b []byte) error {
	o.Set = true
	return json.Unmarshal(b, &o.Value)
}

func (s *Server) createCard(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	var b struct {
		Title       string  `json:"title"`
		Description string  `json:"description"`
		DueDate     *string `json:"due_date"`
		LabelIDs    []int64 `json:"label_ids"`
	}
	if !ok || !decode(w, r, &b) {
		return
	}
	card, err := s.store.CreateCard(r.Context(), currentUser(r).ID, id, store.CardInput{
		Title: b.Title, Description: b.Description, DueDate: b.DueDate, LabelIDs: b.LabelIDs,
	})
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, card)
}

func (s *Server) updateCard(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	var b struct {
		Title       *string           `json:"title"`
		Description *string           `json:"description"`
		DueDate     optional[string]  `json:"due_date"`
		LabelIDs    optional[[]int64] `json:"label_ids"`
	}
	if !ok || !decode(w, r, &b) {
		return
	}
	u := store.CardUpdate{
		Title:       b.Title,
		Description: b.Description,
		SetDueDate:  b.DueDate.Set,
		DueDate:     b.DueDate.Value,
	}
	if b.LabelIDs.Set {
		ids := []int64{}
		if b.LabelIDs.Value != nil {
			ids = *b.LabelIDs.Value
		}
		u.LabelIDs = &ids
	}
	card, err := s.store.UpdateCard(r.Context(), currentUser(r).ID, id, u)
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, card)
}

func (s *Server) moveCard(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	var b struct {
		ColumnID *int64 `json:"column_id"`
		Position *int   `json:"position"`
	}
	if !ok || !decode(w, r, &b) {
		return
	}
	if b.ColumnID == nil || b.Position == nil {
		writeError(w, http.StatusBadRequest, "column_id and position are required")
		return
	}
	if err := s.store.MoveCard(r.Context(), currentUser(r).ID, id, *b.ColumnID, *b.Position); err != nil {
		fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) deleteCard(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	if err := s.store.DeleteCard(r.Context(), currentUser(r).ID, id); err != nil {
		fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
