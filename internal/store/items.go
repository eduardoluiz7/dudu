package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

// Item é algo salvo para ver/ler depois.
type Item struct {
	ID        int64
	URL       string
	Title     string
	Kind      string
	Tags      []string
	Done      bool
	CreatedAt time.Time
}

func joinTags(tags []string) string {
	if len(tags) == 0 {
		return ""
	}
	return " " + strings.Join(tags, " ") + " "
}

// AddItem salva um item e devolve seu id. Se a URL já está na fila (não feita), devolve o existente.
func (s *Store) AddItem(ctx context.Context, it Item) (id int64, existed bool, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT id FROM items WHERE url = ? AND done = 0`, it.URL).Scan(&id)
	if err == nil {
		return id, true, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return 0, false, err
	}
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO items (url, title, kind, tags, created_at) VALUES (?, ?, ?, ?, ?)`,
		it.URL, it.Title, it.Kind, joinTags(it.Tags), s.now().Unix())
	if err != nil {
		return 0, false, err
	}
	id, err = res.LastInsertId()
	return id, false, err
}

const itemCols = `id, url, title, kind, tags, done, created_at`

func scanItem(sc interface{ Scan(...any) error }) (Item, error) {
	var it Item
	var tags string
	var created int64
	if err := sc.Scan(&it.ID, &it.URL, &it.Title, &it.Kind, &tags, &it.Done, &created); err != nil {
		return Item{}, err
	}
	it.Tags = strings.Fields(tags)
	it.CreatedAt = time.Unix(created, 0)
	return it, nil
}

// ItemFilter restringe a lista. Campos vazios não filtram.
type ItemFilter struct {
	Kind string
	Tag  string
}

func (f ItemFilter) where() (string, []any) {
	q, args := ` WHERE done = 0`, []any{}
	if f.Kind != "" {
		q += ` AND kind = ?`
		args = append(args, f.Kind)
	}
	if f.Tag != "" {
		q += ` AND tags LIKE ?`
		args = append(args, "% "+f.Tag+" %")
	}
	return q, args
}

// PendingItems lista os itens ainda não feitos, do mais antigo para o mais novo.
func (s *Store) PendingItems(ctx context.Context, f ItemFilter, limit int) (items []Item, total int, err error) {
	where, args := f.where()
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM items`+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+itemCols+` FROM items`+where+` ORDER BY created_at, id LIMIT ?`, append(args, limit)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	for rows.Next() {
		it, err := scanItem(rows)
		if err != nil {
			return nil, 0, err
		}
		items = append(items, it)
	}
	return items, total, rows.Err()
}

// RandomItem sorteia um item não feito, opcionalmente diferente de exclude.
func (s *Store) RandomItem(ctx context.Context, f ItemFilter, exclude int64) (Item, error) {
	where, args := f.where()
	where += ` AND id != ?`
	args = append(args, exclude)
	it, err := scanItem(s.db.QueryRowContext(ctx, `SELECT `+itemCols+` FROM items`+where+` ORDER BY RANDOM() LIMIT 1`, args...))
	if errors.Is(err, sql.ErrNoRows) {
		return Item{}, ErrNotFound
	}
	return it, err
}

// GetItem lê um item.
func (s *Store) GetItem(ctx context.Context, id int64) (Item, error) {
	it, err := scanItem(s.db.QueryRowContext(ctx, `SELECT `+itemCols+` FROM items WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Item{}, ErrNotFound
	}
	return it, err
}

// MarkItemDone marca um item como visto/lido.
func (s *Store) MarkItemDone(ctx context.Context, id int64) (Item, error) {
	it, err := s.GetItem(ctx, id)
	if err != nil {
		return Item{}, err
	}
	_, err = s.db.ExecContext(ctx, `UPDATE items SET done = 1, done_at = ? WHERE id = ?`, s.now().Unix(), id)
	it.Done = true
	return it, err
}

// DeleteItem apaga um item.
func (s *Store) DeleteItem(ctx context.Context, id int64) (Item, error) {
	it, err := s.GetItem(ctx, id)
	if err != nil {
		return Item{}, err
	}
	_, err = s.db.ExecContext(ctx, `DELETE FROM items WHERE id = ?`, id)
	return it, err
}

// CountDoneSince conta quantos itens foram marcados como feitos desde t.
func (s *Store) CountDoneSince(ctx context.Context, t time.Time) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM items WHERE done = 1 AND done_at >= ?`, t.Unix()).Scan(&n)
	return n, err
}
