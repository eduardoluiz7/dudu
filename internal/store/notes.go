package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

// Note é uma anotação rápida.
type Note struct {
	ID        int64
	Text      string
	CreatedAt time.Time
}

// AddNote salva uma nota.
func (s *Store) AddNote(ctx context.Context, text string) (int64, error) {
	res, err := s.db.ExecContext(ctx, `INSERT INTO notes (text, created_at) VALUES (?, ?)`, text, s.now().Unix())
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// Notes lista as notas mais recentes; com query, só as que contêm o texto (sem diferenciar maiúsculas).
func (s *Store) Notes(ctx context.Context, query string, limit int) ([]Note, error) {
	q, args := `SELECT id, text, created_at FROM notes`, []any{}
	if query = strings.TrimSpace(query); query != "" {
		q += ` WHERE text LIKE ? ESCAPE '\'`
		r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
		args = append(args, "%"+r.Replace(query)+"%")
	}
	q += ` ORDER BY created_at DESC, id DESC LIMIT ?`
	rows, err := s.db.QueryContext(ctx, q, append(args, limit)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Note
	for rows.Next() {
		var n Note
		var created int64
		if err := rows.Scan(&n.ID, &n.Text, &created); err != nil {
			return nil, err
		}
		n.CreatedAt = time.Unix(created, 0)
		out = append(out, n)
	}
	return out, rows.Err()
}

// DeleteNote apaga uma nota.
func (s *Store) DeleteNote(ctx context.Context, id int64) (Note, error) {
	var n Note
	var created int64
	err := s.db.QueryRowContext(ctx, `SELECT id, text, created_at FROM notes WHERE id = ?`, id).Scan(&n.ID, &n.Text, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return Note{}, ErrNotFound
	}
	if err != nil {
		return Note{}, err
	}
	n.CreatedAt = time.Unix(created, 0)
	_, err = s.db.ExecContext(ctx, `DELETE FROM notes WHERE id = ?`, id)
	return n, err
}
