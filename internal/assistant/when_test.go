package assistant

import (
	"testing"
	"time"
)

func TestParseWhen(t *testing.T) {
	loc := time.FixedZone("BRT", -3*3600)
	// Segunda-feira, 14/12/2026, 17:50 em Brasília.
	now := time.Date(2026, 12, 14, 17, 50, 0, 0, loc)
	at := func(mo time.Month, d, h, m int) time.Time { return time.Date(2026, mo, d, h, m, 0, 0, loc) }

	cases := []struct {
		in   string
		when time.Time
		text string
	}{
		{"10min tirar o bolo", now.Add(10 * time.Minute), "tirar o bolo"},
		{"em 2h ver forno", now.Add(2 * time.Hour), "ver forno"},
		{"em 2 horas ligar pro buffet", now.Add(2 * time.Hour), "ligar pro buffet"},
		{"daqui a 3 dias pagar fotógrafo", now.Add(72 * time.Hour), "pagar fotógrafo"},
		{"18h reunião", at(12, 14, 18, 0), "reunião"},
		{"17:30 algo", at(12, 15, 17, 30), "algo"},
		{"hoje 21:15 ver jogo", at(12, 14, 21, 15), "ver jogo"},
		{"amanhã 9h de pagar o buffet", at(12, 15, 9, 0), "pagar o buffet"},
		{"amanha às 14h30 dentista", at(12, 15, 14, 30), "dentista"},
		{"amanhã comprar pão", at(12, 15, 9, 0), "comprar pão"},
		{"depois de amanhã 10h x", at(12, 16, 10, 0), "x"},
		{"sexta 10h prova do terno", at(12, 18, 10, 0), "prova do terno"},
		{"seg 9h toda semana", at(12, 21, 9, 0), "toda semana"},
		{"na quinta às 8h buscar convites", at(12, 17, 8, 0), "buscar convites"},
		{"domingo almoço", at(12, 20, 9, 0), "almoço"},
		{"segunda 18h hoje ainda", at(12, 14, 18, 0), "hoje ainda"},
		{"20/12 cartório", at(12, 20, 9, 0), "cartório"},
		{"20/12 14:00 cartório", at(12, 20, 14, 0), "cartório"},
		{"05/01 renovar", time.Date(2027, 1, 5, 9, 0, 0, 0, loc), "renovar"},
		{"10/02/2027 15h viagem", time.Date(2027, 2, 10, 15, 0, 0, 0, loc), "viagem"},
	}
	for _, c := range cases {
		when, text, ok := parseWhen(c.in, now, loc)
		if !ok || !when.Equal(c.when) || text != c.text {
			t.Errorf("parseWhen(%q) = %v, %q, %v; quer %v, %q", c.in, when, text, ok, c.when, c.text)
		}
	}

	for _, bad := range []string{"", "comprar pão", "31/02 x", "01/01/2020 x", "hoje 25h x", "0min x", "hoje 10h passado"} {
		if when, _, ok := parseWhen(bad, now, loc); ok {
			t.Errorf("parseWhen(%q) deveria falhar, deu %v", bad, when)
		}
	}
}
