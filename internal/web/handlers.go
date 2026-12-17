package web

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"lifelog/internal/export"
	"lifelog/internal/ru"
	"lifelog/internal/store"
)

// dayView — день, подготовленный для шаблона формы.
type dayView struct {
	UserID             int64
	ID                 int64
	DateLong           string
	WakeHM             string
	DayTZ              string // непусто, если пояс дня отличается от текущего пояса пользователя
	Values             map[string]string
	Energy             int
	Sleep              string
	ShowBed            bool
	Stale              bool
	MissingPrevBedID       int64
	MissingPrevBedDate     string
	MissingPrevBedWakeDate string
	MissingPrevBedWakeTime string
	HasTrain           bool
	HasTrainDetails    bool
	TrainStats         string
	TrainTypes         []string
	TrainChips         []string
	Activities         []store.ActivityStatus
	PrevID             int64
	NextID             int64
}

var energyOpts = []int{1, 2, 3, 4, 5}

var commonTimezones = []string{
	"Europe/Moscow",
	"Asia/Yerevan",
	"Asia/Tbilisi",
	"Asia/Almaty",
	"Asia/Tashkent",
	"Asia/Dubai",
	"Asia/Bangkok",
	"Asia/Ho_Chi_Minh",
	"Asia/Makassar",
	"Asia/Singapore",
	"Asia/Tokyo",
	"Asia/Seoul",
	"Europe/Istanbul",
	"Europe/Belgrade",
	"Europe/Warsaw",
	"Europe/Berlin",
	"Europe/London",
	"America/New_York",
	"America/Los_Angeles",
	"UTC",
}

func (s *Server) userTZ(r *http.Request) (string, *time.Location, error) {
	return s.days(r).TZ(r.Context())
}

func shortOffset(t time.Time) string {
	return "UTC" + strings.TrimSuffix(t.Format("-07:00"), ":00")
}

func (s *Server) view(r *http.Request, d *store.Day) (*dayView, error) {
	userTZ, userLoc, err := s.userTZ(r)
	if err != nil {
		return nil, err
	}
	dayLoc := d.Loc(userLoc)
	v := &dayView{
		ID:       d.ID,
		UserID:   s.days(r).UserID(),
		DateLong: ru.DateLong(d.WakeAt.In(dayLoc)),
		WakeHM:   hmIn(&d.WakeAt, dayLoc),
		Values:   map[string]string{},
	}
	if d.TZ != "" && userTZ != "" && d.TZ != userTZ {
		v.DayTZ = d.TZ + " (" + shortOffset(d.WakeAt.In(dayLoc)) + ")"
	}
	for _, f := range store.Fields {
		v.Values[f.Name] = f.Get(d, dayLoc)
	}
	if d.Energy != nil {
		v.Energy = *d.Energy
	}
	prev, err := s.days(r).Prev(r.Context(), d)
	if err != nil {
		return nil, err
	}
	v.Sleep = ru.Dur(store.SleepBetween(prev, d))
	if prev != nil && prev.BedAt == nil {
		if gap := d.WakeAt.Sub(prev.WakeAt); gap > 0 && gap <= 48*time.Hour {
			prevLocal := prev.WakeAt.In(prev.Loc(userLoc))
			v.MissingPrevBedID = prev.ID
			v.MissingPrevBedDate = ru.DateShort(prevLocal, s.opt.Now().In(userLoc))
			v.MissingPrevBedWakeDate = prevLocal.Format("2006-01-02")
			v.MissingPrevBedWakeTime = prevLocal.Format("15:04")
		}
	}
	v.Stale = d.BedAt == nil && s.opt.Now().Sub(d.WakeAt) > store.StaleAfter
	v.HasTrain = d.HasTrain()
	v.HasTrainDetails = d.TrainStart != nil || d.TrainMinutes != nil
	ts, err := s.days(r).TrainStatsOnDate(r.Context(), d.LocalDate(userLoc))
	if err != nil {
		return nil, err
	}
	v.TrainStats = trainStatsText(ts)
	if v.TrainTypes, err = s.days(r).TrainTypes(r.Context()); err != nil {
		return nil, err
	}
	if len(v.TrainTypes) > 6 {
		v.TrainChips = v.TrainTypes[:6]
	} else {
		v.TrainChips = v.TrainTypes
	}
	if v.Activities, err = s.days(r).DayActivities(r.Context(), d); err != nil {
		return nil, err
	}
	return v, nil
}

func trainStatsText(ts store.TrainStats) string {
	if !ts.HasLast {
		return "ещё не было"
	}
	return fmt.Sprintf("%s · за 7 дн: %d", ru.DaysAgo(ts.DaysAgo), ts.Last7)
}

func (s *Server) dayID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return 0, false
	}
	return id, true
}

func hmIn(t *time.Time, loc *time.Location) string {
	if t == nil {
		return "—"
	}
	return t.In(loc).Format("15:04")
}

// --- Сегодня ---

type todayData struct {
	Day        *dayView
	Energies   []int
	LastID     int64
	LastDate   string
	LastBed    string
	CanUnbed   bool
	TrainStats string
}

func (s *Server) today(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	latest, err := s.days(r).Latest(ctx)
	if err != nil {
		s.fail(w, err)
		return
	}
	data := todayData{Energies: energyOpts}
	if latest != nil && latest.BedAt == nil {
		if data.Day, err = s.view(r, latest); err != nil {
			s.fail(w, err)
			return
		}
	} else if latest != nil {
		_, userLoc, err := s.userTZ(r)
		if err != nil {
			s.fail(w, err)
			return
		}
		lastLoc := latest.Loc(userLoc)
		now := s.opt.Now()
		data.LastID = latest.ID
		data.LastDate = ru.DateLong(latest.WakeAt.In(lastLoc))
		data.LastBed = hmIn(latest.BedAt, lastLoc)
		data.CanUnbed = latest.BedAt != nil && now.Sub(*latest.BedAt) < 12*time.Hour && now.Sub(latest.WakeAt) <= 48*time.Hour
		if ts, err := s.days(r).TrainStats(ctx, now); err == nil && ts.HasLast {
			data.TrainStats = trainStatsText(ts)
		}
	}
	s.render(w, http.StatusOK, "today.html", page{Title: "Сегодня", Active: "today", Data: data})
}

func formDateTime(form url.Values, name string) (string, bool) {
	if _, hasDate := form[name+"_date"]; hasDate || form.Has(name+"_time") {
		d := strings.TrimSpace(form.Get(name + "_date"))
		t := strings.TrimSpace(form.Get(name + "_time"))
		if d != "" && t != "" {
			return d + "T" + t, true
		}
		if d == "" && t == "" {
			return "", true
		}
	}
	if _, ok := form[name]; ok {
		return form.Get(name), true
	}
	return "", false
}

func (s *Server) wake(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	prevBed, _ := formDateTime(r.PostForm, "prev_bed_at")
	if _, err := s.days(r).WakeWithPrevBed(r.Context(), s.opt.Now(), prevBed); err != nil {
		s.inputOrFail(w, err)
		return
	}
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (s *Server) bed(w http.ResponseWriter, r *http.Request) {
	id, ok := s.dayID(w, r)
	if !ok {
		return
	}
	if err := s.days(r).Bed(r.Context(), id, s.opt.Now()); err != nil {
		s.inputOrFail(w, err)
		return
	}
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (s *Server) unbed(w http.ResponseWriter, r *http.Request) {
	id, ok := s.dayID(w, r)
	if !ok {
		return
	}
	if err := s.days(r).Unbed(r.Context(), id); err != nil {
		s.inputOrFail(w, err)
		return
	}
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

// --- Страница дня ---

type dayPageData struct {
	Day      *dayView
	Energies []int
}

func (s *Server) dayPage(w http.ResponseWriter, r *http.Request) {
	id, ok := s.dayID(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	d, err := s.days(r).Get(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		http.NotFound(w, r)
		return
	} else if err != nil {
		s.fail(w, err)
		return
	}
	v, err := s.view(r, d)
	if err != nil {
		s.fail(w, err)
		return
	}
	v.ShowBed = true
	v.Stale = false
	if p, err := s.days(r).Prev(ctx, d); err == nil && p != nil {
		v.PrevID = p.ID
	}
	if n, err := s.days(r).Next(ctx, d); err == nil && n != nil {
		v.NextID = n.ID
	}
	s.render(w, http.StatusOK, "day.html", page{Title: v.DateLong, Active: "history", Data: dayPageData{v, energyOpts}})
}

// saveForm — сохранение формы целиком (без JS).
func (s *Server) saveForm(w http.ResponseWriter, r *http.Request) {
	id, ok := s.dayID(w, r)
	if !ok {
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	values := map[string]string{}
	for _, f := range store.Fields {
		if v, ok := formDateTime(r.PostForm, f.Name); ok {
			values[f.Name] = v
		}
	}
	if _, err := s.days(r).SetFields(r.Context(), id, values); err != nil {
		s.inputOrFail(w, err)
		return
	}
	back := r.PostForm.Get("back")
	if !strings.HasPrefix(back, "/") || strings.HasPrefix(back, "//") {
		back = "/days/" + strconv.FormatInt(id, 10)
	}
	http.Redirect(w, r, back, http.StatusSeeOther)
}

// saveField — автосохранение одного поля. Ответ JSON.
func (s *Server) saveField(w http.ResponseWriter, r *http.Request) {
	id, ok := s.dayID(w, r)
	if !ok {
		return
	}
	reply := func(status int, v map[string]any) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(status)
		json.NewEncoder(w).Encode(v)
	}
	if err := r.ParseForm(); err != nil {
		reply(http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	name := r.PostForm.Get("name")
	d, err := s.days(r).SetField(r.Context(), id, name, r.PostForm.Get("value"))
	var ie *store.InputError
	switch {
	case errors.Is(err, store.ErrNotFound):
		reply(http.StatusNotFound, map[string]any{"error": err.Error()})
		return
	case errors.As(err, &ie):
		reply(http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	case err != nil:
		s.logError(err)
		reply(http.StatusInternalServerError, map[string]any{"error": internalError})
		return
	}
	_, userLoc, err := s.userTZ(r)
	if err != nil {
		s.logError(err)
		reply(http.StatusInternalServerError, map[string]any{"error": internalError})
		return
	}
	dayLoc := d.Loc(userLoc)
	f, _ := store.FieldByName(name)
	sl, _ := s.days(r).SleepBefore(r.Context(), d)
	ts, _ := s.days(r).TrainStatsOnDate(r.Context(), d.LocalDate(userLoc))
	reply(http.StatusOK, map[string]any{
		"ok":          true,
		"value":       f.Get(d, dayLoc),
		"wake_hm":     hmIn(&d.WakeAt, dayLoc),
		"sleep":       ru.Dur(sl),
		"train_stats": trainStatsText(ts),
		"has_train":   d.HasTrain(),
	})
}

// toggleActivity — переключение одной активности дня. Ответ JSON.
func (s *Server) toggleActivity(w http.ResponseWriter, r *http.Request) {
	id, ok := s.dayID(w, r)
	if !ok {
		return
	}
	reply := func(status int, v map[string]any) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(status)
		json.NewEncoder(w).Encode(v)
	}
	if err := r.ParseForm(); err != nil {
		reply(http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	aid, err := strconv.ParseInt(r.PostForm.Get("activity_id"), 10, 64)
	if err != nil {
		reply(http.StatusBadRequest, map[string]any{"error": "некорректная активность"})
		return
	}
	done, err := s.days(r).ToggleActivity(r.Context(), id, aid)
	switch {
	case errors.Is(err, store.ErrNotFound):
		reply(http.StatusNotFound, map[string]any{"error": err.Error()})
		return
	case err != nil:
		s.logError(err)
		reply(http.StatusInternalServerError, map[string]any{"error": internalError})
		return
	}
	d, err := s.days(r).Get(r.Context(), id)
	if err != nil {
		s.logError(err)
		reply(http.StatusInternalServerError, map[string]any{"error": internalError})
		return
	}
	_, userLoc, _ := s.userTZ(r)
	last7, _ := s.days(r).ActivityLast7OnDate(r.Context(), aid, d.LocalDate(userLoc))
	reply(http.StatusOK, map[string]any{"ok": true, "done": done, "last7": last7})
}

func (s *Server) deleteDay(w http.ResponseWriter, r *http.Request) {
	id, ok := s.dayID(w, r)
	if !ok {
		return
	}
	if err := s.days(r).Delete(r.Context(), id); err != nil && !errors.Is(err, store.ErrNotFound) {
		s.fail(w, err)
		return
	}
	http.Redirect(w, r, "/history", http.StatusSeeOther)
}

func (s *Server) inputOrFail(w http.ResponseWriter, err error) {
	var ie *store.InputError
	if errors.As(err, &ie) {
		http.Error(w, "Ошибка: "+err.Error()+"\n\nВернись назад и исправь.", http.StatusBadRequest)
		return
	}
	if errors.Is(err, store.ErrNotFound) {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	s.fail(w, err)
}

// --- История ---

const historyPageSize = 50

type historyRow struct {
	ID                                                    int64
	Date, Wake, Bed, Sleep, Train, Activities, Report, TZ string
	Energy                                                int
	Open                                                  bool
}

type historyData struct {
	Rows     []historyRow
	Page     int
	PrevPage int
	NextPage int
	HasPrev  bool
	HasNext  bool
}

func (s *Server) history(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	pg, _ := strconv.Atoi(r.URL.Query().Get("p"))
	if pg < 0 {
		pg = 0
	}
	entries, err := s.days(r).Page(ctx, historyPageSize, pg*historyPageSize)
	if err != nil {
		s.fail(w, err)
		return
	}
	total, err := s.days(r).Count(ctx)
	if err != nil {
		s.fail(w, err)
		return
	}
	cur, err := s.days(r).Current(ctx)
	if err != nil {
		s.fail(w, err)
		return
	}
	userTZ, userLoc, err := s.userTZ(r)
	if err != nil {
		s.fail(w, err)
		return
	}
	now := s.opt.Now().In(userLoc)
	data := historyData{Page: pg, PrevPage: pg - 1, NextPage: pg + 1, HasPrev: pg > 0, HasNext: (pg+1)*historyPageSize < total}
	for _, e := range entries {
		dloc := e.Loc(userLoc)
		tzTag := ""
		if e.TZ != "" && userTZ != "" && e.TZ != userTZ {
			tzTag = shortOffset(e.WakeAt.In(dloc))
		}
		row := historyRow{
			ID:         e.ID,
			Date:       ru.DateShort(e.WakeAt.In(dloc), now),
			Wake:       hmIn(&e.WakeAt, dloc),
			Bed:        hmIn(e.BedAt, dloc),
			Sleep:      ru.Dur(e.Sleep),
			Train:      trainSummary(&e.Day, dloc),
			Activities: strings.Join(e.Activities, " · "),
			Report:     snippet(e.Report, 120),
			TZ:         tzTag,
			Open:       cur != nil && e.ID == cur.ID,
		}
		if e.Energy != nil {
			row.Energy = *e.Energy
		}
		data.Rows = append(data.Rows, row)
	}
	s.render(w, http.StatusOK, "history.html", page{Title: "История", Active: "history", Data: data})
}

func trainSummary(d *store.Day, loc *time.Location) string {
	var parts []string
	if d.TrainType != "" {
		parts = append(parts, d.TrainType)
	} else if d.TrainMinutes != nil || d.TrainStart != nil {
		parts = append(parts, "тренировка")
	}
	if d.TrainStart != nil {
		parts = append(parts, d.TrainStart.In(loc).Format("15:04"))
	}
	if d.TrainMinutes != nil {
		parts = append(parts, fmt.Sprintf("%d мин", *d.TrainMinutes))
	}
	return strings.Join(parts, " · ")
}

func snippet(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return strings.TrimSpace(string(r[:n])) + "…"
}

// --- Данные: экспорт/импорт ---

type dataPageData struct {
	PIN                bool // показать «Сменить PIN»
	From, To           string
	Count              int
	UserTZ             string
	UserTZLabel        string
	HasOpenDay         bool
	TZOptions          []string
	TZError            string
	ActiveActivities   []store.Activity
	LastActivityIdx    int
	ArchivedActivities []store.Activity
	ActivityError      string
	Result             *store.ImportResult
	Errors             []string
	Message            string
}

func (s *Server) loadDataPage(r *http.Request) (dataPageData, error) {
	ctx := r.Context()
	n, err := s.days(r).Count(ctx)
	if err != nil {
		return dataPageData{}, err
	}
	all, err := s.days(r).Activities(ctx, true)
	if err != nil {
		return dataPageData{}, err
	}
	userTZ, userLoc, err := s.userTZ(r)
	if err != nil {
		return dataPageData{}, err
	}
	cur, err := s.days(r).Current(ctx)
	if err != nil {
		return dataPageData{}, err
	}
	now := s.opt.Now().In(userLoc)
	d := dataPageData{
		PIN:         s.tgMode(),
		From:        now.AddDate(0, 0, -29).Format("2006-01-02"),
		To:          now.Format("2006-01-02"),
		Count:       n,
		UserTZ:      userTZ,
		UserTZLabel: export.TZLabel(userLoc),
		HasOpenDay:  cur != nil,
		TZOptions:   commonTimezones,
	}
	for _, a := range all {
		if a.ArchivedAt == nil {
			d.ActiveActivities = append(d.ActiveActivities, a)
		} else {
			d.ArchivedActivities = append(d.ArchivedActivities, a)
		}
	}
	d.LastActivityIdx = len(d.ActiveActivities) - 1
	return d, nil
}

func (s *Server) setTZ(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	updateCurrent := r.PostForm.Get("update_current") == "1"
	if err := s.days(r).SetTZ(r.Context(), r.PostForm.Get("tz"), updateCurrent); err != nil {
		var ie *store.InputError
		if errors.As(err, &ie) {
			d, lerr := s.loadDataPage(r)
			if lerr != nil {
				s.fail(w, lerr)
				return
			}
			d.TZError = err.Error()
			s.render(w, http.StatusBadRequest, "data.html", page{Title: "Данные", Active: "data", Data: d})
			return
		}
		s.fail(w, err)
		return
	}
	http.Redirect(w, r, "/data#tz", http.StatusSeeOther)
}

func (s *Server) dataPage(w http.ResponseWriter, r *http.Request) {
	d, err := s.loadDataPage(r)
	if err != nil {
		s.fail(w, err)
		return
	}
	s.render(w, http.StatusOK, "data.html", page{Title: "Данные", Active: "data", Data: d})
}

func (s *Server) addActivity(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if _, err := s.days(r).AddActivity(r.Context(), r.PostForm.Get("name")); err != nil {
		var ie *store.InputError
		if errors.As(err, &ie) {
			d, lerr := s.loadDataPage(r)
			if lerr != nil {
				s.fail(w, lerr)
				return
			}
			d.ActivityError = err.Error()
			s.render(w, http.StatusBadRequest, "data.html", page{Title: "Данные", Active: "data", Data: d})
			return
		}
		s.fail(w, err)
		return
	}
	http.Redirect(w, r, "/data#activities", http.StatusSeeOther)
}

func (s *Server) moveActivity(w http.ResponseWriter, r *http.Request) {
	id, ok := s.dayID(w, r)
	if !ok {
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	delta := 0
	switch r.PostForm.Get("dir") {
	case "up":
		delta = -1
	case "down":
		delta = 1
	}
	if err := s.days(r).MoveActivity(r.Context(), id, delta); err != nil {
		s.inputOrFail(w, err)
		return
	}
	http.Redirect(w, r, "/data#activities", http.StatusSeeOther)
}

func (s *Server) archiveActivity(w http.ResponseWriter, r *http.Request) {
	s.setActivityArchived(w, r, true)
}

func (s *Server) restoreActivity(w http.ResponseWriter, r *http.Request) {
	s.setActivityArchived(w, r, false)
}

func (s *Server) renameActivity(w http.ResponseWriter, r *http.Request) {
	id, ok := s.dayID(w, r)
	if !ok {
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if err := s.days(r).RenameActivity(r.Context(), id, r.PostForm.Get("name")); err != nil {
		s.activityInputOrFail(w, r, err)
		return
	}
	http.Redirect(w, r, "/data#activities", http.StatusSeeOther)
}

func (s *Server) deleteActivity(w http.ResponseWriter, r *http.Request) {
	id, ok := s.dayID(w, r)
	if !ok {
		return
	}
	if err := s.days(r).DeleteActivity(r.Context(), id); err != nil {
		s.activityInputOrFail(w, r, err)
		return
	}
	http.Redirect(w, r, "/data#activities", http.StatusSeeOther)
}

func (s *Server) activityInputOrFail(w http.ResponseWriter, r *http.Request, err error) {
	var ie *store.InputError
	if errors.As(err, &ie) {
		d, lerr := s.loadDataPage(r)
		if lerr != nil {
			s.fail(w, lerr)
			return
		}
		d.ActivityError = err.Error()
		s.render(w, http.StatusBadRequest, "data.html", page{Title: "Данные", Active: "data", Data: d})
		return
	}
	s.inputOrFail(w, err)
}

func (s *Server) setActivityArchived(w http.ResponseWriter, r *http.Request, archived bool) {
	id, ok := s.dayID(w, r)
	if !ok {
		return
	}
	if err := s.days(r).SetActivityArchived(r.Context(), id, archived); err != nil {
		s.activityInputOrFail(w, r, err)
		return
	}
	http.Redirect(w, r, "/data#activities", http.StatusSeeOther)
}

// rangeParams разбирает ?from=&to= (локальные даты YYYY-MM-DD, включительно).
func (s *Server) rangeParams(q url.Values) (from, to, label string, err error) {
	label = "all"
	if v := q.Get("from"); v != "" {
		if _, err = time.Parse("2006-01-02", v); err != nil {
			return "", "", "", fmt.Errorf("from: нужна дата ГГГГ-ММ-ДД")
		}
		from = v
		label = v
	}
	if v := q.Get("to"); v != "" {
		if _, err = time.Parse("2006-01-02", v); err != nil {
			return "", "", "", fmt.Errorf("to: нужна дата ГГГГ-ММ-ДД")
		}
		to = v
		if label == "all" {
			label = "start"
		}
		label += "_" + v
	}
	return from, to, label, nil
}

func (s *Server) export(w http.ResponseWriter, r *http.Request, ext, ctype string, write func(http.ResponseWriter, []store.Entry, *time.Location) error) {
	from, to, label, err := s.rangeParams(r.URL.Query())
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	_, userLoc, err := s.userTZ(r)
	if err != nil {
		s.fail(w, err)
		return
	}
	entries, err := s.days(r).RangeDates(r.Context(), from, to)
	if err != nil {
		s.fail(w, err)
		return
	}
	if r.URL.Query().Get("inline") != "" {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	} else {
		w.Header().Set("Content-Type", ctype)
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="lifelog-%s.%s"`, url.PathEscape(label), ext))
	}
	w.Header().Set("Cache-Control", "no-store")
	if err := write(w, entries, userLoc); err != nil {
		s.fail(w, err)
	}
}
