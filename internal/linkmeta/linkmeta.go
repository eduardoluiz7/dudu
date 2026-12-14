// Package linkmeta descobre o título e o tipo de um link, sem IA: lê o <title> ou og:title da página.
package linkmeta

import (
	"context"
	"html"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

// Tipos de item.
const (
	KindReading = "leitura"
	KindVideo   = "video"
	KindWatch   = "assistir"
	KindPodcast = "podcast"
)

// Kinds lista os tipos aceitos como filtro.
var Kinds = []string{KindReading, KindVideo, KindWatch, KindPodcast}

var hostKinds = map[string]string{
	"youtube.com": KindVideo, "youtu.be": KindVideo, "vimeo.com": KindVideo, "tiktok.com": KindVideo,
	"twitch.tv": KindVideo, "instagram.com": KindVideo,
	"netflix.com": KindWatch, "primevideo.com": KindWatch, "disneyplus.com": KindWatch, "max.com": KindWatch,
	"globoplay.globo.com": KindWatch, "tv.apple.com": KindWatch, "imdb.com": KindWatch, "letterboxd.com": KindWatch,
	"filmow.com": KindWatch, "justwatch.com": KindWatch, "crunchyroll.com": KindWatch, "paramountplus.com": KindWatch,
	"open.spotify.com": KindPodcast, "podcasts.apple.com": KindPodcast, "deezer.com": KindPodcast,
}

// KindOf adivinha o tipo pelo domínio. Na dúvida, é leitura.
func KindOf(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return KindReading
	}
	host := strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.")
	host = strings.TrimPrefix(host, "m.")
	for h := host; h != ""; {
		if k, ok := hostKinds[h]; ok {
			return k
		}
		_, rest, found := strings.Cut(h, ".")
		if !found {
			break
		}
		h = rest
	}
	return KindReading
}

// Fetcher busca títulos de páginas.
type Fetcher struct {
	client *http.Client
}

// NewFetcher cria um Fetcher com o timeout dado.
func NewFetcher(timeout time.Duration) *Fetcher {
	return &Fetcher{client: &http.Client{Timeout: timeout}}
}

var (
	ogTitleRe = regexp.MustCompile(`(?is)<meta[^>]+(?:property|name)\s*=\s*["'](?:og:title|twitter:title)["'][^>]*>`)
	contentRe = regexp.MustCompile(`(?is)content\s*=\s*("([^"]*)"|'([^']*)')`)
	titleRe   = regexp.MustCompile(`(?is)<title[^>]*>(.*?)</title>`)
	spaceRe   = regexp.MustCompile(`\s+`)
)

// Title devolve o título da página, ou "" se não conseguir.
func (f *Fetcher) Title(ctx context.Context, rawURL string) string {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return ""
	}
	// Alguns sites só mandam og:title para "robôs de preview", como o do próprio Telegram.
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; TelegramBot (like TwitterBot)) DuduBot/1.0")
	req.Header.Set("Accept", "text/html,application/xhtml+xml")
	req.Header.Set("Accept-Language", "pt-BR,pt;q=0.9,en;q=0.8")
	resp, err := f.client.Do(req)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 || !strings.Contains(strings.ToLower(resp.Header.Get("Content-Type")), "html") {
		return ""
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 512<<10))
	return ExtractTitle(string(body))
}

// ExtractTitle tira og:title (preferido) ou <title> de um HTML.
func ExtractTitle(page string) string {
	if m := ogTitleRe.FindString(page); m != "" {
		if c := contentRe.FindStringSubmatch(m); c != nil {
			if t := clean(c[2] + c[3]); t != "" {
				return t
			}
		}
	}
	if m := titleRe.FindStringSubmatch(page); m != nil {
		return clean(m[1])
	}
	return ""
}

func clean(s string) string {
	s = strings.TrimSpace(spaceRe.ReplaceAllString(html.UnescapeString(s), " "))
	if !utf8.ValidString(s) {
		s = strings.ToValidUTF8(s, "")
	}
	if utf8.RuneCountInString(s) > 200 {
		s = string([]rune(s)[:200]) + "…"
	}
	return s
}
