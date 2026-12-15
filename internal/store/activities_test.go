package store

import (
	"context"
	"errors"
	"slices"
	"testing"
)

func TestActivitiesCatalogToggleAndRolling7(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	u1 := s.For(OwnerID)

	// Валидация названия.
	for _, bad := range []string{"", "   ", "раз, два"} {
		if _, err := u1.AddActivity(ctx, bad); err == nil {
			t.Errorf("AddActivity(%q): want error", bad)
		}
	}

	jp, err := u1.AddActivity(ctx, "  Японский ")
	if err != nil || jp.Name != "Японский" {
		t.Fatalf("add jp: %+v %v", jp, err)
	}
	lc, err := u1.AddActivity(ctx, "Литкод")
	if err != nil {
		t.Fatal(err)
	}
	rep, err := u1.AddActivity(ctx, "Повторение")
	if err != nil {
		t.Fatal(err)
	}
	// Дубликат без учёта регистра запрещён.
	if _, err := u1.AddActivity(ctx, "японский"); err == nil {
		t.Fatal("duplicate activity should fail")
	}

	// Перестановка порядка: Литкод вверх → порядок [Литкод, Японский, Повторение].
	if err := u1.MoveActivity(ctx, lc.ID, -1); err != nil {
		t.Fatal(err)
	}
	list, err := u1.Activities(ctx, false)
	if err != nil || len(list) != 3 || list[0].ID != lc.ID || list[1].ID != jp.ID || list[2].ID != rep.ID {
		t.Fatalf("order after move: %+v %v", list, err)
	}

	// Дни: 08.12 (за пределами окна 7 дн для 15.12), 09.12 (граница), 15.12 (сегодня).
	d08, _ := u1.Wake(ctx, lt("2026-12-08 12:00"))
	d09, _ := u1.Wake(ctx, lt("2026-12-09 12:00"))
	d15, _ := u1.Wake(ctx, lt("2026-12-15 12:00"))

	if done, err := u1.ToggleActivity(ctx, d08.ID, jp.ID); err != nil || !done {
		t.Fatalf("toggle d08 jp: %v %v", done, err)
	}
	if done, err := u1.ToggleActivity(ctx, d09.ID, jp.ID); err != nil || !done {
		t.Fatalf("toggle d09 jp: %v %v", done, err)
	}
	if done, err := u1.ToggleActivity(ctx, d09.ID, rep.ID); err != nil || !done {
		t.Fatalf("toggle d09 rep: %v %v", done, err)
	}
	if done, err := u1.ToggleActivity(ctx, d15.ID, jp.ID); err != nil || !done {
		t.Fatalf("toggle d15 jp: %v %v", done, err)
	}
	if done, err := u1.ToggleActivity(ctx, d15.ID, lc.ID); err != nil || !done {
		t.Fatalf("toggle d15 lc: %v %v", done, err)
	}

	// Архивируем Повторение: на d15 (где его не было) оно скрыто, на d09 (где было) — видно!
	if err := u1.SetActivityArchived(ctx, rep.ID, true); err != nil {
		t.Fatal(err)
	}
	st15, err := u1.DayActivities(ctx, d15)
	if err != nil || len(st15) != 2 {
		t.Fatalf("d15 activities: %+v %v", st15, err)
	}
	// Порядок: Литкод (Done=true, Last7=1), Японский (Done=true, Last7=2: 09.12 и 15.12, 08.12 не входит).
	if st15[0].ID != lc.ID || !st15[0].Done || st15[0].Last7 != 1 {
		t.Fatalf("d15[0]: %+v", st15[0])
	}
	if st15[1].ID != jp.ID || !st15[1].Done || st15[1].Last7 != 2 {
		t.Fatalf("d15[1]: %+v", st15[1])
	}

	st09, err := u1.DayActivities(ctx, d09)
	if err != nil || len(st09) != 3 || st09[2].ID != rep.ID || !st09[2].Done {
		t.Fatalf("archived activity checked on d09 should remain visible: %+v %v", st09, err)
	}

	// Повторный toggle снимает отметку.
	if done, err := u1.ToggleActivity(ctx, d15.ID, jp.ID); err != nil || done {
		t.Fatalf("untoggle d15 jp: %v %v", done, err)
	}
	if cnt, err := u1.ActivityLast7(ctx, jp.ID, d15.WakeAt); err != nil || cnt != 1 {
		t.Fatalf("last7 after untoggle: %d %v", cnt, err)
	}

	// Range и Page подгружают названия в нужном порядке (включая архивные на прошлых днях).
	entries, err := u1.Range(ctx, zeroT, zeroT)
	if err != nil || len(entries) != 3 {
		t.Fatalf("range: %+v %v", entries, err)
	}
	if !slices.Equal(entries[1].Activities, []string{"Японский", "Повторение"}) {
		t.Fatalf("d09 entry activities: %v", entries[1].Activities)
	}
	if !slices.Equal(entries[2].Activities, []string{"Литкод"}) {
		t.Fatalf("d15 entry activities: %v", entries[2].Activities)
	}

	// Повторное добавление архивной активности восстанавливает её без дублирования.
	restored, err := u1.AddActivity(ctx, "повторение")
	if err != nil || restored.ID != rep.ID || restored.ArchivedAt != nil {
		t.Fatalf("restore via add: %+v %v", restored, err)
	}

	// Изоляция пользователей.
	u2, err := s.TelegramUser(ctx, 222, "tester", false)
	if err != nil {
		t.Fatal(err)
	}
	otherDay, _ := s.For(u2.ID).Wake(ctx, lt("2026-12-15 10:00"))
	if _, err := s.For(u2.ID).ToggleActivity(ctx, otherDay.ID, jp.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("other user toggled owner activity: %v", err)
	}
	if err := s.For(u2.ID).SetActivityArchived(ctx, jp.ID, true); !errors.Is(err, ErrNotFound) {
		t.Fatalf("other user archived owner activity: %v", err)
	}
	if err := s.For(u2.ID).RenameActivity(ctx, jp.ID, "Чужое"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("other user renamed owner activity: %v", err)
	}
	if err := s.For(u2.ID).DeleteActivity(ctx, jp.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("other user deleted owner activity: %v", err)
	}

	// Переименование обновляет имя и сохраняет историю; дубликаты запрещены.
	if err := u1.RenameActivity(ctx, lc.ID, "японский"); err == nil {
		t.Fatal("rename to existing name should fail")
	}
	if err := u1.RenameActivity(ctx, lc.ID, "Алгоритмы"); err != nil {
		t.Fatalf("rename lc: %v", err)
	}
	entries, _ = u1.Range(ctx, zeroT, zeroT)
	if !slices.Equal(entries[2].Activities, []string{"Алгоритмы"}) {
		t.Fatalf("history should reflect renamed activity: %v", entries[2].Activities)
	}

	// Удалить активность с отметками нельзя, а неиспользуемую — можно.
	if err := u1.DeleteActivity(ctx, lc.ID); err == nil {
		t.Fatal("deleting activity with marks should fail")
	}
	unused, err := u1.AddActivity(ctx, "Временная")
	if err != nil {
		t.Fatal(err)
	}
	if err := u1.DeleteActivity(ctx, unused.ID); err != nil {
		t.Fatalf("delete unused: %v", err)
	}
	all, _ := u1.Activities(ctx, true)
	for _, a := range all {
		if a.ID == unused.ID {
			t.Fatal("deleted activity still exists")
		}
	}
}
