package assistant

import (
	"regexp"
	"strconv"
	"strings"
	"time"
)

// defaultHour é o horário usado quando só a data é informada ("amanhã", "sexta", "20/12").
const defaultHour = 9

var (
	relRe      = regexp.MustCompile(`^(\d{1,4})\s*(min|mins|minuto|minutos|m|h|hr|hrs|hora|horas|d|dia|dias)$`)
	clockRe    = regexp.MustCompile(`^(\d{1,2})(?:(?::|h)(\d{2}))?h?$`)
	dateRe     = regexp.MustCompile(`^(\d{1,2})/(\d{1,2})(?:/(\d{2}|\d{4}))?$`)
	weekdayMap = map[string]time.Weekday{
		"dom": time.Sunday, "domingo": time.Sunday,
		"seg": time.Monday, "segunda": time.Monday, "segunda-feira": time.Monday,
		"ter": time.Tuesday, "terça": time.Tuesday, "terca": time.Tuesday, "terça-feira": time.Tuesday, "terca-feira": time.Tuesday,
		"qua": time.Wednesday, "quarta": time.Wednesday, "quarta-feira": time.Wednesday,
		"qui": time.Thursday, "quinta": time.Thursday, "quinta-feira": time.Thursday,
		"sex": time.Friday, "sexta": time.Friday, "sexta-feira": time.Friday,
		"sab": time.Saturday, "sáb": time.Saturday, "sábado": time.Saturday, "sabado": time.Saturday,
	}
)

// parseWhen lê o começo de args como um momento e devolve o resto como texto.
//
// Aceita: "10min", "3 dias", "2 horas", "em 2h", "daqui a 30 min"; "18h", "18:30";
// "hoje 18h", "amanhã 9h", "depois de amanhã"; "sexta 10h"; "20/12", "20/12 14h", "20/12/2027 14:30".
// Sem horário, usa 9h. "às" entre a data e a hora é aceito.
func parseWhen(args string, now time.Time, loc *time.Location) (when time.Time, rest string, ok bool) {
	now = now.In(loc)
	tok := strings.Fields(args)
	low := make([]string, len(tok))
	for i, t := range tok {
		low[i] = strings.ToLower(strings.TrimRight(t, ",:"))
	}
	i := 0
	at := func(k int) string {
		if k < len(low) {
			return low[k]
		}
		return ""
	}

	// Relativo: "em 10 min", "daqui a 2h", "10min".
	j := i
	prefixed := false
	if at(j) == "em" {
		j, prefixed = j+1, true
	} else if at(j) == "daqui" && at(j+1) == "a" {
		j, prefixed = j+2, true
	}
	for _, n := range []int{1, 2} { // "10min" ou "10 min"
		if j+n > len(low) {
			break
		}
		if m := relRe.FindStringSubmatch(strings.Join(low[j:j+n], "")); m != nil {
			if !prefixed && (m[2] == "h" || m[2] == "hr" || m[2] == "hrs") {
				break // "18h" sozinho é horário, não "daqui a 18 horas"
			}
			v, _ := strconv.Atoi(m[1])
			var d time.Duration
			switch m[2][0] {
			case 'm':
				d = time.Duration(v) * time.Minute
			case 'h':
				d = time.Duration(v) * time.Hour
			case 'd':
				d = time.Duration(v) * 24 * time.Hour
			}
			if d <= 0 {
				return time.Time{}, "", false
			}
			return finish(now.Add(d).Truncate(time.Minute), tok[j+n:])
		}
	}

	// Dia: hoje, amanhã, depois de amanhã, dia da semana, dd/mm[/aaaa].
	var day time.Time
	hasDay, isWeekday := false, false
	if (at(i) == "na" || at(i) == "no") && weekdayKnown(at(i+1)) {
		i++
	}
	y, mo, d := now.Date()
	today := time.Date(y, mo, d, 0, 0, 0, 0, loc)
	switch w := at(i); {
	case w == "hoje":
		day, hasDay, i = today, true, i+1
	case w == "amanhã" || w == "amanha":
		day, hasDay, i = today.AddDate(0, 0, 1), true, i+1
	case w == "depois" && at(i+1) == "de" && (at(i+2) == "amanhã" || at(i+2) == "amanha"):
		day, hasDay, i = today.AddDate(0, 0, 2), true, i+3
	case dateRe.MatchString(w):
		m := dateRe.FindStringSubmatch(w)
		dd, _ := strconv.Atoi(m[1])
		mm, _ := strconv.Atoi(m[2])
		yy := y
		if m[3] != "" {
			yy, _ = strconv.Atoi(m[3])
			if yy < 100 {
				yy += 2000
			}
		}
		day = time.Date(yy, time.Month(mm), dd, 0, 0, 0, 0, loc)
		if day.Day() != dd || int(day.Month()) != mm {
			return time.Time{}, "", false // 31/02 e afins
		}
		if m[3] == "" && day.Before(today) {
			day = day.AddDate(1, 0, 0) // "05/01" em dezembro é o ano que vem
		}
		hasDay, i = true, i+1
	case weekdayKnown(w):
		// Mesmo dia da semana de hoje: se o horário já passou, vai para a próxima semana (ver abaixo).
		delta := (int(weekdayMap[w]) - int(now.Weekday()) + 7) % 7
		day, hasDay, isWeekday, i = today.AddDate(0, 0, delta), true, true, i+1
	}

	// Hora.
	if at(i) == "às" || at(i) == "as" || at(i) == "a" {
		i++
	}
	hour, min, hasClock := -1, 0, false
	if m := clockRe.FindStringSubmatch(at(i)); m != nil && (hasDay || strings.ContainsAny(at(i), "h:")) {
		hour, _ = strconv.Atoi(m[1])
		if m[2] != "" {
			min, _ = strconv.Atoi(m[2])
		}
		if hour > 23 || min > 59 {
			return time.Time{}, "", false
		}
		hasClock, i = true, i+1
	}

	if !hasDay && !hasClock {
		return time.Time{}, "", false
	}
	if !hasClock {
		hour = defaultHour
	}
	if !hasDay {
		day = today
	}
	when = time.Date(day.Year(), day.Month(), day.Day(), hour, min, 0, 0, loc)
	if !when.After(now) {
		switch {
		case !hasDay: // só a hora: hoje se ainda não passou, senão amanhã
			when = when.AddDate(0, 0, 1)
		case isWeekday:
			when = when.AddDate(0, 0, 7)
		default:
			return time.Time{}, "", false // data no passado
		}
	}
	return finish(when, tok[i:])
}

func weekdayKnown(w string) bool {
	_, ok := weekdayMap[w]
	return ok
}

func finish(when time.Time, rest []string) (time.Time, string, bool) {
	text := strings.TrimSpace(strings.Join(rest, " "))
	// Tira um "de"/"que"/"para" de ligação: "amanhã 9h de pagar o buffet".
	for _, p := range []string{"de ", "que ", "pra ", "para ", "- ", ": "} {
		if strings.HasPrefix(strings.ToLower(text), p) {
			text = strings.TrimSpace(text[len(p):])
			break
		}
	}
	return when, text, true
}
