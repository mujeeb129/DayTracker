package store

import (
	"context"
	"fmt"
	"strings"

	"github.com/darkraken007/daytrack/internal/model"
)

// ListCategories returns a user's categories, archived last.
func (s *Store) ListCategories(ctx context.Context, userID int64, includeArchived bool) ([]model.Category, error) {
	rows, err := s.pool.Query(ctx,
		`SELECT id, name, color, archived, position
		   FROM categories
		  WHERE user_id = $1 AND ($2 OR NOT archived)
		  ORDER BY archived, position, name`,
		userID, includeArchived)
	if err != nil {
		return nil, translate(err)
	}
	defer rows.Close()

	out := []model.Category{}
	for rows.Next() {
		var c model.Category
		if err := rows.Scan(&c.ID, &c.Name, &c.Color, &c.Archived, &c.Position); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// CreateCategory adds a category.
func (s *Store) CreateCategory(ctx context.Context, userID int64, c model.Category) (model.Category, error) {
	c.Name = strings.TrimSpace(c.Name)
	if c.Name == "" {
		return c, fmt.Errorf("%w: category name is required", ErrBadInput)
	}
	if c.Color == "" {
		c.Color = "#6366f1"
	}
	err := s.pool.QueryRow(ctx,
		`INSERT INTO categories (user_id, name, color, position)
		 VALUES ($1, $2, $3, COALESCE((SELECT MAX(position) + 1 FROM categories WHERE user_id = $1), 0))
		 RETURNING id, name, color, archived, position`,
		userID, c.Name, c.Color,
	).Scan(&c.ID, &c.Name, &c.Color, &c.Archived, &c.Position)
	return c, translate(err)
}

// UpdateCategory patches name / colour / archived / position.
func (s *Store) UpdateCategory(ctx context.Context, userID int64, c model.Category) (model.Category, error) {
	c.Name = strings.TrimSpace(c.Name)
	if c.Name == "" {
		return c, fmt.Errorf("%w: category name is required", ErrBadInput)
	}
	err := s.pool.QueryRow(ctx,
		`UPDATE categories
		    SET name = $3, color = $4, archived = $5, position = $6
		  WHERE id = $2 AND user_id = $1
		  RETURNING id, name, color, archived, position`,
		userID, c.ID, c.Name, c.Color, c.Archived, c.Position,
	).Scan(&c.ID, &c.Name, &c.Color, &c.Archived, &c.Position)
	return c, translate(err)
}

// DeleteCategory removes a category. Entries keep their history and fall back
// to "uncategorised" because the FK is ON DELETE SET NULL.
func (s *Store) DeleteCategory(ctx context.Context, userID, id int64) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM categories WHERE id = $2 AND user_id = $1`, userID, id)
	if err != nil {
		return translate(err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// SeedDefaultCategories inserts a starter palette the first time a user has none.
func (s *Store) SeedDefaultCategories(ctx context.Context, userID int64) error {
	var n int
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM categories WHERE user_id = $1`, userID).Scan(&n); err != nil {
		return translate(err)
	}
	if n > 0 {
		return nil
	}
	defaults := []model.Category{
		{Name: "Deep work", Color: "#4f7cff"},
		{Name: "Learning", Color: "#22a06b"},
		{Name: "Fitness", Color: "#e8833a"},
		{Name: "Chores", Color: "#8b7cf6"},
		{Name: "Rest", Color: "#5b8fa8"},
	}
	for i, d := range defaults {
		if _, err := s.pool.Exec(ctx,
			`INSERT INTO categories (user_id, name, color, position) VALUES ($1, $2, $3, $4)
			 ON CONFLICT (user_id, name) DO NOTHING`,
			userID, d.Name, d.Color, i,
		); err != nil {
			return translate(err)
		}
	}
	return nil
}
