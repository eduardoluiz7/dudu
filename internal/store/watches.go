package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// PriceWatch é um produto com alerta de preço.
type PriceWatch struct {
	ID            int64
	URL           string
	Title         string
	TargetCents   int64
	InitialCents  int64
	LastCents     int64
	LowestCents   int64
	AlertedCents  int64
	Status        string
	FailCount     int
	NextCheckAt   time.Time
	LastCheckedAt time.Time
	CreatedAt     time.Time
}

const watchCols = `id, url, title, target_cents, initial_cents, last_cents, lowest_cents, alerted_cents, status, fail_count, next_check_at, last_checked_at, created_at`

func scanWatch(sc interface{ Scan(...any) error }) (PriceWatch, error) {
	var w PriceWatch
	var next, checked, created int64
	if err := sc.Scan(&w.ID, &w.URL, &w.Title, &w.TargetCents, &w.InitialCents, &w.LastCents, &w.LowestCents,
		&w.AlertedCents, &w.Status, &w.FailCount, &next, &checked, &created); err != nil {
		return PriceWatch{}, err
	}
	w.NextCheckAt, w.LastCheckedAt, w.CreatedAt = time.Unix(next, 0), time.Unix(checked, 0), time.Unix(created, 0)
	return w, nil
}

// AddWatch cria um alerta. Se a URL já tem alerta ativo, atualiza o alvo e devolve existed = true.
func (s *Store) AddWatch(ctx context.Context, w PriceWatch) (id int64, existed bool, err error) {
	now := s.now().Unix()
	err = s.db.QueryRowContext(ctx, `SELECT id FROM price_watches WHERE url = ? AND status = 'active'`, w.URL).Scan(&id)
	if err == nil {
		_, err = s.db.ExecContext(ctx,
			`UPDATE price_watches SET target_cents = ?, alerted_cents = 0, title = ?, last_cents = ?,
			 lowest_cents = MIN(lowest_cents, ?), last_checked_at = ?, next_check_at = ?, fail_count = 0 WHERE id = ?`,
			w.TargetCents, w.Title, w.LastCents, w.LastCents, now, w.NextCheckAt.Unix(), id)
		return id, true, err
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return 0, false, err
	}
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO price_watches (url, title, target_cents, initial_cents, last_cents, lowest_cents, alerted_cents,
		 next_check_at, last_checked_at, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		w.URL, w.Title, w.TargetCents, w.LastCents, w.LastCents, w.LastCents, w.AlertedCents, w.NextCheckAt.Unix(), now, now)
	if err != nil {
		return 0, false, err
	}
	id, err = res.LastInsertId()
	return id, false, err
}

// GetWatch lê um alerta.
func (s *Store) GetWatch(ctx context.Context, id int64) (PriceWatch, error) {
	w, err := scanWatch(s.db.QueryRowContext(ctx, `SELECT `+watchCols+` FROM price_watches WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return PriceWatch{}, ErrNotFound
	}
	return w, err
}

func (s *Store) queryWatches(ctx context.Context, q string, args ...any) ([]PriceWatch, error) {
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []PriceWatch
	for rows.Next() {
		w, err := scanWatch(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

// ActiveWatches lista os alertas ativos, do mais antigo para o mais novo.
func (s *Store) ActiveWatches(ctx context.Context) ([]PriceWatch, error) {
	return s.queryWatches(ctx, `SELECT `+watchCols+` FROM price_watches WHERE status = 'active' ORDER BY id`)
}

// DueWatches lista os alertas ativos cuja próxima checagem já venceu.
func (s *Store) DueWatches(ctx context.Context, now time.Time, limit int) ([]PriceWatch, error) {
	return s.queryWatches(ctx,
		`SELECT `+watchCols+` FROM price_watches WHERE status = 'active' AND next_check_at <= ? ORDER BY next_check_at, id LIMIT ?`,
		now.Unix(), limit)
}

// UpdateWatchCheck grava o resultado de uma checagem.
func (s *Store) UpdateWatchCheck(ctx context.Context, w PriceWatch) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE price_watches SET title = ?, last_cents = ?, lowest_cents = ?, alerted_cents = ?, fail_count = ?,
		 next_check_at = ?, last_checked_at = ? WHERE id = ?`,
		w.Title, w.LastCents, w.LowestCents, w.AlertedCents, w.FailCount, w.NextCheckAt.Unix(), w.LastCheckedAt.Unix(), w.ID)
	return err
}

// StopWatch desliga um alerta.
func (s *Store) StopWatch(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, `UPDATE price_watches SET status = 'stopped' WHERE id = ? AND status = 'active'`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}
