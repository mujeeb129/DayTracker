package store

import (
	"context"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/darkraken007/daytrack/internal/model"
)

// ListTemplates returns all templates for a user, blocks included.
func (s *Store) ListTemplates(ctx context.Context, userID int64) ([]model.Template, error) {
	rows, err := s.pool.Query(ctx,
		`SELECT id, name, is_active, created_at
		   FROM templates WHERE user_id = $1 ORDER BY is_active DESC, name`, userID)
	if err != nil {
		return nil, translate(err)
	}
	defer rows.Close()

	out := []model.Template{}
	ids := []int64{}
	for rows.Next() {
		var t model.Template
		if err := rows.Scan(&t.ID, &t.Name, &t.IsActive, &t.CreatedAt); err != nil {
			return nil, err
		}
		t.Blocks = []model.TemplateBlock{}
		out = append(out, t)
		ids = append(ids, t.ID)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return out, nil
	}

	blocks, err := s.blocksForTemplates(ctx, ids)
	if err != nil {
		return nil, err
	}
	for i := range out {
		out[i].Blocks = blocks[out[i].ID]
	}
	return out, nil
}

// ActiveTemplate returns the user's active template, or ErrNotFound.
func (s *Store) ActiveTemplate(ctx context.Context, userID int64) (model.Template, error) {
	var t model.Template
	err := s.pool.QueryRow(ctx,
		`SELECT id, name, is_active, created_at FROM templates WHERE user_id = $1 AND is_active`, userID,
	).Scan(&t.ID, &t.Name, &t.IsActive, &t.CreatedAt)
	if err != nil {
		return t, translate(err)
	}
	blocks, err := s.blocksForTemplates(ctx, []int64{t.ID})
	if err != nil {
		return t, err
	}
	t.Blocks = blocks[t.ID]
	return t, nil
}

func (s *Store) blocksForTemplates(ctx context.Context, ids []int64) (map[int64][]model.TemplateBlock, error) {
	rows, err := s.pool.Query(ctx,
		`SELECT id, template_id, category_id, title, description,
		        to_char(start_time, 'HH24:MI'), to_char(end_time, 'HH24:MI'),
		        days, tags, is_required, remind_at_start, remind_if_missed, position, active
		   FROM template_blocks
		  WHERE template_id = ANY($1)
		  ORDER BY start_time, position, id`, ids)
	if err != nil {
		return nil, translate(err)
	}
	defer rows.Close()

	out := map[int64][]model.TemplateBlock{}
	for rows.Next() {
		var (
			b     model.TemplateBlock
			start string
			end   string
			days  []int16
		)
		if err := rows.Scan(&b.ID, &b.TemplateID, &b.CategoryID, &b.Title, &b.Description,
			&start, &end, &days, &b.Tags, &b.IsRequired, &b.RemindAtStart, &b.RemindIfMissed,
			&b.Position, &b.Active); err != nil {
			return nil, err
		}
		if b.StartTime, err = model.ParseClock(start); err != nil {
			return nil, err
		}
		if b.EndTime, err = model.ParseClock(end); err != nil {
			return nil, err
		}
		b.Days = toInts(days)
		if b.Tags == nil {
			b.Tags = []string{}
		}
		out[b.TemplateID] = append(out[b.TemplateID], b)
	}
	return out, rows.Err()
}

// CreateTemplate adds a template, optionally activating it.
func (s *Store) CreateTemplate(ctx context.Context, userID int64, name string, activate bool) (model.Template, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return model.Template{}, fmt.Errorf("%w: template name is required", ErrBadInput)
	}
	var t model.Template
	err := s.inTx(ctx, func(tx pgx.Tx) error {
		if activate {
			if _, err := tx.Exec(ctx, `UPDATE templates SET is_active = FALSE WHERE user_id = $1 AND is_active`, userID); err != nil {
				return err
			}
		}
		return tx.QueryRow(ctx,
			`INSERT INTO templates (user_id, name, is_active) VALUES ($1, $2, $3)
			 RETURNING id, name, is_active, created_at`,
			userID, name, activate,
		).Scan(&t.ID, &t.Name, &t.IsActive, &t.CreatedAt)
	})
	t.Blocks = []model.TemplateBlock{}
	return t, translate(err)
}

// RenameTemplate changes a template's name.
func (s *Store) RenameTemplate(ctx context.Context, userID, id int64, name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return fmt.Errorf("%w: template name is required", ErrBadInput)
	}
	tag, err := s.pool.Exec(ctx,
		`UPDATE templates SET name = $3, updated_at = now() WHERE id = $2 AND user_id = $1`, userID, id, name)
	if err != nil {
		return translate(err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// ActivateTemplate makes one template the active one, deactivating any other.
func (s *Store) ActivateTemplate(ctx context.Context, userID, id int64) error {
	return translate(s.inTx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE templates SET is_active = FALSE WHERE user_id = $1 AND is_active`, userID); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx,
			`UPDATE templates SET is_active = TRUE, updated_at = now() WHERE id = $2 AND user_id = $1`, userID, id)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		return nil
	}))
}

// DeleteTemplate removes a template and its blocks. Already-generated entries
// survive — their template_block_id is nulled out.
func (s *Store) DeleteTemplate(ctx context.Context, userID, id int64) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM templates WHERE id = $2 AND user_id = $1`, userID, id)
	if err != nil {
		return translate(err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// DuplicateTemplate copies a template and all of its blocks under a new name.
func (s *Store) DuplicateTemplate(ctx context.Context, userID, id int64, name string) (model.Template, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return model.Template{}, fmt.Errorf("%w: new template name is required", ErrBadInput)
	}
	var t model.Template
	err := s.inTx(ctx, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx,
			`INSERT INTO templates (user_id, name, is_active)
			 SELECT $1, $3, FALSE FROM templates WHERE id = $2 AND user_id = $1
			 RETURNING id, name, is_active, created_at`,
			userID, id, name,
		).Scan(&t.ID, &t.Name, &t.IsActive, &t.CreatedAt); err != nil {
			return err
		}
		_, err := tx.Exec(ctx,
			`INSERT INTO template_blocks
			     (template_id, category_id, title, description, start_time, end_time, days, tags,
			      is_required, remind_at_start, remind_if_missed, position, active)
			 SELECT $2, category_id, title, description, start_time, end_time, days, tags,
			        is_required, remind_at_start, remind_if_missed, position, active
			   FROM template_blocks WHERE template_id = $1`,
			id, t.ID)
		return err
	})
	if err != nil {
		return t, translate(err)
	}
	blocks, err := s.blocksForTemplates(ctx, []int64{t.ID})
	if err != nil {
		return t, err
	}
	t.Blocks = blocks[t.ID]
	return t, nil
}

// ownsTemplate guards block writes against cross-user access.
func (s *Store) ownsTemplate(ctx context.Context, userID, templateID int64) error {
	var ok bool
	err := s.pool.QueryRow(ctx,
		`SELECT EXISTS (SELECT 1 FROM templates WHERE id = $2 AND user_id = $1)`, userID, templateID).Scan(&ok)
	if err != nil {
		return translate(err)
	}
	if !ok {
		return ErrNotFound
	}
	return nil
}

// CreateBlock adds a block to a template.
func (s *Store) CreateBlock(ctx context.Context, userID int64, b model.TemplateBlock) (model.TemplateBlock, error) {
	if err := validateBlock(&b); err != nil {
		return b, err
	}
	if err := s.ownsTemplate(ctx, userID, b.TemplateID); err != nil {
		return b, err
	}
	err := s.pool.QueryRow(ctx,
		`INSERT INTO template_blocks
		     (template_id, category_id, title, description, start_time, end_time, days, tags,
		      is_required, remind_at_start, remind_if_missed, position, active)
		 VALUES ($1, $2, $3, $4, $5::time, $6::time, $7, $8, $9, $10, $11, $12, $13)
		 RETURNING id`,
		b.TemplateID, b.CategoryID, b.Title, b.Description, b.StartTime.String(), b.EndTime.String(),
		toInt16s(b.Days), b.Tags, b.IsRequired, b.RemindAtStart, b.RemindIfMissed, b.Position, b.Active,
	).Scan(&b.ID)
	return b, translate(err)
}

// UpdateBlock replaces a block's fields.
func (s *Store) UpdateBlock(ctx context.Context, userID int64, b model.TemplateBlock) (model.TemplateBlock, error) {
	if err := validateBlock(&b); err != nil {
		return b, err
	}
	tag, err := s.pool.Exec(ctx,
		`UPDATE template_blocks tb
		    SET category_id = $3, title = $4, description = $5, start_time = $6::time, end_time = $7::time,
		        days = $8, tags = $9, is_required = $10, remind_at_start = $11, remind_if_missed = $12,
		        position = $13, active = $14, updated_at = now()
		  FROM templates t
		 WHERE tb.id = $2 AND tb.template_id = t.id AND t.user_id = $1`,
		userID, b.ID, b.CategoryID, b.Title, b.Description, b.StartTime.String(), b.EndTime.String(),
		toInt16s(b.Days), b.Tags, b.IsRequired, b.RemindAtStart, b.RemindIfMissed, b.Position, b.Active)
	if err != nil {
		return b, translate(err)
	}
	if tag.RowsAffected() == 0 {
		return b, ErrNotFound
	}
	return b, nil
}

// DeleteBlock removes a block from a template.
func (s *Store) DeleteBlock(ctx context.Context, userID, blockID int64) error {
	tag, err := s.pool.Exec(ctx,
		`DELETE FROM template_blocks tb
		  USING templates t
		  WHERE tb.id = $2 AND tb.template_id = t.id AND t.user_id = $1`, userID, blockID)
	if err != nil {
		return translate(err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func validateBlock(b *model.TemplateBlock) error {
	b.Title = strings.TrimSpace(b.Title)
	if b.Title == "" {
		return fmt.Errorf("%w: block title is required", ErrBadInput)
	}
	if b.StartTime == b.EndTime {
		return fmt.Errorf("%w: start and end time cannot be the same", ErrBadInput)
	}
	if len(b.Days) == 0 {
		return fmt.Errorf("%w: pick at least one day of the week", ErrBadInput)
	}
	seen := map[int]bool{}
	days := make([]int, 0, len(b.Days))
	for _, d := range b.Days {
		if d < 0 || d > 6 {
			return fmt.Errorf("%w: day %d is out of range (0=Sunday..6=Saturday)", ErrBadInput, d)
		}
		if !seen[d] {
			seen[d] = true
			days = append(days, d)
		}
	}
	b.Days = days
	if b.Tags == nil {
		b.Tags = []string{}
	}
	for i, t := range b.Tags {
		b.Tags[i] = strings.ToLower(strings.TrimSpace(t))
	}
	return nil
}

func toInt16s(in []int) []int16 {
	out := make([]int16, len(in))
	for i, v := range in {
		out[i] = int16(v)
	}
	return out
}

func toInts(in []int16) []int {
	out := make([]int, len(in))
	for i, v := range in {
		out[i] = int(v)
	}
	return out
}
