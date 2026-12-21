package store

import (
	"context"
	"time"
)

// chatKeep é por quanto tempo o histórico da conversa fica guardado.
const chatKeep = 7 * 24 * time.Hour

// ChatMessage é uma mensagem do histórico da conversa com a IA.
type ChatMessage struct {
	Role      string
	Content   string
	CreatedAt time.Time
}

// AddChat guarda uma mensagem da conversa e apaga as que passaram de 7 dias.
func (s *Store) AddChat(ctx context.Context, role, content string) error {
	now := s.now()
	if _, err := s.db.ExecContext(ctx,
		`INSERT INTO chat_messages (role, content, created_at) VALUES (?, ?, ?)`,
		role, content, now.Unix()); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM chat_messages WHERE created_at < ?`, now.Add(-chatKeep).Unix())
	return err
}

// ChatHistory devolve até limit mensagens desde since, da mais antiga para a mais nova.
func (s *Store) ChatHistory(ctx context.Context, since time.Time, limit int) ([]ChatMessage, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT role, content, created_at FROM (
			SELECT id, role, content, created_at FROM chat_messages
			WHERE created_at >= ? ORDER BY id DESC LIMIT ?
		) ORDER BY id`, since.Unix(), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ChatMessage
	for rows.Next() {
		var m ChatMessage
		var created int64
		if err := rows.Scan(&m.Role, &m.Content, &created); err != nil {
			return nil, err
		}
		m.CreatedAt = time.Unix(created, 0)
		out = append(out, m)
	}
	return out, rows.Err()
}

// ClearChat apaga todo o histórico da conversa.
func (s *Store) ClearChat(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM chat_messages`)
	return err
}
