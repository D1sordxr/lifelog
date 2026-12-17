package web

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"lifelog/internal/store"
)

var tz = time.FixedZone("UTC+4", 4*60*60)

type env struct {
	t   *testing.T
	srv *httptest.Server
	now time.Time
	c   *http.Client
}

func newEnv(t *testing.T, opt Options) *env {
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"), tz)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	e := &env{t: t, now: time.Date(2026, 11, 18, 7, 30, 0, 0, tz)}
	clock := func() time.Time { return e.now }
	st.SetClock(clock)
	opt.Now = clock
	e.srv = httptest.NewServer(New(st, opt))
	t.Cleanup(e.srv.Close)
	e.c = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return e
}

func (e *env) do(method, path string, form url.Values) (int, string) {
	e.t.Helper()
	var body io.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	req, _ := http.NewRequest(method, e.srv.URL+path, body)
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	resp, err := e.c.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

func TestDayFlow(t *testing.T) {
	e := newEnv(t, Options{})

	if code, body := e.do("GET", "/", nil); code != 200 || !strings.Contains(body, "Подъём сейчас") || strings.Contains(body, "Отбой сейчас") {
		t.Fatalf("empty today: %d", code)
	}
	if code, _ := e.do("POST", "/wake", url.Values{}); code != http.StatusSeeOther {
		t.Fatalf("wake: %d", code)
	}
	code, body := e.do("GET", "/", nil)
	if code != 200 || !strings.Contains(body, "Отбой сейчас") || !strings.Contains(body, `value="2026-11-18T07:30"`) {
		t.Fatalf("today after wake: %d\n%s", code, body)
	}

	// автосохранение
	e.now = e.now.Add(10 * time.Hour)
	code, body = e.do("POST", "/days/1/field", url.Values{"name": {"train_start"}, "value": {"now"}})
	var j map[string]any
	json.Unmarshal([]byte(body), &j)
	if code != 200 || j["value"] != "2026-11-18T17:30" {
		t.Fatalf("field now: %d %s", code, body)
	}
	if code, body = e.do("POST", "/days/1/field", url.Values{"name": {"energy"}, "value": {"7"}}); code != 400 || !strings.Contains(body, "от 1 до 5") {
		t.Fatalf("bad energy: %d %s", code, body)
	}
	e.do("POST", "/days/1/field", url.Values{"name": {"report"}, "value": {"Хороший день"}})

	// отбой после полуночи
	e.now = time.Date(2026, 11, 19, 0, 45, 0, 0, tz)
	if code, _ := e.do("POST", "/days/1/bed", url.Values{}); code != http.StatusSeeOther {
		t.Fatalf("bed: %d", code)
	}
	if _, body = e.do("GET", "/", nil); !strings.Contains(body, "Подъём сейчас") || !strings.Contains(body, "00:45") {
		t.Fatalf("today after bed:\n%s", body)
	}

	// следующий день → сон 7:15
	e.now = time.Date(2026, 11, 19, 8, 0, 0, 0, tz)
	e.do("POST", "/wake", url.Values{})
	if _, body = e.do("GET", "/history", nil); !strings.Contains(body, "сон 7:15") || !strings.Contains(body, "Хороший день") {
		t.Fatalf("history:\n%s", body)
	}
	if code, body = e.do("GET", "/chart?d=30", nil); code != 200 || !strings.Contains(body, `class="bar"`) {
		t.Fatalf("chart: %d", code)
	}
	code, body = e.do("GET", "/export.md?from=2026-11-19&to=2026-11-19", nil)
	if code != 200 || !strings.Contains(body, "| 2026-11-19 Чт | 08:00 | — | 7:15 |") || strings.Contains(body, "2026-11-18 Ср") {
		t.Fatalf("export.md: %d\n%s", code, body)
	}
	if code, _ = e.do("GET", "/export.csv?from=bad", nil); code != 400 {
		t.Fatalf("bad range: %d", code)
	}
	for _, p := range []string{"/days/1", "/data", "/manifest.json", "/static/style.css", "/apple-touch-icon.png"} {
		if code, _ := e.do("GET", p, nil); code != 200 {
			t.Errorf("GET %s: %d", p, code)
		}
	}
	if code, _ := e.do("GET", "/days/999", nil); code != 404 {
		t.Errorf("missing day: %d", code)
	}
}

func TestBasicAuth(t *testing.T) {
	e := newEnv(t, Options{AuthUser: "me", AuthPass: "secret"})
	if code, _ := e.do("GET", "/", nil); code != 401 {
		t.Fatalf("want 401, got %d", code)
	}
	if code, _ := e.do("GET", "/healthz", nil); code != 200 {
		t.Fatalf("healthz must be open: %d", code)
	}
	req, _ := http.NewRequest("GET", e.srv.URL+"/", nil)
	req.SetBasicAuth("me", "secret")
	resp, err := e.c.Do(req)
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("auth ok: %v %v", resp.StatusCode, err)
	}
	resp.Body.Close()
}

func TestWorkoutBlockAndStats(t *testing.T) {
	e := newEnv(t, Options{})
	e.now = time.Date(2026, 12, 8, 12, 0, 0, 0, tz)
	e.do("POST", "/wake", url.Values{})

	// Без тренировки блок свёрнут.
	_, body := e.do("GET", "/", nil)
	if !strings.Contains(body, `<details class="train-box">`) || !strings.Contains(body, "ещё не было") {
		t.Fatalf("expected collapsed train block:\n%s", body)
	}

	// Отмечаем тренировку → JSON возвращает обновлённую сводку.
	code, respBody := e.do("POST", "/days/1/field", url.Values{"name": {"train_type"}, "value": {"ноги"}})
	var j map[string]any
	json.Unmarshal([]byte(respBody), &j)
	if code != 200 || j["train_stats"] != "сегодня · за 7 дн: 1" || j["has_train"] != true {
		t.Fatalf("train_type response: %d %s", code, respBody)
	}

	// На странице блок теперь раскрыт, есть чип «ноги».
	_, body = e.do("GET", "/", nil)
	if !strings.Contains(body, `<details class="train-box" open>`) || !strings.Contains(body, `data-train-chip="ноги"`) {
		t.Fatalf("expected open train block with chip:\n%s", body)
	}

	// Закрываем день 08.12 и открываем 09.12 → вчера, за 7 дн: 1, блок снова свёрнут.
	e.now = time.Date(2026, 12, 8, 23, 30, 0, 0, tz)
	e.do("POST", "/days/1/bed", url.Values{})
	e.now = time.Date(2026, 12, 9, 10, 0, 0, 0, tz)
	_, body = e.do("GET", "/", nil)
	if !strings.Contains(body, "Тренировка: вчера · за 7 дн: 1") {
		t.Fatalf("wake screen stats:\n%s", body)
	}
	e.do("POST", "/wake", url.Values{})
	_, body = e.do("GET", "/", nil)
	if !strings.Contains(body, `<details class="train-box">`) || !strings.Contains(body, "вчера · за 7 дн: 1") {
		t.Fatalf("next day stats:\n%s", body)
	}

	// Через 7 дней (15.12): скользящее окно [09.12..15.12] уже не включает 08.12 → за 7 дн: 0.
	e.now = time.Date(2026, 12, 9, 23, 0, 0, 0, tz)
	e.do("POST", "/days/2/bed", url.Values{})
	e.now = time.Date(2026, 12, 15, 11, 0, 0, 0, tz)
	e.do("POST", "/wake", url.Values{})
	_, body = e.do("GET", "/", nil)
	if !strings.Contains(body, "7 дней назад · за 7 дн: 0") {
		t.Fatalf("rolling 7-day window:\n%s", body)
	}
}

func TestTodayErgonomicsAndBedtimeRecovery(t *testing.T) {
	e := newEnv(t, Options{})
	e.now = time.Date(2026, 12, 11, 12, 0, 0, 0, tz)
	e.do("POST", "/wake", url.Values{})

	// На «Сегодня» компактная строка подъёма и кнопка «+ время».
	_, body := e.do("GET", "/", nil)
	if !strings.Contains(body, `data-wake>12:00</b>`) || !strings.Contains(body, `data-stamp`) {
		t.Fatalf("expected compact wake bar and stamp button:\n%s", body)
	}

	// Спустя 17 часов (>16h StaleAfter) появляется баннер с полем prev_bed_at.
	e.now = time.Date(2026, 12, 12, 5, 0, 0, 0, tz)
	_, body = e.do("GET", "/", nil)
	if !strings.Contains(body, "больше 16 часов") || !strings.Contains(body, `name="prev_bed_at"`) {
		t.Fatalf("expected stale notice with prev_bed_at:\n%s", body)
	}

	// Открываем новый день с указанием прошлого отбоя → сон 4:00, подсказки о пропуске нет.
	if code, _ := e.do("POST", "/wake", url.Values{"prev_bed_at": {"2026-12-12T01:00"}}); code != http.StatusSeeOther {
		t.Fatalf("wake with prev_bed_at: %d", code)
	}
	_, body = e.do("GET", "/", nil)
	if !strings.Contains(body, `data-sleep>4:00</b>`) || strings.Contains(body, `data-prev-bed`) {
		t.Fatalf("after wake with prev_bed_at:\n%s", body)
	}

	// Теперь открываем день 3 без указания отбоя за день 2 → на «Сегодня» есть форма восстановления,
	// а в истории у дня 2 стоит «—», а не «…».
	e.now = time.Date(2026, 12, 13, 12, 0, 0, 0, tz)
	e.do("POST", "/wake", url.Values{})
	_, body = e.do("GET", "/", nil)
	if !strings.Contains(body, `data-prev-bed="2"`) {
		t.Fatalf("expected missing prev bed recovery form:\n%s", body)
	}
	_, hist := e.do("GET", "/history", nil)
	if !strings.Contains(hist, "12:00 → …") || !strings.Contains(hist, "05:00 → —") {
		t.Fatalf("history open vs missing bed:\n%s", hist)
	}

	// Закрываем день 3 и проверяем «Ещё не сплю» в пределах 12 часов.
	e.now = time.Date(2026, 12, 14, 3, 0, 0, 0, tz)
	e.do("POST", "/days/3/bed", url.Values{})
	e.now = time.Date(2026, 12, 14, 5, 0, 0, 0, tz)
	_, body = e.do("GET", "/", nil)
	if !strings.Contains(body, `/days/3/unbed`) {
		t.Fatalf("expected unbed button soon after bed:\n%s", body)
	}
	if code, _ := e.do("POST", "/days/3/unbed", url.Values{}); code != http.StatusSeeOther {
		t.Fatalf("unbed: %d", code)
	}
	_, body = e.do("GET", "/", nil)
	if !strings.Contains(body, "Отбой сейчас") {
		t.Fatalf("expected reopened day after unbed:\n%s", body)
	}

	// После повторного отбоя и паузы >=12ч кнопка «Ещё не сплю» скрывается.
	e.now = time.Date(2026, 12, 14, 5, 30, 0, 0, tz)
	e.do("POST", "/days/3/bed", url.Values{})
	e.now = time.Date(2026, 12, 14, 18, 0, 0, 0, tz)
	_, body = e.do("GET", "/", nil)
	if strings.Contains(body, `/days/3/unbed`) {
		t.Fatalf("unbed button should hide after 12h:\n%s", body)
	}
}

func TestActivitiesFlow(t *testing.T) {
	e := newEnv(t, Options{})
	e.now = time.Date(2026, 12, 14, 12, 0, 0, 0, tz)
	e.do("POST", "/wake", url.Values{})

	// Пока активностей нет — показывается ссылка на настройку.
	_, body := e.do("GET", "/", nil)
	if !strings.Contains(body, "/data#activities") {
		t.Fatalf("expected setup link:\n%s", body)
	}

	// Добавляем активности в справочник один раз.
	if code, _ := e.do("POST", "/activities", url.Values{"name": {"Японский"}}); code != http.StatusSeeOther {
		t.Fatalf("add jp: %d", code)
	}
	if code, _ := e.do("POST", "/activities", url.Values{"name": {"Литкод"}}); code != http.StatusSeeOther {
		t.Fatalf("add lc: %d", code)
	}
	// Дубликат даёт 400 с текстом ошибки на странице /data.
	if code, dupBody := e.do("POST", "/activities", url.Values{"name": {"японский"}}); code != http.StatusBadRequest || !strings.Contains(dupBody, "уже есть") {
		t.Fatalf("duplicate: %d %s", code, dupBody)
	}
	// Поднимаем «Литкод» на первое место.
	if code, _ := e.do("POST", "/activities/2/move", url.Values{"dir": {"up"}}); code != http.StatusSeeOther {
		t.Fatalf("move up: %d", code)
	}

	// На «Сегодня» обе активности уже видны кнопками в нужном порядке, без ручного ввода.
	_, body = e.do("GET", "/", nil)
	if iLC, iJP := strings.Index(body, `data-activity="2"`), strings.Index(body, `data-activity="1"`); iLC < 0 || iJP < 0 || iLC > iJP {
		t.Fatalf("activities order on today:\n%s", body)
	}

	// Переключаем «Литкод» в 1 тап → done=true, last7=1.
	code, respBody := e.do("POST", "/days/1/activity", url.Values{"activity_id": {"2"}})
	var j map[string]any
	json.Unmarshal([]byte(respBody), &j)
	if code != 200 || j["done"] != true || j["last7"] != float64(1) {
		t.Fatalf("toggle activity: %d %s", code, respBody)
	}

	// В истории и Markdown-экспорте активность отображается.
	if _, hist := e.do("GET", "/history", nil); !strings.Contains(hist, "Литкод") {
		t.Fatalf("history lacks activity:\n%s", hist)
	}
	if _, md := e.do("GET", "/export.md", nil); !strings.Contains(md, "| Активности |") || !strings.Contains(md, "| Литкод |") {
		t.Fatalf("export.md lacks activity:\n%s", md)
	}

	// Архивируем «Японский» → на новом дне виден только «Литкод», а в /data «Японский» в архиве.
	if code, _ := e.do("POST", "/activities/1/archive", url.Values{}); code != http.StatusSeeOther {
		t.Fatalf("archive: %d", code)
	}
	_, body = e.do("GET", "/", nil)
	if strings.Contains(body, `data-activity="1"`) || !strings.Contains(body, `data-activity="2"`) {
		t.Fatalf("archived activity should hide when unchecked:\n%s", body)
	}
	if _, dataBody := e.do("GET", "/data", nil); !strings.Contains(dataBody, "В архиве (1)") {
		t.Fatalf("data page should show archive:\n%s", dataBody)
	}
	if code, _ := e.do("POST", "/activities/1/restore", url.Values{}); code != http.StatusSeeOther {
		t.Fatalf("restore: %d", code)
	}
	if _, body = e.do("GET", "/", nil); !strings.Contains(body, `data-activity="1"`) {
		t.Fatalf("restored activity should reappear:\n%s", body)
	}

	// Переименование и безопасное удаление.
	if code, _ := e.do("POST", "/activities/2/rename", url.Values{"name": {"Алгоритмы"}}); code != http.StatusSeeOther {
		t.Fatalf("rename: %d", code)
	}
	if _, body = e.do("GET", "/", nil); !strings.Contains(body, "Алгоритмы") {
		t.Fatalf("renamed activity missing on today:\n%s", body)
	}
	// У активности 2 есть отметка → удалить нельзя, в /data показывается «В архив».
	if code, errBody := e.do("POST", "/activities/2/delete", url.Values{}); code != http.StatusBadRequest || !strings.Contains(errBody, "в архив") {
		t.Fatalf("delete used activity: %d %s", code, errBody)
	}
	// У активности 1 отметок нет → в /data есть кнопка «Удалить», и удаление проходит.
	if _, dataBody := e.do("GET", "/data", nil); !strings.Contains(dataBody, `/activities/1/delete`) || !strings.Contains(dataBody, `/activities/2/archive`) {
		t.Fatalf("data page buttons:\n%s", dataBody)
	}
	if code, _ := e.do("POST", "/activities/1/delete", url.Values{}); code != http.StatusSeeOther {
		t.Fatalf("delete unused: %d", code)
	}
	if _, dataBody := e.do("GET", "/data", nil); strings.Contains(dataBody, `/activities/1/`) || strings.Contains(dataBody, ">Японский<") {
		t.Fatalf("deleted activity still on data page:\n%s", dataBody)
	}
}

func TestTimezoneSwitchingWebFlow(t *testing.T) {
	yerevan, _ := time.LoadLocation("Asia/Yerevan")
	vietnam, _ := time.LoadLocation("Asia/Ho_Chi_Minh")
	st, err := store.Open(filepath.Join(t.TempDir(), "tz.db"), yerevan)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	now := time.Date(2026, 12, 15, 22, 56, 0, 0, yerevan)
	clock := func() time.Time { return now }
	st.SetClock(clock)
	srv := httptest.NewServer(New(st, Options{Now: clock}))
	t.Cleanup(srv.Close)
	e := &env{t: t, srv: srv, now: now, c: &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}

	// День 1 в Ереване (22:56+04).
	e.do("POST", "/wake", url.Values{})
	now = time.Date(2026, 12, 16, 2, 0, 0, 0, yerevan)
	e.do("POST", "/days/1/bed", url.Values{})

	// Переключаем пояс пользователя на Вьетнам (+07:00).
	if code, body := e.do("POST", "/tz", url.Values{"tz": {"Bad/Zone"}}); code != http.StatusBadRequest || !strings.Contains(body, "неизвестный часовой пояс") {
		t.Fatalf("bad tz: %d %s", code, body)
	}
	if code, _ := e.do("POST", "/tz", url.Values{"tz": {"Asia/Ho_Chi_Minh"}}); code != http.StatusSeeOther {
		t.Fatalf("set tz: %d", code)
	}

	// День 2 во Вьетнаме (10:00+07) → сон 5:00, а день 1 в истории остался 22:56 с меткой UTC+04.
	now = time.Date(2026, 12, 16, 10, 0, 0, 0, vietnam)
	e.do("POST", "/wake", url.Values{})
	if _, body := e.do("GET", "/", nil); !strings.Contains(body, `data-wake>10:00</b>`) || !strings.Contains(body, `data-sleep>5:00</b>`) {
		t.Fatalf("vietnam today:\n%s", body)
	}
	if _, hist := e.do("GET", "/history", nil); !strings.Contains(hist, "22:56 → 02:00") || !strings.Contains(hist, "UTC&#43;04") {
		t.Fatalf("history mixed tz:\n%s", hist)
	}
	if _, day1 := e.do("GET", "/days/1", nil); !strings.Contains(day1, "Asia/Yerevan (UTC&#43;04)") || !strings.Contains(day1, `value="2026-12-15T22:56"`) {
		t.Fatalf("old yerevan day page:\n%s", day1)
	}
	if _, md := e.do("GET", "/export.md", nil); !strings.Contains(md, "2026-12-15 Вт (UTC+04) | 22:56") || !strings.Contains(md, "2026-12-16 Ср (UTC+07) | 10:00") {
		t.Fatalf("export.md mixed tz:\n%s", md)
	}
}

func TestSplitDateAndTimeInputs(t *testing.T) {
	e := newEnv(t, Options{})
	e.now = time.Date(2026, 12, 17, 14, 41, 0, 0, tz)
	e.do("POST", "/wake", url.Values{})

	// На «Сегодня» и на странице дня нет datetime-local — используются отдельные date и time.
	for _, path := range []string{"/", "/days/1"} {
		_, body := e.do("GET", path, nil)
		if strings.Contains(body, `type="datetime-local"`) {
			t.Fatalf("%s still contains datetime-local:\n%s", path, body)
		}
		if !strings.Contains(body, `name="wake_at_date" value="2026-12-17"`) || !strings.Contains(body, `name="wake_at_time" value="14:41"`) {
			t.Fatalf("%s missing split wake inputs:\n%s", path, body)
		}
	}

	// Сохранение формы без JS через раздельные *_date / *_time поля.
	code, _ := e.do("POST", "/days/1", url.Values{
		"wake_at_date": {"2026-12-17"},
		"wake_at_time": {"13:30"},
		"bed_at_date":  {"2026-12-18"},
		"bed_at_time":  {"03:15"},
	})
	if code != http.StatusSeeOther {
		t.Fatalf("saveForm split dt: %d", code)
	}
	_, day1 := e.do("GET", "/days/1", nil)
	if !strings.Contains(day1, `name="wake_at_time" value="13:30"`) || !strings.Contains(day1, `name="bed_at_time" value="03:15"`) {
		t.Fatalf("day1 after split save:\n%s", day1)
	}

	// Открываем день 2 и затем день 3 с prev_bed_at_date / prev_bed_at_time (без JS).
	e.now = time.Date(2026, 12, 18, 12, 0, 0, 0, tz)
	e.do("POST", "/wake", url.Values{})
	e.now = time.Date(2026, 12, 19, 11, 0, 0, 0, tz)
	code, _ = e.do("POST", "/wake", url.Values{
		"prev_bed_at_date": {"2026-12-19"},
		"prev_bed_at_time": {"03:00"},
	})
	if code != http.StatusSeeOther {
		t.Fatalf("wake with split prev_bed_at: %d", code)
	}
	_, today := e.do("GET", "/", nil)
	if !strings.Contains(today, `data-sleep>8:00</b>`) {
		t.Fatalf("expected 8:00 sleep after split prev_bed_at:\n%s", today)
	}
}
