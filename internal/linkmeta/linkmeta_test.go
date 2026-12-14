package linkmeta

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestKindOf(t *testing.T) {
	cases := map[string]string{
		"https://www.youtube.com/watch?v=x":  KindVideo,
		"https://youtu.be/x":                 KindVideo,
		"https://m.youtube.com/watch?v=x":    KindVideo,
		"https://www.netflix.com/title/1":    KindWatch,
		"https://globoplay.globo.com/v/1":    KindWatch,
		"https://open.spotify.com/episode/1": KindPodcast,
		"https://blog.example.com/post":      KindReading,
		"not a url %%":                       KindReading,
	}
	for in, want := range cases {
		if got := KindOf(in); got != want {
			t.Errorf("KindOf(%q) = %q, quer %q", in, got, want)
		}
	}
}

func TestExtractTitle(t *testing.T) {
	cases := map[string]string{
		`<html><head><title> Meu   artigo &amp; mais </title></head>`:        "Meu artigo & mais",
		`<meta property="og:title" content="Título OG"><title>Outro</title>`: "Título OG",
		`<meta content='Ao contrário' property='og:title'>`:                  "Ao contrário",
		`<meta property="og:title" content=""><title>Fallback</title>`:       "Fallback",
		`<p>sem título</p>`: "",
	}
	for in, want := range cases {
		if got := ExtractTitle(in); got != want {
			t.Errorf("ExtractTitle(%q) = %q, quer %q", in, got, want)
		}
	}
}

func TestFetcherTitle(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/pdf" {
			w.Header().Set("Content-Type", "application/pdf")
			w.Write([]byte("%PDF"))
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write([]byte(`<title>Olá</title>`))
	}))
	defer srv.Close()
	f := NewFetcher(time.Second)
	if got := f.Title(context.Background(), srv.URL+"/a"); got != "Olá" {
		t.Errorf("Title = %q", got)
	}
	if got := f.Title(context.Background(), srv.URL+"/pdf"); got != "" {
		t.Errorf("Title de PDF = %q", got)
	}
}
