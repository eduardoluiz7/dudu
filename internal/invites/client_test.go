package invites

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestCreateSuccess(t *testing.T) {
	var gotAuth, gotPath, gotMethod string
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth, gotPath, gotMethod = r.Header.Get("Authorization"), r.URL.Path, r.Method
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		w.WriteHeader(http.StatusCreated)
		w.Write([]byte(`{"id":"inv_1","url":"https://casamento.example/signup?invite=abc","expires_at":"2026-12-21T20:00:00Z"}`))
	}))
	defer srv.Close()

	c := NewClient(srv.URL+"/", "segredo", time.Second, nil)
	inv, err := c.Create(context.Background(), "Maria", 72)
	if err != nil {
		t.Fatal(err)
	}
	if gotMethod != http.MethodPost || gotPath != "/internal/invites" {
		t.Errorf("chamada = %s %s", gotMethod, gotPath)
	}
	if gotAuth != "Bearer segredo" {
		t.Errorf("Authorization = %q", gotAuth)
	}
	if gotBody["note"] != "Maria" || gotBody["expires_in_hours"] != float64(72) {
		t.Errorf("body = %v", gotBody)
	}
	if inv.ID != "inv_1" || inv.URL == "" || !inv.ExpiresAt.Equal(time.Date(2026, 12, 21, 20, 0, 0, 0, time.UTC)) {
		t.Errorf("invite = %+v", inv)
	}
}

func TestCreateOmitsDefaultHours(t *testing.T) {
	var raw map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&raw)
		w.WriteHeader(http.StatusCreated)
		w.Write([]byte(`{"id":"x","url":"https://x","expires_at":"2026-12-21T20:00:00Z"}`))
	}))
	defer srv.Close()

	if _, err := NewClient(srv.URL, "t", time.Second, nil).Create(context.Background(), "Ana", 0); err != nil {
		t.Fatal(err)
	}
	if _, ok := raw["expires_in_hours"]; ok {
		t.Errorf("expires_in_hours deveria ser omitido, body = %v", raw)
	}
}

func TestCreateErrors(t *testing.T) {
	cases := []struct {
		status int
		body   string
		want   error
		msg    string
	}{
		{401, `{"error":"unauthorized"}`, ErrUnauthorized, "unauthorized"},
		{400, `{"error":"expires_in_hours must be between 1 and 720"}`, ErrBadRequest, "expires_in_hours must be between 1 and 720"},
		{500, `boom`, ErrServer, "boom"},
		{502, ``, ErrServer, ""},
	}
	for _, tc := range cases {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(tc.status)
			w.Write([]byte(tc.body))
		}))
		_, err := NewClient(srv.URL, "t", time.Second, nil).Create(context.Background(), "x", 0)
		srv.Close()
		if !errors.Is(err, tc.want) {
			t.Errorf("status %d: err = %v, quer %v", tc.status, err, tc.want)
			continue
		}
		var apiErr *APIError
		if !errors.As(err, &apiErr) || apiErr.Status != tc.status || apiErr.Message != tc.msg {
			t.Errorf("status %d: APIError = %+v", tc.status, apiErr)
		}
	}
}

func TestCreateRejectsHoursOutOfRange(t *testing.T) {
	c := NewClient("http://127.0.0.1:1", "t", time.Second, nil)
	for _, h := range []int{-1, 721} {
		if _, err := c.Create(context.Background(), "x", h); err == nil {
			t.Errorf("hours=%d deveria falhar", h)
		}
	}
}

func TestCreateNetworkError(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	url := srv.URL
	srv.Close()
	if _, err := NewClient(url, "t", time.Second, nil).Create(context.Background(), "x", 0); err == nil {
		t.Fatal("esperava erro de rede")
	}
}
