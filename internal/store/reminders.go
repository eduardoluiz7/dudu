package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// Reminder é um lembrete agendado.
type Reminder struct {
	ID     int64
	Text   string
	DueAt  time.Time
	Status string
}

// AddReminder agenda um lembrete.
func (s *Store) AddReminder(ctx context.Context, text string, due time.Time) (int64, error) {
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO reminders (text, due_at, created_at) VALUES (?, ?, ?)`, text, due.Unix(), s.now().Unix())
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (s *Store) queryReminders(ctx context.Context, q string, args ...any) ([]Reminder, error) {
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Reminder
	for rows.Next() {
		var r Reminder
		var due int64
		if err := rows.Scan(&r.ID, &r.Text, &due, &r.Status); err != nil {
			return nil, err
		}
		r.DueAt = time.Unix(due, 0)
		out = append(out, r)
	}
	return out, rows.Err()
}

// PendingReminders lista os lembretes pendentes até before (zero = todos), em ordem de horário.
func (s *Store) PendingReminders(ctx context.Context, before time.Time, limit int) ([]Reminder, error) {
	if before.IsZero() {
		return s.queryReminders(ctx,
			`SELECT id, text, due_at, status FROM reminders WHERE status = 'pending' ORDER BY due_at, id LIMIT ?`, limit)
	}
	return s.queryReminders(ctx,
		`SELECT id, text, due_at, status FROM reminders WHERE status = 'pending' AND due_at <= ? ORDER BY due_at, id LIMIT ?`,
		before.Unix(), limit)
}

// GetReminder lê um lembrete.
func (s *Store) GetReminder(ctx context.Context, id int64) (Reminder, error) {
	list, err := s.queryReminders(ctx, `SELECT id, text, due_at, status FROM reminders WHERE id = ?`, id)
	if err != nil {
		return Reminder{}, err
	}
	if len(list) == 0 {
		return Reminder{}, ErrNotFound
	}
	return list[0], nil
}

// SetReminderStatus muda o status de um lembrete.
func (s *Store) SetReminderStatus(ctx context.Context, id int64, status string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE reminders SET status = ? WHERE id = ?`, status, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// Reschedule volta o lembrete para pendente com um novo horário.
func (s *Store) Reschedule(ctx context.Context, id int64, due time.Time) error {
	res, err := s.db.ExecContext(ctx, `UPDATE reminders SET status = 'pending', due_at = ? WHERE id = ?`, due.Unix(), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// GetKV lê uma chave; "" se não existe.
func (s *Store) GetKV(ctx context.Context, key string) (string, error) {
	var v string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM kv WHERE key = ?`, key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return v, err
}

// SetKV grava uma chave.
func (s *Store) SetKV(ctx context.Context, key, value string) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO kv (key, value) VALUES (?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`, key, value)
	return err
}
