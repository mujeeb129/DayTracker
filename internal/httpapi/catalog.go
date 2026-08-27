package httpapi

import (
	"net/http"

	"github.com/darkraken007/daytrack/internal/model"
)

// ------------------------------------------------------------ categories

func (s *Server) handleListCategories(w http.ResponseWriter, r *http.Request, u sessionUser) {
	includeArchived := r.URL.Query().Get("archived") == "true"
	cats, err := s.store.ListCategories(r.Context(), u.ID, includeArchived)
	if err != nil {
		s.fail(w, err, "list categories")
		return
	}
	writeJSON(w, http.StatusOK, cats)
}

func (s *Server) handleCreateCategory(w http.ResponseWriter, r *http.Request, u sessionUser) {
	var c model.Category
	if err := decode(r, &c); err != nil {
		writeError(w, http.StatusBadRequest, "malformed request body")
		return
	}
	created, err := s.store.CreateCategory(r.Context(), u.ID, c)
	if err != nil {
		s.fail(w, err, "create category")
		return
	}
	writeJSON(w, http.StatusCreated, created)
}

func (s *Server) handleUpdateCategory(w http.ResponseWriter, r *http.Request, u sessionUser) {
	id, err := pathInt(r, "id")
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid category id")
		return
	}
	var c model.Category
	if err := decode(r, &c); err != nil {
		writeError(w, http.StatusBadRequest, "malformed request body")
		return
	}
	c.ID = id
	updated, err := s.store.UpdateCategory(r.Context(), u.ID, c)
	if err != nil {
		s.fail(w, err, "update category")
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleDeleteCategory(w http.ResponseWriter, r *http.Request, u sessionUser) {
	id, err := pathInt(r, "id")
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid category id")
		return
	}
	if err := s.store.DeleteCategory(r.Context(), u.ID, id); err != nil {
		s.fail(w, err, "delete category")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ------------------------------------------------------------- templates

func (s *Server) handleListTemplates(w http.ResponseWriter, r *http.Request, u sessionUser) {
	list, err := s.store.ListTemplates(r.Context(), u.ID)
	if err != nil {
		s.fail(w, err, "list templates")
		return
	}
	writeJSON(w, http.StatusOK, list)
}

type templateRequest struct {
	Name     string `json:"name"`
	Activate bool   `json:"activate"`
}

func (s *Server) handleCreateTemplate(w http.ResponseWriter, r *http.Request, u sessionUser) {
	var req templateRequest
	if err := decode(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "malformed request body")
		return
	}
	t, err := s.store.CreateTemplate(r.Context(), u.ID, req.Name, req.Activate)
	if err != nil {
		s.fail(w, err, "create template")
		return
	}
	writeJSON(w, http.StatusCreated, t)
}

func (s *Server) handleUpdateTemplate(w http.ResponseWriter, r *http.Request, u sessionUser) {
	id, err := pathInt(r, "id")
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid template id")
		return
	}
	var req templateRequest
	if err := decode(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "malformed request body")
		return
	}
	if err := s.store.RenameTemplate(r.Context(), u.ID, id, req.Name); err != nil {
		s.fail(w, err, "rename template")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "updated"})
}

func (s *Server) handleDeleteTemplate(w http.ResponseWriter, r *http.Request, u sessionUser) {
	id, err := pathInt(r, "id")
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid template id")
		return
	}
	if err := s.store.DeleteTemplate(r.Context(), u.ID, id); err != nil {
		s.fail(w, err, "delete template")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleActivateTemplate(w http.ResponseWriter, r *http.Request, u sessionUser) {
	id, err := pathInt(r, "id")
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid template id")
		return
	}
	if err := s.store.ActivateTemplate(r.Context(), u.ID, id); err != nil {
		s.fail(w, err, "activate template")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "active"})
}

func (s *Server) handleDuplicateTemplate(w http.ResponseWriter, r *http.Request, u sessionUser) {
	id, err := pathInt(r, "id")
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid template id")
		return
	}
	var req templateRequest
	if err := decode(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "malformed request body")
		return
	}
	t, err := s.store.DuplicateTemplate(r.Context(), u.ID, id, req.Name)
	if err != nil {
		s.fail(w, err, "duplicate template")
		return
	}
	writeJSON(w, http.StatusCreated, t)
}

// ---------------------------------------------------------------- blocks

type blockRequest struct {
	CategoryID     *int64   `json:"category_id"`
	Title          string   `json:"title"`
	Description    string   `json:"description"`
	StartTime      string   `json:"start_time"`
	EndTime        string   `json:"end_time"`
	Days           []int    `json:"days"`
	Tags           []string `json:"tags"`
	IsRequired     *bool    `json:"is_required"`
	RemindAtStart  *bool    `json:"remind_at_start"`
	RemindIfMissed *bool    `json:"remind_if_missed"`
	Position       int      `json:"position"`
	Active         *bool    `json:"active"`
}

func (req blockRequest) toModel(id, templateID int64) (model.TemplateBlock, error) {
	start, err := model.ParseClock(req.StartTime)
	if err != nil {
		return model.TemplateBlock{}, err
	}
	end, err := model.ParseClock(req.EndTime)
	if err != nil {
		return model.TemplateBlock{}, err
	}
	return model.TemplateBlock{
		ID:             id,
		TemplateID:     templateID,
		CategoryID:     req.CategoryID,
		Title:          req.Title,
		Description:    req.Description,
		StartTime:      start,
		EndTime:        end,
		Days:           req.Days,
		Tags:           req.Tags,
		IsRequired:     boolOr(req.IsRequired, true),
		RemindAtStart:  boolOr(req.RemindAtStart, true),
		RemindIfMissed: boolOr(req.RemindIfMissed, true),
		Position:       req.Position,
		Active:         boolOr(req.Active, true),
	}, nil
}

func (s *Server) handleCreateBlock(w http.ResponseWriter, r *http.Request, u sessionUser) {
	templateID, err := pathInt(r, "id")
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid template id")
		return
	}
	var req blockRequest
	if err := decode(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "malformed request body")
		return
	}
	b, err := req.toModel(0, templateID)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	created, err := s.store.CreateBlock(r.Context(), u.ID, b)
	if err != nil {
		s.fail(w, err, "create block")
		return
	}
	writeJSON(w, http.StatusCreated, created)
}

func (s *Server) handleUpdateBlock(w http.ResponseWriter, r *http.Request, u sessionUser) {
	id, err := pathInt(r, "id")
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid block id")
		return
	}
	var req blockRequest
	if err := decode(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "malformed request body")
		return
	}
	b, err := req.toModel(id, 0)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	updated, err := s.store.UpdateBlock(r.Context(), u.ID, b)
	if err != nil {
		s.fail(w, err, "update block")
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleDeleteBlock(w http.ResponseWriter, r *http.Request, u sessionUser) {
	id, err := pathInt(r, "id")
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid block id")
		return
	}
	if err := s.store.DeleteBlock(r.Context(), u.ID, id); err != nil {
		s.fail(w, err, "delete block")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
