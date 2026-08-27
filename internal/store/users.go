package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"golang.org/x/crypto/bcrypt"

	"github.com/darkraken007/daytrack/internal/model"
)

// EnsureUser creates the single account if it is missing, or updates its
// password when one is supplied. Returns the user either way.
//
// Passing an empty password for an existing user leaves the hash alone, so the
// admin password can be dropped from the environment after first boot.
func (s *Store) EnsureUser(ctx context.Context, username, password, tz string) (model.User, error) {
	var u model.User
	err := s.pool.QueryRow(ctx,
		`SELECT id, username, timezone, created_at FROM users WHERE username = $1`, username,
	).Scan(&u.ID, &u.Username, &u.Timezone, &u.CreatedAt)

	switch {
	case errors.Is(err, pgx.ErrNoRows):
		if password == "" {
			return u, fmt.Errorf("no user %q exists and DAYTRACK_ADMIN_PASSWORD is unset — set it once to create the account", username)
		}
		hash, herr := hashPassword(password)
		if herr != nil {
			return u, herr
		}
		err = s.pool.QueryRow(ctx,
			`INSERT INTO users (username, password_hash, timezone)
			 VALUES ($1, $2, $3)
			 RETURNING id, username, timezone, created_at`,
			username, hash, tz,
		).Scan(&u.ID, &u.Username, &u.Timezone, &u.CreatedAt)
		if err != nil {
			return u, translate(err)
		}
		s.log.Info("created account", "username", username)
		return u, nil

	case err != nil:
		return u, translate(err)
	}

	if password != "" {
		hash, herr := hashPassword(password)
		if herr != nil {
			return u, herr
		}
		if _, err := s.pool.Exec(ctx,
			`UPDATE users SET password_hash = $2, timezone = $3, updated_at = now() WHERE id = $1`,
			u.ID, hash, tz,
		); err != nil {
			return u, translate(err)
		}
		u.Timezone = tz
	} else if u.Timezone != tz {
		if _, err := s.pool.Exec(ctx,
			`UPDATE users SET timezone = $2, updated_at = now() WHERE id = $1`, u.ID, tz,
		); err != nil {
			return u, translate(err)
		}
		u.Timezone = tz
	}
	return u, nil
}

// Authenticate checks a username/password pair and returns the user on success.
func (s *Store) Authenticate(ctx context.Context, username, password string) (model.User, error) {
	var (
		u    model.User
		hash string
	)
	err := s.pool.QueryRow(ctx,
		`SELECT id, username, timezone, created_at, password_hash FROM users WHERE username = $1`,
		username,
	).Scan(&u.ID, &u.Username, &u.Timezone, &u.CreatedAt, &hash)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			// Spend roughly the same time as a real comparison so a missing
			// username is not distinguishable by response time.
			_ = bcrypt.CompareHashAndPassword(dummyHash, []byte(password))
			return u, ErrNotFound
		}
		return u, translate(err)
	}
	if err := bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)); err != nil {
		return model.User{}, ErrNotFound
	}
	return u, nil
}

// UserByID loads a user by primary key.
func (s *Store) UserByID(ctx context.Context, id int64) (model.User, error) {
	var u model.User
	err := s.pool.QueryRow(ctx,
		`SELECT id, username, timezone, created_at FROM users WHERE id = $1`, id,
	).Scan(&u.ID, &u.Username, &u.Timezone, &u.CreatedAt)
	return u, translate(err)
}

// SetPassword replaces a user's password after verifying the current one.
func (s *Store) SetPassword(ctx context.Context, id int64, current, next string) error {
	var hash string
	if err := s.pool.QueryRow(ctx, `SELECT password_hash FROM users WHERE id = $1`, id).Scan(&hash); err != nil {
		return translate(err)
	}
	if err := bcrypt.CompareHashAndPassword([]byte(hash), []byte(current)); err != nil {
		return fmt.Errorf("%w: current password is incorrect", ErrBadInput)
	}
	if len(next) < 8 {
		return fmt.Errorf("%w: new password must be at least 8 characters", ErrBadInput)
	}
	newHash, err := hashPassword(next)
	if err != nil {
		return err
	}
	_, err = s.pool.Exec(ctx, `UPDATE users SET password_hash = $2, updated_at = now() WHERE id = $1`, id, newHash)
	return translate(err)
}

// dummyHash is a valid bcrypt hash of a random value, used to equalise timing
// on the "unknown username" path.
var dummyHash = []byte("$2a$12$Sk9Vv6Y1Mh2u6QGf1s2vFuVQ0hZ2gGm5V9J8bqk1n7hV1TQ3cHqPu")

func hashPassword(pw string) (string, error) {
	if len(pw) < 8 {
		return "", fmt.Errorf("%w: password must be at least 8 characters", ErrBadInput)
	}
	h, err := bcrypt.GenerateFromPassword([]byte(pw), 12)
	if err != nil {
		return "", err
	}
	return string(h), nil
}
