package price

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestParseAmount(t *testing.T) {
	cases := map[string]int64{
		"300":          30000,
		"299,90":       29990,
		"R$ 1.299,90":  129990,
		"1299.90":      129990,
		"1,299.90":     129990,
		"1.299":        129900,
		"199.9":        19990,
		"R$300":        30000,
		"2.499.000,00": 249900000,
		"12,5":         1250,
	}
	for in, want := range cases {
		if got, ok := ParseAmount(in); !ok || got != want {
			t.Errorf("ParseAmount(%q) = %d, %v; quero %d", in, got, ok, want)
		}
	}
	for _, in := range []string{"", "abc", "0", "R$"} {
		if _, ok := ParseAmount(in); ok {
			t.Errorf("ParseAmount(%q) deveria falhar", in)
		}
	}
}

func TestFormat(t *testing.T) {
	cases := map[int64]string{5: "R$ 0,05", 29990: "R$ 299,90", 129990: "R$ 1.299,90", 100000000: "R$ 1.000.000,00"}
	for in, want := range cases {
		if got := Format(in); got != want {
			t.Errorf("Format(%d) = %q; quero %q", in, got, want)
		}
	}
}

func TestExtract(t *testing.T) {
	cases := []struct {
		name, page string
		cents      int64
		title      string
	}{
		{"jsonld simples", `<html><head><title>Loja</title><script type="application/ld+json">
			{"@context":"https://schema.org","@type":"Product","name":"Fone Bluetooth X","offers":{"@type":"Offer","price":"249.90","priceCurrency":"BRL"}}
			</script></head></html>`, 24990, "Fone Bluetooth X"},
		{"jsonld graph e número", `<script type="application/ld+json">{"@graph":[{"@type":"BreadcrumbList"},{"@type":["Product"],"name":"Air Fryer","offers":[{"price":399},{"price":379.5}]}]}</script>`, 37950, "Air Fryer"},
		{"aggregate offer", `<script type='application/ld+json'>[{"@type":"Product","name":"TV","offers":{"@type":"AggregateOffer","lowPrice":"1.999,00"}}]</script>`, 199900, "TV"},
		{"metatags", `<meta property="og:title" content="Cafeteira"><meta property="product:price:amount" content="189.00"><meta property="product:price:currency" content="BRL">`, 18900, "Cafeteira"},
		{"itemprop", `<title>Livro</title><meta itemprop="price" content="59,90">`, 5990, "Livro"},
		{"amazon", `<title>Echo Dot</title><div id="corePriceDisplay_desktop_feature_div"><span class="a-price"><span class="a-offscreen">R$ 1.234,56</span></span></div>`, 123456, "Echo Dot"},
	}
	for _, c := range cases {
		p, err := Extract(c.page)
		if err != nil || p.Cents != c.cents || p.Title != c.title {
			t.Errorf("%s: %+v, %v; quero %d %q", c.name, p, err, c.cents, c.title)
		}
	}
	if _, err := Extract(`<title>Sem preço</title>`); !errors.Is(err, ErrNoPrice) {
		t.Errorf("sem preço: err = %v", err)
	}
}

func TestFetch(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/ok", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`<meta property="og:title" content="Produto"><meta property="og:price:amount" content="10.00">`))
	})
	mux.HandleFunc("/403", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(403) })
	mux.HandleFunc("/captcha", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`<title>Robot Check</title> digite os caracteres do captcha`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	f := NewFetcher(2 * time.Second)
	ctx := context.Background()
	if p, err := f.Fetch(ctx, srv.URL+"/ok"); err != nil || p.Cents != 1000 {
		t.Errorf("ok: %+v %v", p, err)
	}
	if _, err := f.Fetch(ctx, srv.URL+"/403"); !errors.Is(err, ErrBlocked) {
		t.Errorf("403: %v", err)
	}
	if _, err := f.Fetch(ctx, srv.URL+"/captcha"); !errors.Is(err, ErrBlocked) {
		t.Errorf("captcha: %v", err)
	}
}
