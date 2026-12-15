package web

import (
	"fmt"
	"html"
	"html/template"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"lifelog/internal/ru"
	"lifelog/internal/store"
)

// Базовая ось Y графика — сутки от 18:00 предыдущего дня до 18:00 дня подъёма,
// чтобы ночь не разрывалась на полуночи. При поздних подъёмах (>18:00) или ранних
// отбоях (<18:00) ось расширяется шагами по 3 часа без обрезки.
const anchorHour = 18

type chartData struct {
	Days            int
	Options         []int
	SVG             template.HTML
	Nights          int
	AvgSleep        string
	AvgBed          string
	AvgWake         string
	SpreadBed       string
	SpreadWake      string
	Workouts        int
	WorkoutsPerWeek string
	AvgEnergy       string
	HasTracks       bool
}

func (s *Server) chart(w http.ResponseWriter, r *http.Request) {
	n, _ := strconv.Atoi(r.URL.Query().Get("d"))
	if n != 60 && n != 90 {
		n = 30
	}
	_, userLoc, err := s.userTZ(r)
	if err != nil {
		s.fail(w, err)
		return
	}
	today := s.opt.Now().In(userLoc)
	start := time.Date(today.Year(), today.Month(), today.Day(), 0, 0, 0, 0, userLoc).AddDate(0, 0, -(n - 1))
	startDate := start.Format("2006-01-02")
	endDate := today.Format("2006-01-02")
	ctx := r.Context()
	entries, err := s.days(r).RangeDates(ctx, startDate, endDate)
	if err != nil {
		s.fail(w, err)
		return
	}
	acts, err := s.days(r).Activities(ctx, true)
	if err != nil {
		s.fail(w, err)
		return
	}
	data := buildChart(entries, acts, start, n, userLoc)
	data.Options = []int{30, 60, 90}
	s.render(w, http.StatusOK, "chart.html", page{Title: "График сна", Active: "chart", Data: data})
}

type chartDaySlot struct {
	date      string
	hasEntry  bool
	hasTrain  bool
	trainInfo string
	energy    int
	acts      map[string]bool
}

func buildChart(entries []store.Entry, catalog []store.Activity, start time.Time, n int, loc *time.Location) chartData {
	// offset — минуты от 18:00 накануне даты day в поясе этого дня.
	offset := func(t time.Time, day time.Time, dloc *time.Location) float64 {
		a := time.Date(day.Year(), day.Month(), day.Day()-1, anchorHour, 0, 0, 0, dloc)
		return t.Sub(a).Minutes()
	}

	type plotEntry struct {
		e    store.Entry
		dloc *time.Location
		day  time.Time
		i    int
		wo   float64
		bo   float64
	}

	var (
		cd                 = chartData{Days: n}
		plotted            []plotEntry
		slots              = make([]chartDaySlot, n)
		minMin             = 0.0
		maxMin             = 1440.0
		sleepSum           time.Duration
		wakeOffs, bedOffs  []float64
		energySum, energyN int
		seenActs           = map[string]bool{}
	)
	startUTC := time.Date(start.Year(), start.Month(), start.Day(), 0, 0, 0, 0, time.UTC)
	for i := 0; i < n; i++ {
		slots[i].date = startUTC.AddDate(0, 0, i).Format("02.01")
	}

	for _, e := range entries {
		dloc := e.Loc(loc)
		wake := e.WakeAt.In(dloc)
		day := time.Date(wake.Year(), wake.Month(), wake.Day(), 0, 0, 0, 0, dloc)
		dayUTC := time.Date(wake.Year(), wake.Month(), wake.Day(), 0, 0, 0, 0, time.UTC)
		i := int(dayUTC.Sub(startUTC) / (24 * time.Hour))
		if i < 0 || i >= n {
			continue
		}
		wo := offset(e.WakeAt, day, dloc)
		if wo > maxMin {
			maxMin = math.Min(1800, math.Ceil(wo/180)*180)
		}
		var bo float64
		if e.Sleep != nil {
			bo = offset(e.WakeAt.Add(-*e.Sleep), day, dloc)
			if bo < minMin {
				minMin = math.Max(-360, math.Floor(bo/180)*180)
			}
			cd.Nights++
			sleepSum += *e.Sleep
		}
		wakeOffs = append(wakeOffs, wo)
		if e.BedAt != nil {
			bedOffs = append(bedOffs, offset(*e.BedAt, day.AddDate(0, 0, 1), dloc))
		}
		plotted = append(plotted, plotEntry{e: e, dloc: dloc, day: day, i: i, wo: wo, bo: bo})

		sl := &slots[i]
		sl.hasEntry = true
		if e.HasTrain() {
			cd.Workouts++
			sl.hasTrain = true
			if info := trainSummary(&e.Day, dloc); info != "" {
				if sl.trainInfo == "" {
					sl.trainInfo = info
				} else {
					sl.trainInfo += "; " + info
				}
			}
		}
		if e.Energy != nil {
			energySum += *e.Energy
			energyN++
			sl.energy = *e.Energy
		}
		if len(e.Activities) > 0 {
			if sl.acts == nil {
				sl.acts = map[string]bool{}
			}
			for _, name := range e.Activities {
				sl.acts[name] = true
				seenActs[name] = true
			}
		}
	}

	// Собираем дорожки под графиком: тренировка, энергия (если есть), активности.
	type track struct {
		kind  string // "train" | "energy" | "act"
		label string
		name  string // полное имя активности
	}
	var tracks []track
	if len(plotted) > 0 {
		tracks = append(tracks, track{kind: "train", label: "Треня"})
	}
	if energyN > 0 {
		tracks = append(tracks, track{kind: "energy", label: "Энергия"})
	}
	addedActs := map[string]bool{}
	for _, a := range catalog {
		if a.ArchivedAt == nil || seenActs[a.Name] {
			tracks = append(tracks, track{kind: "act", label: shortLabel(a.Name, 10), name: a.Name})
			addedActs[a.Name] = true
		}
	}
	// На случай если запись содержит активность вне переданного каталога.
	for _, p := range plotted {
		for _, name := range p.e.Activities {
			if !addedActs[name] {
				tracks = append(tracks, track{kind: "act", label: shortLabel(name, 10), name: name})
				addedActs[name] = true
			}
		}
	}
	cd.HasTracks = len(tracks) > 0

	const (
		W        = 660.0
		ml, mr   = 96.0, 18.0
		mt, mb   = 14.0, 34.0
		trackGap = 18.0
		trackH   = 26.0
	)
	span := maxMin - minMin
	sleepH := 440.0 * (span / 1440.0)
	tracksH := 0.0
	if len(tracks) > 0 {
		tracksH = trackGap + float64(len(tracks))*trackH
	}
	H := mt + sleepH + tracksH + mb
	pw := W - ml - mr
	colW := pw / float64(n)
	y := func(min float64) float64 {
		return mt + math.Max(0, math.Min(span, min-minMin))/span*sleepH
	}

	var b strings.Builder
	fmt.Fprintf(&b, `<svg viewBox="0 0 %.0f %.0f" role="img" aria-label="Сон и активности по дням">`, W, H)

	// Сетка времени суток.
	for m := int(minMin); m <= int(maxMin); m += 180 {
		yy := y(float64(m))
		hour := ((anchorHour+m/60)%24 + 24) % 24
		cls := "grid"
		if hour == 0 {
			cls = "grid mid"
		}
		fmt.Fprintf(&b, `<line class="%s" x1="%.1f" x2="%.1f" y1="%.1f" y2="%.1f"/>`, cls, ml, W-mr, yy, yy)
		fmt.Fprintf(&b, `<text x="%.1f" y="%.1f" text-anchor="end" dominant-baseline="middle">%02d:00</text>`, ml-10, yy, hour)
	}

	// Полосы сна и точки подъёма.
	bw := math.Max(colW*0.7, 1.5)
	for _, p := range plotted {
		x := ml + float64(p.i)*colW
		wake := p.e.WakeAt.In(p.dloc)
		if p.e.Sleep != nil {
			y1, y2 := y(p.bo), y(p.wo)
			fmt.Fprintf(&b, `<rect class="bar" x="%.1f" y="%.1f" width="%.1f" height="%.1f" rx="%.1f"><title>%s: %s–%s, %s</title></rect>`,
				x+(colW-bw)/2, y1, bw, math.Max(y2-y1, 1), math.Min(bw/2, 3),
				wake.Format("02.01"), p.e.WakeAt.Add(-*p.e.Sleep).In(p.dloc).Format("15:04"), wake.Format("15:04"), ru.Dur(p.e.Sleep))
		} else {
			fmt.Fprintf(&b, `<circle class="dot" cx="%.1f" cy="%.1f" r="%.1f"><title>%s: подъём %s</title></circle>`,
				x+colW/2, y(p.wo), math.Max(math.Min(colW*0.35, 4), 2), wake.Format("02.01"), wake.Format("15:04"))
		}
	}

	// Дорожки маркеров под графиком сна.
	if len(tracks) > 0 {
		divY := mt + sleepH + trackGap/2
		fmt.Fprintf(&b, `<line class="grid mid" x1="%.1f" x2="%.1f" y1="%.1f" y2="%.1f"/>`, ml, W-mr, divY, divY)
		mw := math.Max(colW*0.64, 2.0)
		bgR := math.Max(math.Min(colW*0.12, 1.8), 1.0)
		for ti, tr := range tracks {
			cy := mt + sleepH + trackGap + (float64(ti)+0.5)*trackH
			titleText := tr.label
			if tr.name != "" {
				titleText = tr.name
			}
			fmt.Fprintf(&b, `<text class="track-lbl" x="%.1f" y="%.1f" text-anchor="end" dominant-baseline="middle"><title>%s</title>%s</text>`,
				ml-10, cy, html.EscapeString(titleText), html.EscapeString(tr.label))

			for i := 0; i < n; i++ {
				cx := ml + (float64(i)+0.5)*colW
				sl := slots[i]
				switch tr.kind {
				case "train":
					if sl.hasTrain {
						tip := sl.date + ": тренировка"
						if sl.trainInfo != "" {
							tip = sl.date + ": " + sl.trainInfo
						}
						fmt.Fprintf(&b, `<rect class="mark train" x="%.1f" y="%.1f" width="%.1f" height="12" rx="%.1f"><title>%s</title></rect>`,
							cx-mw/2, cy-6, mw, math.Min(mw/2, 3), html.EscapeString(tip))
					} else if sl.hasEntry {
						fmt.Fprintf(&b, `<circle class="mark-bg" cx="%.1f" cy="%.1f" r="%.1f"/>`, cx, cy, bgR)
					}
				case "energy":
					if sl.energy > 0 {
						eh := 3.0 + float64(sl.energy)*2.6 // 1→5.6px .. 5→16px
						baseY := cy + 8
						fmt.Fprintf(&b, `<rect class="mark energy" x="%.1f" y="%.1f" width="%.1f" height="%.1f" rx="%.1f"><title>%s: энергия %d/5</title></rect>`,
							cx-mw/2, baseY-eh, mw, eh, math.Min(mw/2, 2.5), sl.date, sl.energy)
					} else if sl.hasEntry {
						fmt.Fprintf(&b, `<circle class="mark-bg" cx="%.1f" cy="%.1f" r="%.1f"/>`, cx, cy, bgR)
					}
				case "act":
					if sl.acts != nil && sl.acts[tr.name] {
						tip := sl.date + ": " + tr.name
						fmt.Fprintf(&b, `<rect class="mark act" x="%.1f" y="%.1f" width="%.1f" height="10" rx="%.1f"><title>%s</title></rect>`,
							cx-mw/2, cy-5, mw, math.Min(mw/2, 3), html.EscapeString(tip))
					} else if sl.hasEntry {
						fmt.Fprintf(&b, `<circle class="mark-bg" cx="%.1f" cy="%.1f" r="%.1f"/>`, cx, cy, bgR)
					}
				}
			}
		}
	}

	// Ось дат внизу — общая для сна и всех дорожек.
	step := n / 6
	for i := 0; i < n; i++ {
		if (n-1-i)%step != 0 {
			continue
		}
		d := start.AddDate(0, 0, i)
		x := ml + (float64(i)+0.5)*colW
		fmt.Fprintf(&b, `<text x="%.1f" y="%.1f" text-anchor="middle">%s</text>`, x, H-10, d.Format("02.01"))
	}

	b.WriteString(`</svg>`)
	cd.SVG = template.HTML(b.String())

	if cd.Nights > 0 {
		avg := sleepSum / time.Duration(cd.Nights)
		cd.AvgSleep = ru.Dur(&avg)
	}
	cd.AvgWake, cd.SpreadWake = clockStats(wakeOffs)
	cd.AvgBed, cd.SpreadBed = clockStats(bedOffs)
	if cd.Workouts > 0 {
		cd.WorkoutsPerWeek = fmt.Sprintf("%.1f/нед", float64(cd.Workouts)/(float64(n)/7.0))
	}
	if energyN > 0 {
		cd.AvgEnergy = fmt.Sprintf("%.1f", float64(energySum)/float64(energyN))
	}
	return cd
}

func shortLabel(s string, maxRunes int) string {
	if utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	r := []rune(s)
	return strings.TrimSpace(string(r[:maxRunes-1])) + "…"
}

// clockStats — среднее время суток и стандартное отклонение (в минутах)
// для смещений от 18:00.
func clockStats(offs []float64) (string, string) {
	if len(offs) == 0 {
		return "", ""
	}
	var sum float64
	for _, o := range offs {
		sum += o
	}
	mean := sum / float64(len(offs))
	var sq float64
	for _, o := range offs {
		sq += (o - mean) * (o - mean)
	}
	sd := math.Sqrt(sq / float64(len(offs)))
	m := (int(math.Round(mean)) + anchorHour*60) % 1440
	if m < 0 {
		m += 1440
	}
	return fmt.Sprintf("%02d:%02d", m/60, m%60), fmt.Sprintf("±%d мин", int(math.Round(sd)))
}
