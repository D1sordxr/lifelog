// Package export — выгрузка дней в CSV/JSON/Markdown и разбор CSV для импорта.
package export

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"lifelog/internal/ru"
	"lifelog/internal/store"
)

// Columns — колонки CSV. Импорт принимает тот же формат (колонки по заголовку).
var Columns = []string{"date", "tz", "wake_at", "bed_at", "sleep_minutes", "train_start", "train_minutes", "train_type", "activities", "energy", "report"}

const sleepNote = "Сон = подъём этого дня − отбой предыдущего дня; пусто, если отбой не отмечен или пропущены дни."

// TZLabel — название пояса для людей и ИИ: «Europe/Berlin (UTC+01:00)».
func TZLabel(loc *time.Location) string {
	off := time.Now().In(loc).Format("-07:00")
	if loc.String() == "Local" {
		return "местное время сервера (UTC" + off + ")"
	}
	return loc.String() + " (UTC" + off + ")"
}

func tstr(t *time.Time, loc *time.Location) string {
	if t == nil {
		return ""
	}
	return t.In(loc).Format(time.RFC3339)
}

func istr(p *int) string {
	if p == nil {
		return ""
	}
	return strconv.Itoa(*p)
}

func sleepMinutes(d *time.Duration) *int {
	if d == nil {
		return nil
	}
	m := int(d.Round(time.Minute) / time.Minute)
	return &m
}

// WriteCSV пишет дни в CSV (времена — локальные в поясе каждого дня, RFC 3339 со смещением).
func WriteCSV(w io.Writer, entries []store.Entry, loc *time.Location) error {
	cw := csv.NewWriter(w)
	cw.Write(Columns)
	for _, e := range entries {
		dloc := e.Loc(loc)
		cw.Write([]string{
			e.LocalDate(loc),
			e.TZ,
			tstr(&e.WakeAt, dloc),
			tstr(e.BedAt, dloc),
			istr(sleepMinutes(e.Sleep)),
			tstr(e.TrainStart, dloc),
			istr(e.TrainMinutes),
			e.TrainType,
			strings.Join(e.Activities, ", "),
			istr(e.Energy),
			e.Report,
		})
	}
	cw.Flush()
	return cw.Error()
}

type jsonDay struct {
	Date         string   `json:"date"`
	TZ           string   `json:"tz,omitempty"`
	WakeAt       string   `json:"wake_at"`
	BedAt        *string  `json:"bed_at"`
	SleepMinutes *int     `json:"sleep_minutes"`
	Sleep        *string  `json:"sleep"`
	TrainStart   *string  `json:"train_start"`
	TrainMinutes *int     `json:"train_minutes"`
	TrainType    *string  `json:"train_type"`
	Activities   []string `json:"activities,omitempty"`
	Energy       *int     `json:"energy"`
	Report       *string  `json:"report"`
}

func optStr(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// WriteJSON пишет дни в JSON.
func WriteJSON(w io.Writer, entries []store.Entry, loc *time.Location) error {
	days := make([]jsonDay, 0, len(entries))
	for _, e := range entries {
		dloc := e.Loc(loc)
		jd := jsonDay{
			Date:         e.LocalDate(loc),
			TZ:           e.TZ,
			WakeAt:       tstr(&e.WakeAt, dloc),
			BedAt:        optStr(tstr(e.BedAt, dloc)),
			SleepMinutes: sleepMinutes(e.Sleep),
			TrainStart:   optStr(tstr(e.TrainStart, dloc)),
			TrainMinutes: e.TrainMinutes,
			TrainType:    optStr(e.TrainType),
			Activities:   e.Activities,
			Energy:       e.Energy,
			Report:       optStr(e.Report),
		}
		if e.Sleep != nil {
			jd.Sleep = optStr(ru.Dur(e.Sleep))
		}
		days = append(days, jd)
	}
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	return enc.Encode(struct {
		Timezone string    `json:"timezone"`
		Note     string    `json:"note"`
		Days     []jsonDay `json:"days"`
	}{TZLabel(loc), sleepNote, days})
}

func shortOffset(t time.Time) string {
	off := strings.TrimSuffix(t.Format("-07:00"), ":00")
	return "UTC" + off
}

// WriteMarkdown пишет таблицу дней и отчёты — удобно вставить в чат с ИИ.
func WriteMarkdown(w io.Writer, entries []store.Entry, loc *time.Location) error {
	var b strings.Builder
	b.WriteString("# Журнал дня")
	if len(entries) > 0 {
		fmt.Fprintf(&b, ": %s — %s", entries[0].LocalDate(loc), entries[len(entries)-1].LocalDate(loc))
	}

	tzKey := func(e store.Entry) string {
		if e.TZ != "" {
			return e.TZ
		}
		return loc.String()
	}
	multiTZ := false
	headerLoc := loc
	if len(entries) > 0 {
		first := tzKey(entries[0])
		headerLoc = entries[0].Loc(loc)
		for _, e := range entries[1:] {
			if tzKey(e) != first {
				multiTZ = true
				break
			}
		}
	}
	if multiTZ {
		fmt.Fprintf(&b, "\n\nЧасовой пояс: по дням (указан при смене). %s Энергия — по шкале 1–5.\n\n", sleepNote)
	} else {
		fmt.Fprintf(&b, "\n\nЧасовой пояс: %s. %s Энергия — по шкале 1–5.\n\n", TZLabel(headerLoc), sleepNote)
	}
	if len(entries) == 0 {
		b.WriteString("Записей нет.\n")
		_, err := io.WriteString(w, b.String())
		return err
	}

	hasActivities := false
	for _, e := range entries {
		if len(e.Activities) > 0 {
			hasActivities = true
			break
		}
	}
	if hasActivities {
		b.WriteString("| Дата | Подъём | Отбой | Сон | Тренировка | Активности | Энергия |\n")
		b.WriteString("|---|---|---|---|---|---|---|\n")
	} else {
		b.WriteString("| Дата | Подъём | Отбой | Сон | Тренировка | Энергия |\n")
		b.WriteString("|---|---|---|---|---|---|\n")
	}
	hm := func(t *time.Time, base time.Time, dloc *time.Location) string {
		if t == nil {
			return "—"
		}
		l := t.In(dloc)
		s := l.Format("15:04")
		if l.Format("2006-01-02") != base.In(dloc).Format("2006-01-02") {
			s += " (" + l.Format("02.01") + ")"
		}
		return s
	}
	prevTZ := ""
	for _, e := range entries {
		dloc := e.Loc(loc)
		wake := e.WakeAt.In(dloc)
		dateCol := wake.Format("2006-01-02") + " " + ru.Weekday(wake)
		if multiTZ {
			if k := tzKey(e); k != prevTZ {
				dateCol += " (" + shortOffset(wake) + ")"
				prevTZ = k
			}
		}
		train := "—"
		if e.HasTrain() {
			var parts []string
			if e.TrainType != "" {
				parts = append(parts, mdCell(e.TrainType))
			}
			if e.TrainStart != nil {
				parts = append(parts, "с "+hm(e.TrainStart, e.WakeAt, dloc))
			}
			if e.TrainMinutes != nil {
				parts = append(parts, fmt.Sprintf("%d мин", *e.TrainMinutes))
			}
			train = strings.Join(parts, ", ")
		}
		energy := "—"
		if e.Energy != nil {
			energy = strconv.Itoa(*e.Energy)
		}
		if hasActivities {
			acts := "—"
			if len(e.Activities) > 0 {
				escaped := make([]string, len(e.Activities))
				for i, a := range e.Activities {
					escaped[i] = mdCell(a)
				}
				acts = strings.Join(escaped, ", ")
			}
			fmt.Fprintf(&b, "| %s | %s | %s | %s | %s | %s | %s |\n",
				dateCol, wake.Format("15:04"), hm(e.BedAt, e.WakeAt, dloc), ru.Dur(e.Sleep), train, acts, energy)
		} else {
			fmt.Fprintf(&b, "| %s | %s | %s | %s | %s | %s |\n",
				dateCol, wake.Format("15:04"), hm(e.BedAt, e.WakeAt, dloc), ru.Dur(e.Sleep), train, energy)
		}
	}

	hasReports := false
	for _, e := range entries {
		if e.Report == "" {
			continue
		}
		if !hasReports {
			b.WriteString("\n## Отчёты\n")
			hasReports = true
		}
		wake := e.WakeAt.In(e.Loc(loc))
		fmt.Fprintf(&b, "\n### %s %s\n\n", wake.Format("2006-01-02"), ru.Weekday(wake))
		// Отступ сохраняет текст как кодовый блок, включая HTML и ссылки.
		report := strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(e.Report)
		fmt.Fprintln(&b, "    "+strings.ReplaceAll(report, "\n", "\n    "))
	}
	_, err := io.WriteString(w, b.String())
	return err
}

func mdCell(s string) string {
	var b strings.Builder
	for _, r := range strings.Join(strings.Fields(s), " ") {
		// Сущности отображаются как текст и не образуют синтаксис Markdown.
		switch {
		case '!' <= r && r <= '/', ':' <= r && r <= '@', '[' <= r && r <= '`', '{' <= r && r <= '~':
			fmt.Fprintf(&b, "&#%d;", r)
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}
