package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// Parcel é uma encomenda rastreada.
type Parcel struct {
	ID           int64
	Code         string
	Label        string
	Carrier      string
	LastEventKey string
	LastEvent    string
	LastEventAt  time.Time
	Status       string
	FailCount    int
	NextCheckAt  time.Time
	CreatedAt    time.Time
}

const parcelCols = `id, code, label, carrier, last_event_key, last_event, last_event_at, status, fail_count, next_check_at, created_at`

func scanParcel(sc interface{ Scan(...any) error }) (Parcel, error) {
	var p Parcel
	var evAt, next, created int64
	if err := sc.Scan(&p.ID, &p.Code, &p.Label, &p.Carrier, &p.LastEventKey, &p.LastEvent, &evAt,
		&p.Status, &p.FailCount, &next, &created); err != nil {
		return Parcel{}, err
	}
	if evAt > 0 {
		p.LastEventAt = time.Unix(evAt, 0)
	}
	p.NextCheckAt, p.CreatedAt = time.Unix(next, 0), time.Unix(created, 0)
	return p, nil
}

// ActiveParcelByCode devolve a encomenda ativa com esse código.
func (s *Store) ActiveParcelByCode(ctx context.Context, code string) (Parcel, error) {
	p, err := scanParcel(s.db.QueryRowContext(ctx, `SELECT `+parcelCols+` FROM parcels WHERE code = ? AND status = 'active'`, code))
	if errors.Is(err, sql.ErrNoRows) {
		return Parcel{}, ErrNotFound
	}
	return p, err
}

// AddParcel salva uma encomenda nova.
func (s *Store) AddParcel(ctx context.Context, p Parcel) (int64, error) {
	var evAt int64
	if !p.LastEventAt.IsZero() {
		evAt = p.LastEventAt.Unix()
	}
	status := p.Status
	if status == "" {
		status = "active"
	}
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO parcels (code, label, carrier, last_event_key, last_event, last_event_at, status, next_check_at, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		p.Code, p.Label, p.Carrier, p.LastEventKey, p.LastEvent, evAt, status, p.NextCheckAt.Unix(), s.now().Unix())
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// GetParcel lê uma encomenda.
func (s *Store) GetParcel(ctx context.Context, id int64) (Parcel, error) {
	p, err := scanParcel(s.db.QueryRowContext(ctx, `SELECT `+parcelCols+` FROM parcels WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Parcel{}, ErrNotFound
	}
	return p, err
}

func (s *Store) queryParcels(ctx context.Context, q string, args ...any) ([]Parcel, error) {
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Parcel
	for rows.Next() {
		p, err := scanParcel(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// RecentParcels lista as encomendas ativas e as entregues nos últimos dias.
func (s *Store) RecentParcels(ctx context.Context, deliveredSince time.Time) ([]Parcel, error) {
	return s.queryParcels(ctx,
		`SELECT `+parcelCols+` FROM parcels WHERE status = 'active' OR (status = 'delivered' AND last_event_at >= ?) ORDER BY id`,
		deliveredSince.Unix())
}

// DueParcels lista as encomendas ativas cuja próxima checagem já venceu.
func (s *Store) DueParcels(ctx context.Context, now time.Time, limit int) ([]Parcel, error) {
	return s.queryParcels(ctx,
		`SELECT `+parcelCols+` FROM parcels WHERE status = 'active' AND next_check_at <= ? ORDER BY next_check_at, id LIMIT ?`,
		now.Unix(), limit)
}

// UpdateParcel grava o resultado de uma checagem.
func (s *Store) UpdateParcel(ctx context.Context, p Parcel) error {
	var evAt int64
	if !p.LastEventAt.IsZero() {
		evAt = p.LastEventAt.Unix()
	}
	_, err := s.db.ExecContext(ctx,
		`UPDATE parcels SET label = ?, carrier = ?, last_event_key = ?, last_event = ?, last_event_at = ?, status = ?,
		 fail_count = ?, next_check_at = ? WHERE id = ?`,
		p.Label, p.Carrier, p.LastEventKey, p.LastEvent, evAt, p.Status, p.FailCount, p.NextCheckAt.Unix(), p.ID)
	return err
}

// StopParcel para de acompanhar uma encomenda ativa.
func (s *Store) StopParcel(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, `UPDATE parcels SET status = 'stopped' WHERE id = ? AND status = 'active'`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}
