package store

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestTimezonesFlightAndPerUser(t *testing.T) {
	yerevan, err := time.LoadLocation("Asia/Yerevan")
	if err != nil {
		t.Fatal(err)
	}
	vietnam, err := time.LoadLocation("Asia/Ho_Chi_Minh")
	if err != nil {
		t.Fatal(err)
	}
	moscow, err := time.LoadLocation("Europe/Moscow")
	if err != nil {
		t.Fatal(err)
	}

	dbPath := filepath.Join(t.TempDir(), "tz.db")
	s, err := Open(dbPath, yerevan)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	ctx := context.Background()
	u1 := s.For(OwnerID)

	// День 1 в Ереване: подъём 15.12 22:56+04 (18:56Z), отбой 16.12 02:00+04 (15.12 22:00Z).
	d1, err := u1.Wake(ctx, time.Date(2026, 12, 15, 22, 56, 0, 0, yerevan))
	if err != nil {
		t.Fatal(err)
	}
	if d1.TZ != "Asia/Yerevan" {
		t.Fatalf("d1.TZ = %q, want Asia/Yerevan", d1.TZ)
	}
	if err := u1.Bed(ctx, d1.ID, time.Date(2026, 12, 16, 2, 0, 0, 0, yerevan)); err != nil {
		t.Fatal(err)
	}

	// Перелёт во Вьетнам: меняем пояс пользователя на Asia/Ho_Chi_Minh.
	if err := u1.SetTZ(ctx, "Bad/Zone", false); err == nil {
		t.Fatal("invalid TZ should fail")
	}
	if err := u1.SetTZ(ctx, "Asia/Ho_Chi_Minh", false); err != nil {
		t.Fatal(err)
	}

	// День 2 во Вьетнаме: подъём 16.12 10:00+07 (03:00Z) → сон ровно 5:00.
	d2, err := u1.Wake(ctx, time.Date(2026, 12, 16, 10, 0, 0, 0, vietnam))
	if err != nil {
		t.Fatal(err)
	}
	if d2.TZ != "Asia/Ho_Chi_Minh" {
		t.Fatalf("d2.TZ = %q, want Asia/Ho_Chi_Minh", d2.TZ)
	}

	// Прошлый ереванский день НЕ съехал: дата осталась 2026-12-15 (несмотря на 22:56+04 = 01:56+07 16 дек!).
	got1, _ := u1.Get(ctx, d1.ID)
	if got1.LocalDate(vietnam) != "2026-12-15" || got1.WakeAt.In(got1.Loc(vietnam)).Format("15:04") != "22:56" {
		t.Fatalf("yerevan day shifted: date=%s hm=%s", got1.LocalDate(vietnam), got1.WakeAt.In(got1.Loc(vietnam)).Format("15:04"))
	}

	// RangeDates по локальной дате 2026-12-15 находит ереванский день даже из Вьетнама.
	r15, err := u1.RangeDates(ctx, "2026-12-15", "2026-12-15")
	if err != nil || len(r15) != 1 || r15[0].ID != d1.ID {
		t.Fatalf("RangeDates 15.12: %+v %v", r15, err)
	}
	// Сон в день перелёта точный (5:00).
	sl, _ := u1.SleepBefore(ctx, d2)
	if sl == nil || *sl != 5*time.Hour {
		t.Fatalf("flight sleep: want 5h, got %v", sl)
	}

	// Правка отбоя у старого ереванского дня парсится в Ереване (02:15+04 = 22:15Z), а не во Вьетнаме.
	if _, err := u1.SetField(ctx, d1.ID, "bed_at", "2026-12-16T02:15"); err != nil {
		t.Fatal(err)
	}
	got1, _ = u1.Get(ctx, d1.ID)
	if !got1.BedAt.Equal(time.Date(2026, 12, 16, 2, 15, 0, 0, yerevan).UTC()) {
		t.Fatalf("edited yerevan bed_at parsed in wrong tz: %v", got1.BedAt)
	}

	// SetTZ(..., true) обновляет текущий открытый день (d2), но не трогает закрытый d1.
	if err := u1.SetTZ(ctx, "Asia/Bangkok", true); err != nil {
		t.Fatal(err)
	}
	got1, _ = u1.Get(ctx, d1.ID)
	got2, _ := u1.Get(ctx, d2.ID)
	if got1.TZ != "Asia/Yerevan" || got2.TZ != "Asia/Bangkok" {
		t.Fatalf("updateCurrent: d1=%q d2=%q", got1.TZ, got2.TZ)
	}

	// Второй пользователь задаёт свой пояс независимо от владельца.
	user2, err := s.TelegramUser(ctx, 222, "friend", false)
	if err != nil {
		t.Fatal(err)
	}
	u2 := s.For(user2.ID)
	if err := u2.SetTZ(ctx, "Europe/Moscow", false); err != nil {
		t.Fatal(err)
	}
	dU2, err := u2.Wake(ctx, time.Date(2026, 12, 16, 9, 0, 0, 0, moscow))
	if err != nil {
		t.Fatal(err)
	}
	if dU2.TZ != "Europe/Moscow" {
		t.Fatalf("u2 day tz: %q", dU2.TZ)
	}
	if u1TZ, _, _ := u1.TZ(ctx); u1TZ != "Asia/Bangkok" {
		t.Fatalf("u2 changed u1 tz: %q", u1TZ)
	}
}
