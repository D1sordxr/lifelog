package web

import (
	"strings"
	"testing"
	"time"

	"lifelog/internal/store"
)

func TestBuildChartDynamicAxisAndTracks(t *testing.T) {
	start := time.Date(2026, 11, 18, 0, 0, 0, 0, tz)
	sleep8 := 8 * time.Hour
	en4 := 4
	en2 := 2
	entries := []store.Entry{
		{
			Day: store.Day{
				WakeAt:    time.Date(2026, 11, 18, 8, 0, 0, 0, tz),
				TrainType: "ноги",
				Energy:    &en4,
			},
			Sleep:      &sleep8,
			Activities: []string{"Японский", "Литкод"},
		},
		{
			Day: store.Day{
				WakeAt: time.Date(2026, 12, 15, 22, 56, 0, 0, tz),
				Energy: &en2,
			},
			Activities: []string{"<Архив>&"},
		},
	}
	archived := time.Date(2026, 12, 16, 0, 0, 0, 0, tz)
	catalog := []store.Activity{
		{ID: 1, Name: "Японский"},
		{ID: 2, Name: "Литкод"},
		{ID: 3, Name: "Скрытая архивная", ArchivedAt: &archived},
		{ID: 4, Name: "<Архив>&", ArchivedAt: &archived},
	}

	cd := buildChart(entries, catalog, start, 30, tz)
	svg := string(cd.SVG)

	// Поздний подъём 22:56 расширил ось за 18:00 (появились вторые 21:00 и 00:00).
	if strings.Count(svg, ">21:00<") != 2 || strings.Count(svg, ">00:00<") != 2 {
		t.Fatalf("axis should expand past 18:00 for 22:56 wake:\n%s", svg)
	}

	// Дорожки: тренировка, энергия, активные активности и архивная, встретившаяся в периоде (экранированная).
	// Архивная без отметок в периоде не должна появляться.
	for _, want := range []string{
		`class="mark train"`,
		`class="mark energy"`,
		`class="mark act"`,
		"Японский",
		"Литкод",
		"&lt;Архив&gt;&amp;",
	} {
		if !strings.Contains(svg, want) {
			t.Errorf("svg lacks %q:\n%s", want, svg)
		}
	}
	if strings.Contains(svg, "Скрытая") {
		t.Errorf("unused archived activity should not be shown on chart:\n%s", svg)
	}

	if cd.Workouts != 1 || cd.WorkoutsPerWeek == "" || cd.AvgEnergy != "3.0" || !cd.HasTracks {
		t.Fatalf("unexpected stats: %+v", cd)
	}
}

func TestBuildChartDefault24hAxis(t *testing.T) {
	start := time.Date(2026, 11, 18, 0, 0, 0, 0, tz)
	sleep7 := 7 * time.Hour
	entries := []store.Entry{
		{
			Day:   store.Day{WakeAt: time.Date(2026, 11, 19, 8, 30, 0, 0, tz)},
			Sleep: &sleep7,
		},
	}
	cd := buildChart(entries, nil, start, 30, tz)
	svg := string(cd.SVG)
	// Обычные подъёмы (≤18:00) сохраняют компактную суточную ось 18:00–18:00 без лишнего 21:00 внизу.
	if strings.Count(svg, ">21:00<") != 1 || strings.Count(svg, ">00:00<") != 1 {
		t.Fatalf("normal wake times should keep standard 24h axis:\n%s", svg)
	}
	if cd.AvgEnergy != "" || strings.Contains(svg, "Энергия") {
		t.Fatalf("energy track should be omitted when no energy data:\n%s", svg)
	}
}
