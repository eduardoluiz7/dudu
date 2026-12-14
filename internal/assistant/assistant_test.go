package assistant

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/eduardoluiz7/dudu/internal/invites"
	"github.com/eduardoluiz7/dudu/internal/store"
)

// fakeInviteAPI imita POST /internal/invites do app de casamentos.
type fakeInviteAPI struct {
	status   atomic.Int32
	calls    atomic.Int32
	lastNote atomic.Value
	lastHrs  atomic.Int32
}

func (f *fakeInviteAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.calls.Add(1)
	if r.Header.Get("Authorization") != "Bearer segredo" {
		w.WriteHeader(http.StatusUnauthorized)
		w.Write([]byte(`{"error":"unauthorized"}`))
		return
	}
	var body struct {
		Note  string `json:"note"`
		Hours int    `json:"expires_in_hours"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	f.lastNote.Store(body.Note)
	f.lastHrs.Store(int32(body.Hours))
	if s := f.status.Load(); s != 0 {
		w.WriteHeader(int(s))
		w.Write([]byte(`{"error":"falha simulada"}`))
		return
	}
	w.WriteHeader(http.StatusCreated)
	w.Write([]byte(`{"id":"inv_123","url":"https://casamento.example/cadastro?convite=abc","expires_at":"2026-12-21T20:00:00Z"}`))
}

type env struct {
	a     *Assistant
	api   *fakeInviteAPI
	now   *time.Time
	store *store.Store
}

func setup(t *testing.T, token string) *env {
	t.Helper()
	ctx := context.Background()
	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "dudu.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })

	api := &fakeInviteAPI{}
	srv := httptest.NewServer(api)
	t.Cleanup(srv.Close)

	now := time.Date(2026, 12, 14, 20, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	st.SetClock(clock)

	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	a := New(st, invites.NewClient(srv.URL, token, time.Second, nil), log, time.UTC)
	a.SetClock(clock)
	return &env{a: a, api: api, now: &now, store: st}
}

func confirmData(t *testing.T, r Reply) string {
	t.Helper()
	if len(r.Buttons) == 0 || len(r.Buttons[0]) < 2 {
		t.Fatalf("esperava botões, reply = %+v", r)
	}
	if !strings.HasPrefix(r.Buttons[0][0].Data, cbInviteConfirm) {
		t.Fatalf("primeiro botão não é confirmar: %+v", r.Buttons[0][0])
	}
	return r.Buttons[0][0].Data
}

func TestInviteHappyPath(t *testing.T) {
	e := setup(t, "segredo")
	ctx := context.Background()

	r := e.a.HandleCommand(ctx, "convite", "Maria Souza 3d")
	if !strings.Contains(r.Text, "Maria Souza") || !strings.Contains(r.Text, "3 dias") {
		t.Errorf("pergunta = %q", r.Text)
	}
	if e.api.calls.Load() != 0 {
		t.Fatal("não deveria chamar a API antes da confirmação")
	}

	data := confirmData(t, r)
	r = e.a.HandleCallback(ctx, data)
	if !strings.Contains(r.Text, "https://casamento.example/cadastro?convite=abc") {
		t.Errorf("resposta sem link: %q", r.Text)
	}
	if got := e.api.lastNote.Load(); got != "Maria Souza" {
		t.Errorf("note enviada = %v", got)
	}
	if got := e.api.lastHrs.Load(); got != 72 {
		t.Errorf("horas enviadas = %d", got)
	}

	// Segundo toque no mesmo botão não gera outro convite.
	r = e.a.HandleCallback(ctx, data)
	if e.api.calls.Load() != 1 || r.Text != "" {
		t.Errorf("toque repetido: calls=%d reply=%+v", e.api.calls.Load(), r)
	}

	r = e.a.HandleCommand(ctx, "convites", "")
	if !strings.Contains(r.Text, "Maria Souza") {
		t.Errorf("/convites = %q", r.Text)
	}
}

func TestInviteCancel(t *testing.T) {
	e := setup(t, "segredo")
	ctx := context.Background()
	r := e.a.HandleCommand(ctx, "convite", "João")
	cancel := r.Buttons[0][1].Data
	r = e.a.HandleCallback(ctx, cancel)
	if !strings.Contains(r.Text, "cancelado") {
		t.Errorf("cancelar = %q", r.Text)
	}
	r = e.a.HandleCallback(ctx, strings.Replace(cancel, cbInviteCancel, cbInviteConfirm, 1))
	if e.api.calls.Load() != 0 {
		t.Error("confirmar depois de cancelar não deveria chamar a API")
	}
}

func TestInviteExpiredConfirmation(t *testing.T) {
	e := setup(t, "segredo")
	ctx := context.Background()
	data := confirmData(t, e.a.HandleCommand(ctx, "convite", "Ana"))
	*e.now = e.now.Add(PendingTTL + time.Minute)
	r := e.a.HandleCallback(ctx, data)
	if !strings.Contains(r.Text, "expirou") || e.api.calls.Load() != 0 {
		t.Errorf("reply = %q calls = %d", r.Text, e.api.calls.Load())
	}
}

func TestInviteUnauthorized(t *testing.T) {
	e := setup(t, "errado")
	ctx := context.Background()
	data := confirmData(t, e.a.HandleCommand(ctx, "convite", "Ana"))
	r := e.a.HandleCallback(ctx, data)
	if !strings.Contains(r.Text, "401") || len(r.Buttons) != 0 {
		t.Errorf("reply = %+v", r)
	}
}

func TestInviteBadRequest(t *testing.T) {
	e := setup(t, "segredo")
	e.api.status.Store(400)
	ctx := context.Background()
	data := confirmData(t, e.a.HandleCommand(ctx, "convite", "Ana"))
	r := e.a.HandleCallback(ctx, data)
	if !strings.Contains(r.Text, "falha simulada") || len(r.Buttons) != 0 {
		t.Errorf("reply = %+v", r)
	}
}

func TestInviteServerErrorAllowsRetry(t *testing.T) {
	e := setup(t, "segredo")
	e.api.status.Store(500)
	ctx := context.Background()
	data := confirmData(t, e.a.HandleCommand(ctx, "convite", "Ana"))

	r := e.a.HandleCallback(ctx, data)
	retry := confirmData(t, r)
	if retry != data {
		t.Errorf("retry = %q, quer %q", retry, data)
	}

	e.api.status.Store(0)
	r = e.a.HandleCallback(ctx, retry)
	if !strings.Contains(r.Text, "https://") || e.api.calls.Load() != 2 {
		t.Errorf("retry reply = %q calls = %d", r.Text, e.api.calls.Load())
	}
}

func TestParseInviteArgs(t *testing.T) {
	cases := []struct {
		in    string
		note  string
		hours int
		err   bool
	}{
		{"Maria", "Maria", 0, false},
		{"Maria Souza", "Maria Souza", 0, false},
		{"Maria 72h", "Maria", 72, false},
		{"Maria 30d", "Maria", 720, false},
		{"Maria 31d", "", 0, true},
		{"Maria 0h", "", 0, true},
		{"3d", "3d", 0, false}, // só a validade vira o nome
		{"", "", 0, true},
		{strings.Repeat("a", 101), "", 0, true},
	}
	for _, c := range cases {
		note, hours, err := parseInviteArgs(c.in)
		if (err != nil) != c.err || note != c.note || hours != c.hours {
			t.Errorf("parseInviteArgs(%q) = %q, %d, %v", c.in, note, hours, err)
		}
	}
}

func TestUnknownCommandAndText(t *testing.T) {
	e := setup(t, "segredo")
	ctx := context.Background()
	if r := e.a.HandleCommand(ctx, "xyz", ""); !strings.Contains(r.Text, "/ajuda") {
		t.Errorf("comando desconhecido = %q", r.Text)
	}
	if r := e.a.HandleText(ctx, "oi"); !strings.Contains(r.Text, "/ajuda") {
		t.Errorf("texto = %q", r.Text)
	}
	if r := e.a.HandleCommand(ctx, "convites", ""); !strings.Contains(r.Text, "Nenhum") {
		t.Errorf("/convites vazio = %q", r.Text)
	}
}
