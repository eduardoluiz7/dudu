// Package store guarda o estado do Dudu em SQLite.
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	_ "modernc.org/sqlite" // driver SQLite sem CGO
)

// ErrNotFound indica que o registro pedido não existe.
var ErrNotFound = errors.New("não encontrado")

// Store é o acesso ao banco SQLite.
type Store struct {
	db  *sql.DB
	now func() time.Time
}

// Open abre (ou cria) o banco em path e aplica as migrações.
func Open(ctx context.Context, path string) (*Store, error) {
	dsn := "file:" + path + "?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1) // SQLite: um escritor por vez evita "database is locked"
	s := &Store{db: db, now: time.Now}
	if err := s.migrate(ctx); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

// Close fecha o banco.
func (s *Store) Close() error { return s.db.Close() }

// SetClock troca o relógio (usado em testes).
func (s *Store) SetClock(now func() time.Time) { s.now = now }

var migrations = []string{
	// 1: convites pendentes de confirmação e histórico de convites gerados.
	`CREATE TABLE pending_invites (
		id         INTEGER PRIMARY KEY AUTOINCREMENT,
		note       TEXT    NOT NULL,
		hours      INTEGER NOT NULL DEFAULT 0,
		status     TEXT    NOT NULL DEFAULT 'pending', -- pending | confirmed | cancelled | expired | failed
		created_at INTEGER NOT NULL
	);
	CREATE TABLE invites (
		id         TEXT    PRIMARY KEY,
		note       TEXT    NOT NULL,
		url        TEXT    NOT NULL,
		expires_at INTEGER NOT NULL,
		created_at INTEGER NOT NULL
	);
	CREATE INDEX invites_created_at ON invites(created_at);`,
}

func (s *Store) migrate(ctx context.Context) error {
	if _, err := s.db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS schema_version (version INTEGER NOT NULL)`); err != nil {
		return fmt.Errorf("criando schema_version: %w", err)
	}
	var version int
	if err := s.db.QueryRowContext(ctx, `SELECT COALESCE(MAX(version), 0) FROM schema_version`).Scan(&version); err != nil {
		return fmt.Errorf("lendo schema_version: %w", err)
	}
	for i := version; i < len(migrations); i++ {
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, migrations[i]); err != nil {
			tx.Rollback()
			return fmt.Errorf("migração %d: %w", i+1, err)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO schema_version (version) VALUES (?)`, i+1); err != nil {
			tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}

// PendingInvite é um pedido de convite esperando o botão de confirmação.
type PendingInvite struct {
	ID        int64
	Note      string
	Hours     int
	Status    string
	CreatedAt time.Time
}

// CreatePending registra um pedido de convite e devolve seu id.
func (s *Store) CreatePending(ctx context.Context, note string, hours int) (int64, error) {
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO pending_invites (note, hours, created_at) VALUES (?, ?, ?)`,
		note, hours, s.now().Unix())
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// ClaimPending muda o pedido de 'pending' para status, de forma atômica, e devolve o pedido.
// Se o pedido já foi usado, devolve o pedido com o status atual e claimed = false.
func (s *Store) ClaimPending(ctx context.Context, id int64, status string) (p PendingInvite, claimed bool, err error) {
	res, err := s.db.ExecContext(ctx,
		`UPDATE pending_invites SET status = ? WHERE id = ? AND status = 'pending'`, status, id)
	if err != nil {
		return PendingInvite{}, false, err
	}
	n, _ := res.RowsAffected()

	var created int64
	err = s.db.QueryRowContext(ctx,
		`SELECT id, note, hours, status, created_at FROM pending_invites WHERE id = ?`, id).
		Scan(&p.ID, &p.Note, &p.Hours, &p.Status, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return PendingInvite{}, false, ErrNotFound
	}
	if err != nil {
		return PendingInvite{}, false, err
	}
	p.CreatedAt = time.Unix(created, 0)
	return p, n == 1, nil
}

// SetPendingStatus muda o status de um pedido. Com 'pending', o pedido volta a aceitar o botão
// (por exemplo, quando a chamada ao endpoint falhou e vale tentar de novo).
func (s *Store) SetPendingStatus(ctx context.Context, id int64, status string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE pending_invites SET status = ? WHERE id = ?`, status, id)
	return err
}

// Invite é um convite já gerado, guardado como histórico.
type Invite struct {
	ID        string
	Note      string
	URL       string
	ExpiresAt time.Time
	CreatedAt time.Time
}

// SaveInvite guarda um convite gerado.
func (s *Store) SaveInvite(ctx context.Context, inv Invite) error {
	if inv.CreatedAt.IsZero() {
		inv.CreatedAt = s.now()
	}
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO invites (id, note, url, expires_at, created_at) VALUES (?, ?, ?, ?, ?)`,
		inv.ID, inv.Note, inv.URL, inv.ExpiresAt.Unix(), inv.CreatedAt.Unix())
	return err
}

// RecentInvites lista os últimos convites gerados, do mais novo para o mais antigo.
func (s *Store) RecentInvites(ctx context.Context, limit int) ([]Invite, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, note, url, expires_at, created_at FROM invites ORDER BY created_at DESC, rowid DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []Invite
	for rows.Next() {
		var inv Invite
		var exp, created int64
		if err := rows.Scan(&inv.ID, &inv.Note, &inv.URL, &exp, &created); err != nil {
			return nil, err
		}
		inv.ExpiresAt = time.Unix(exp, 0)
		inv.CreatedAt = time.Unix(created, 0)
		out = append(out, inv)
	}
	return out, rows.Err()
}
