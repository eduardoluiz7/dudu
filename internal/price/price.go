// Package price lê o preço de uma página de produto, sem IA e sem API paga.
//
// A ordem de tentativa é: dados estruturados JSON-LD (schema.org Product/Offer, usados por
// Mercado Livre, Magalu, Kabum e a maioria das lojas), metatags de preço (og/product:price,
// itemprop=price) e, por fim, o preço visível da Amazon. Sites que bloqueiam robôs
// (captcha, 403) devolvem ErrBlocked.
package price

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"math"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

var (
	// ErrNoPrice indica que a página abriu, mas não achamos um preço nela.
	ErrNoPrice = errors.New("preço não encontrado na página")
	// ErrBlocked indica que o site recusou o acesso (403, 429, captcha).
	ErrBlocked = errors.New("o site bloqueou o acesso")
)

// Product é o que se leu da página.
type Product struct {
	Title string
	// Cents é o preço em centavos.
	Cents    int64
	Currency string
}

// Fetcher busca preços.
type Fetcher struct {
	client *http.Client
}

// NewFetcher cria um Fetcher com o timeout dado.
func NewFetcher(timeout time.Duration) *Fetcher {
	return &Fetcher{client: &http.Client{Timeout: timeout}}
}

// Fetch abre a página e devolve título e preço.
func (f *Fetcher) Fetch(ctx context.Context, rawURL string) (Product, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return Product{}, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0 Safari/537.36")
	req.Header.Set("Accept", "text/html,application/xhtml+xml")
	req.Header.Set("Accept-Language", "pt-BR,pt;q=0.9")
	resp, err := f.client.Do(req)
	if err != nil {
		return Product{}, err
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == 503:
		return Product{}, ErrBlocked
	case resp.StatusCode >= 400:
		return Product{}, fmt.Errorf("a página respondeu %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return Product{}, err
	}
	p, err := Extract(string(body))
	if errors.Is(err, ErrNoPrice) && looksBlocked(string(body)) {
		return Product{}, ErrBlocked
	}
	return p, err
}

var captchaRe = regexp.MustCompile(`(?i)captcha|robot check|are you a robot|não sou um robô|acesso negado`)

func looksBlocked(page string) bool { return captchaRe.MatchString(page) }

var (
	ldJSONRe   = regexp.MustCompile(`(?is)<script[^>]+type\s*=\s*["']application/ld\+json["'][^>]*>(.*?)</script>`)
	metaTagRe  = regexp.MustCompile(`(?is)<meta\b[^>]*>`)
	attrRe     = regexp.MustCompile(`(?is)\b(property|name|itemprop|content)\s*=\s*("([^"]*)"|'([^']*)')`)
	amazonRe   = regexp.MustCompile(`(?is)id="(?:corePrice(?:Display)?_desktop|corePriceDisplay_mobile|apex_desktop)[^"]*".*?class="a-offscreen">\s*R\$\s*([\d.]+,\d{2})`)
	ogTitleRe  = regexp.MustCompile(`(?is)<meta[^>]+(?:property|name)\s*=\s*["']og:title["'][^>]*>`)
	contentRe  = regexp.MustCompile(`(?is)content\s*=\s*("([^"]*)"|'([^']*)')`)
	titleTagRe = regexp.MustCompile(`(?is)<title[^>]*>(.*?)</title>`)
	spaceRe    = regexp.MustCompile(`\s+`)
)

// Extract tira título e preço de um HTML.
func Extract(page string) (Product, error) {
	var p Product
	for _, m := range ldJSONRe.FindAllStringSubmatch(page, -1) {
		var v any
		if json.Unmarshal([]byte(strings.TrimSpace(html.UnescapeString(m[1]))), &v) != nil {
			// Alguns sites não escapam o JSON; tenta cru.
			if json.Unmarshal([]byte(strings.TrimSpace(m[1])), &v) != nil {
				continue
			}
		}
		if prod, ok := findProduct(v); ok {
			p = prod
			break
		}
	}
	if p.Cents == 0 {
		p.Cents, p.Currency = metaPrice(page)
	}
	if p.Cents == 0 {
		if m := amazonRe.FindStringSubmatch(page); m != nil {
			if c, ok := ParseAmount(m[1]); ok {
				p.Cents, p.Currency = c, "BRL"
			}
		}
	}
	if p.Title == "" {
		p.Title = pageTitle(page)
	}
	if p.Cents <= 0 {
		return Product{Title: p.Title}, ErrNoPrice
	}
	if p.Currency == "" {
		p.Currency = "BRL"
	}
	return p, nil
}

// findProduct procura um schema.org Product com oferta em qualquer lugar do JSON-LD.
func findProduct(v any) (Product, bool) {
	switch t := v.(type) {
	case []any:
		for _, e := range t {
			if p, ok := findProduct(e); ok {
				return p, true
			}
		}
	case map[string]any:
		if hasType(t, "Product") || hasType(t, "ProductGroup") {
			if c, cur, ok := offerPrice(t["offers"]); ok {
				name, _ := t["name"].(string)
				return Product{Title: clean(name), Cents: c, Currency: cur}, true
			}
		}
		for _, k := range []string{"@graph", "mainEntity", "hasVariant", "itemListElement", "item"} {
			if e, ok := t[k]; ok {
				if p, ok := findProduct(e); ok {
					return p, true
				}
			}
		}
	}
	return Product{}, false
}

func hasType(m map[string]any, want string) bool {
	switch t := m["@type"].(type) {
	case string:
		return strings.EqualFold(t, want) || strings.HasSuffix(t, "/"+want)
	case []any:
		for _, e := range t {
			if s, ok := e.(string); ok && strings.EqualFold(s, want) {
				return true
			}
		}
	}
	return false
}

// offerPrice lê Offer, AggregateOffer (lowPrice) ou uma lista de ofertas (fica com a menor).
func offerPrice(v any) (int64, string, bool) {
	switch t := v.(type) {
	case []any:
		var best int64
		var cur string
		for _, e := range t {
			if c, cu, ok := offerPrice(e); ok && (best == 0 || c < best) {
				best, cur = c, cu
			}
		}
		return best, cur, best > 0
	case map[string]any:
		cur, _ := t["priceCurrency"].(string)
		for _, k := range []string{"price", "lowPrice"} {
			if c, ok := jsonAmount(t[k]); ok {
				return c, cur, true
			}
		}
		if spec, ok := t["priceSpecification"]; ok {
			if m, ok := spec.(map[string]any); ok {
				if c, ok := jsonAmount(m["price"]); ok {
					if cu, _ := m["priceCurrency"].(string); cu != "" {
						cur = cu
					}
					return c, cur, true
				}
			}
			if l, ok := spec.([]any); ok && len(l) > 0 {
				return offerPrice(map[string]any{"priceSpecification": l[0], "priceCurrency": cur})
			}
		}
		if o, ok := t["offers"]; ok {
			return offerPrice(o)
		}
	}
	return 0, "", false
}

// jsonAmount aceita número (199.9) ou texto ("199.90", "1.299,90").
func jsonAmount(v any) (int64, bool) {
	switch t := v.(type) {
	case float64:
		if t <= 0 {
			return 0, false
		}
		return int64(math.Round(t * 100)), true
	case string:
		return ParseAmount(t)
	}
	return 0, false
}

func metaPrice(page string) (int64, string) {
	var cents int64
	var cur string
	for _, tag := range metaTagRe.FindAllString(page, -1) {
		var key, content string
		for _, a := range attrRe.FindAllStringSubmatch(tag, -1) {
			val := a[3] + a[4]
			if strings.EqualFold(a[1], "content") {
				content = val
			} else {
				key = strings.ToLower(val)
			}
		}
		switch key {
		case "product:price:amount", "og:price:amount", "price":
			if cents == 0 {
				if c, ok := ParseAmount(content); ok {
					cents = c
				}
			}
		case "product:price:currency", "og:price:currency", "pricecurrency":
			cur = content
		}
	}
	return cents, cur
}

var amountRe = regexp.MustCompile(`\d[\d.,]*`)

// ParseAmount lê um valor em reais e devolve centavos. Aceita "300", "299,90", "R$ 1.299,90",
// "1299.90" e "1,299.90". Um único ponto seguido de 3 dígitos ("1.299") é milhar.
func ParseAmount(s string) (int64, bool) {
	m := amountRe.FindString(s)
	if m == "" {
		return 0, false
	}
	m = strings.TrimRight(m, ".,")
	lastDot, lastComma := strings.LastIndex(m, "."), strings.LastIndex(m, ",")
	var intPart, frac string
	switch {
	case lastDot >= 0 && lastComma >= 0:
		sep := max(lastDot, lastComma)
		intPart, frac = m[:sep], m[sep+1:]
	case lastComma >= 0:
		if strings.Count(m, ",") == 1 && len(m)-lastComma-1 != 3 {
			intPart, frac = m[:lastComma], m[lastComma+1:]
		} else {
			intPart = m
		}
	case lastDot >= 0:
		if strings.Count(m, ".") == 1 && len(m)-lastDot-1 != 3 {
			intPart, frac = m[:lastDot], m[lastDot+1:]
		} else {
			intPart = m
		}
	default:
		intPart = m
	}
	intPart = strings.NewReplacer(".", "", ",", "").Replace(intPart)
	if len(frac) > 2 {
		frac = frac[:2]
	}
	for len(frac) < 2 {
		frac += "0"
	}
	n, err := strconv.ParseInt(intPart+frac, 10, 64)
	if err != nil || n <= 0 {
		return 0, false
	}
	return n, true
}

// Format mostra centavos como "R$ 1.299,90".
func Format(cents int64) string {
	reais := strconv.FormatInt(cents/100, 10)
	var b strings.Builder
	for i, r := range reais {
		if i > 0 && (len(reais)-i)%3 == 0 {
			b.WriteByte('.')
		}
		b.WriteRune(r)
	}
	return fmt.Sprintf("R$ %s,%02d", b.String(), cents%100)
}

func pageTitle(page string) string {
	if m := ogTitleRe.FindString(page); m != "" {
		if c := contentRe.FindStringSubmatch(m); c != nil {
			if t := clean(c[2] + c[3]); t != "" {
				return t
			}
		}
	}
	if m := titleTagRe.FindStringSubmatch(page); m != nil {
		return clean(m[1])
	}
	return ""
}

func clean(s string) string {
	s = strings.TrimSpace(spaceRe.ReplaceAllString(html.UnescapeString(s), " "))
	s = strings.ToValidUTF8(s, "")
	if utf8.RuneCountInString(s) > 120 {
		s = string([]rune(s)[:120]) + "…"
	}
	return s
}
