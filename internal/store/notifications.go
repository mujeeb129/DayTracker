package store

import (
	"context"

	"github.com/darkraken007/daytrack/internal/model"
)

// ClaimNotification records the intent to send a notification. It returns false
// when this dedupe key has already been claimed, which is what stops a reminder
// firing twice across scheduler ticks or process restarts.
func (s *Store) ClaimNotification(ctx context.Context, userID int64, entryID *int64, day, kind, dedupeKey, title, body string) (bool, error) {
	tag, err := s.pool.Exec(ctx,
		`INSERT INTO notifications (user_id, entry_id, day, kind, dedupe_key, title, body)
		 VALUES ($1, $2, $3::date, $4, $5, $6, $7)
		 ON CONFLICT (user_id, dedupe_key) DO NOTHING`,
		userID, entryID, day, kind, dedupeKey, title, body)
	if err != nil {
		return false, translate(err)
	}
	return tag.RowsAffected() == 1, nil
}

// FinishNotification records the delivery outcome for a claimed notification.
func (s *Store) FinishNotification(ctx context.Context, userID int64, dedupeKey string, ok bool, detail string) error {
	if len(detail) > 500 {
		detail = detail[:500]
	}
	_, err := s.pool.Exec(ctx,
		`UPDATE notifications SET ok = $3, detail = $4, sent_at = now()
		  WHERE user_id = $1 AND dedupe_key = $2`,
		userID, dedupeKey, ok, detail)
	return translate(err)
}

// ListNotifications returns the most recent notifications, newest first.
func (s *Store) ListNotifications(ctx context.Context, userID int64, limit int) ([]model.Notification, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := s.pool.Query(ctx,
		`SELECT id, kind, title, body, ok, detail, sent_at
		   FROM notifications WHERE user_id = $1 ORDER BY sent_at DESC LIMIT $2`,
		userID, limit)
	if err != nil {
		return nil, translate(err)
	}
	defer rows.Close()

	out := []model.Notification{}
	for rows.Next() {
		var n model.Notification
		if err := rows.Scan(&n.ID, &n.Kind, &n.Title, &n.Body, &n.OK, &n.Detail, &n.SentAt); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

// PruneNotifications drops notification rows older than the given number of days.
func (s *Store) PruneNotifications(ctx context.Context, days int) (int64, error) {
	tag, err := s.pool.Exec(ctx,
		`DELETE FROM notifications WHERE sent_at < now() - make_interval(days => $1)`, days)
	if err != nil {
		return 0, translate(err)
	}
	return tag.RowsAffected(), nil
}

// AllUserIDs lists every account, for the scheduler to iterate.
func (s *Store) AllUserIDs(ctx context.Context) ([]int64, error) {
	rows, err := s.pool.Query(ctx, `SELECT id FROM users ORDER BY id`)
	if err != nil {
		return nil, translate(err)
	}
	defer rows.Close()
	out := []int64{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}
