package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
	"unicode/utf8"
)

// Activity — личная активность из справочника пользователя.
type Activity struct {
	ID         int64
	Name       string
	SortOrder  int
	ArchivedAt *time.Time
	CreatedAt  time.Time
	Used       int // сколько дней отмечено этой активностью
}

// ActivityStatus — состояние активности для конкретного дня.
type ActivityStatus struct {
	Activity
	Done  bool
	Last7 int // выполнений за скользящие 7 календарных дней [день-6д, день]
}

const maxActivityNameRunes = 40

func cleanActivityName(name string) (string, error) {
	name = strings.Join(strings.Fields(name), " ")
	if name == "" {
		return "", errors.New("укажи название активности")
	}
	if utf8.RuneCountInString(name) > maxActivityNameRunes {
		return "", errors.New("название активности — не длиннее 40 символов")
	}
	if strings.Contains(name, ",") {
		return "", errors.New("название активности не должно содержать запятую")
	}
	return name, nil
}

// Activities возвращает справочник активностей пользователя (активные первыми, по sort_order).
func (d *Days) Activities(ctx context.Context, includeArchived bool) ([]Activity, error) {
	return d.activities(ctx, d.s.db, includeArchived)
}

func (d *Days) activities(ctx context.Context, q querier, includeArchived bool) ([]Activity, error) {
	query := `SELECT a.id, a.name, a.sort_order, a.archived_at, a.created_at,
		(SELECT COUNT(*) FROM day_activities da WHERE da.activity_id = a.id)
		FROM activities a WHERE a.user_id = ?`
	if !includeArchived {
		query += ` AND a.archived_at IS NULL`
	}
	query += ` ORDER BY a.archived_at IS NOT NULL, a.sort_order ASC, a.id ASC`
	rows, err := q.QueryContext(ctx, query, d.uid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Activity
	for rows.Next() {
		var (
			a        Activity
			archived nullTime
			created  nullTime
		)
		if err := rows.Scan(&a.ID, &a.Name, &a.SortOrder, &archived, &created, &a.Used); err != nil {
			return nil, err
		}
		a.ArchivedAt = archived.t
		if created.t != nil {
			a.CreatedAt = *created.t
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// AddActivity добавляет активность в справочник пользователя.
// Если такая активность есть в архиве — восстанавливает её; если уже активна — ошибка ввода.
func (d *Days) AddActivity(ctx context.Context, name string) (*Activity, error) {
	clean, err := cleanActivityName(name)
	if err != nil {
		return nil, &InputError{err}
	}
	tx, err := d.s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	all, err := d.activities(ctx, tx, true)
	if err != nil {
		return nil, err
	}
	maxOrder := -1
	var archivedMatch *Activity
	for i := range all {
		a := &all[i]
		if a.ArchivedAt == nil && a.SortOrder > maxOrder {
			maxOrder = a.SortOrder
		}
		if strings.EqualFold(a.Name, clean) {
			if a.ArchivedAt == nil {
				return nil, &InputError{errors.New("такая активность уже есть")}
			}
			archivedMatch = a
		}
	}
	if archivedMatch != nil {
		nextOrder := maxOrder + 1
		if _, err := tx.ExecContext(ctx, `UPDATE activities SET name = ?, sort_order = ?, archived_at = NULL WHERE id = ? AND user_id = ?`,
			clean, nextOrder, archivedMatch.ID, d.uid); err != nil {
			return nil, err
		}
		archivedMatch.Name = clean
		archivedMatch.SortOrder = nextOrder
		archivedMatch.ArchivedAt = nil
		return archivedMatch, tx.Commit()
	}

	now := d.s.now().UTC()
	a := &Activity{Name: clean, SortOrder: maxOrder + 1, CreatedAt: now}
	res, err := tx.ExecContext(ctx, `INSERT INTO activities (user_id, name, sort_order, created_at) VALUES (?, ?, ?, ?)`,
		d.uid, a.Name, a.SortOrder, fmtTime(now))
	if err != nil {
		return nil, err
	}
	a.ID, err = res.LastInsertId()
	if err != nil {
		return nil, err
	}
	return a, tx.Commit()
}

// SetActivityArchived отправляет активность в архив или возвращает её из архива.
func (d *Days) SetActivityArchived(ctx context.Context, id int64, archived bool) error {
	tx, err := d.s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if archived {
		res, err := tx.ExecContext(ctx, `UPDATE activities SET archived_at = ? WHERE id = ? AND user_id = ?`,
			fmtTime(d.s.now()), id, d.uid)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNotFound
		}
		return tx.Commit()
	}

	// При восстановлении проверяем, что нет активной с таким же именем, и ставим в конец списка.
	all, err := d.activities(ctx, tx, true)
	if err != nil {
		return err
	}
	var target *Activity
	maxOrder := -1
	for i := range all {
		a := &all[i]
		if a.ID == id {
			target = a
		}
		if a.ArchivedAt == nil && a.SortOrder > maxOrder {
			maxOrder = a.SortOrder
		}
	}
	if target == nil {
		return ErrNotFound
	}
	if target.ArchivedAt == nil {
		return nil
	}
	for _, a := range all {
		if a.ArchivedAt == nil && strings.EqualFold(a.Name, target.Name) {
			return &InputError{errors.New("активность с таким названием уже есть в списке")}
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE activities SET archived_at = NULL, sort_order = ? WHERE id = ? AND user_id = ?`,
		maxOrder+1, id, d.uid); err != nil {
		return err
	}
	return tx.Commit()
}

// MoveActivity сдвигает активную активность вверх (delta < 0) или вниз (delta > 0).
func (d *Days) MoveActivity(ctx context.Context, id int64, delta int) error {
	if delta == 0 {
		return nil
	}
	tx, err := d.s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	active, err := d.activities(ctx, tx, false)
	if err != nil {
		return err
	}
	idx := -1
	for i, a := range active {
		if a.ID == id {
			idx = i
			break
		}
	}
	if idx == -1 {
		var exists int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM activities WHERE id = ? AND user_id = ?`, id, d.uid).Scan(&exists); err != nil {
			return err
		}
		if exists == 0 {
			return ErrNotFound
		}
		return nil
	}
	swap := idx + 1
	if delta < 0 {
		swap = idx - 1
	}
	if swap < 0 || swap >= len(active) {
		return nil
	}
	active[idx], active[swap] = active[swap], active[idx]
	for i, a := range active {
		if _, err := tx.ExecContext(ctx, `UPDATE activities SET sort_order = ? WHERE id = ? AND user_id = ?`, i, a.ID, d.uid); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// RenameActivity переименовывает активность; отметки в истории сохраняются по id.
func (d *Days) RenameActivity(ctx context.Context, id int64, name string) error {
	clean, err := cleanActivityName(name)
	if err != nil {
		return &InputError{err}
	}
	tx, err := d.s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	all, err := d.activities(ctx, tx, true)
	if err != nil {
		return err
	}
	found := false
	for _, a := range all {
		if a.ID == id {
			found = true
			continue
		}
		if strings.EqualFold(a.Name, clean) {
			return &InputError{errors.New("активность с таким названием уже есть")}
		}
	}
	if !found {
		return ErrNotFound
	}
	if _, err := tx.ExecContext(ctx, `UPDATE activities SET name = ? WHERE id = ? AND user_id = ?`, clean, id, d.uid); err != nil {
		return err
	}
	return tx.Commit()
}

// DeleteActivity удаляет активность только если по ней ещё нет ни одной отметки.
func (d *Days) DeleteActivity(ctx context.Context, id int64) error {
	tx, err := d.s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var exists int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM activities WHERE id = ? AND user_id = ?`, id, d.uid).Scan(&exists); err != nil {
		return err
	}
	if exists == 0 {
		return ErrNotFound
	}
	var used int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM day_activities WHERE activity_id = ?`, id).Scan(&used); err != nil {
		return err
	}
	if used > 0 {
		return &InputError{errors.New("у активности уже есть отметки — убери её в архив")}
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM activities WHERE id = ? AND user_id = ?`, id, d.uid); err != nil {
		return err
	}
	return tx.Commit()
}

// ToggleActivity включает или снимает отметку активности за день.
func (d *Days) ToggleActivity(ctx context.Context, dayID, activityID int64) (bool, error) {
	tx, err := d.s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()

	if _, err := d.get(ctx, tx, dayID); err != nil {
		return false, err
	}
	var owned int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM activities WHERE id = ? AND user_id = ?`, activityID, d.uid).Scan(&owned); err != nil {
		return false, err
	}
	if owned == 0 {
		return false, ErrNotFound
	}

	res, err := tx.ExecContext(ctx, `DELETE FROM day_activities WHERE day_id = ? AND activity_id = ?`, dayID, activityID)
	if err != nil {
		return false, err
	}
	removed, _ := res.RowsAffected()
	done := false
	if removed == 0 {
		if _, err := tx.ExecContext(ctx, `INSERT INTO day_activities (day_id, activity_id) VALUES (?, ?)`, dayID, activityID); err != nil {
			return false, err
		}
		done = true
	}
	if _, err := tx.ExecContext(ctx, `UPDATE days SET updated_at = ? WHERE id = ? AND user_id = ?`, fmtTime(d.s.now()), dayID, d.uid); err != nil {
		return false, err
	}
	return done, tx.Commit()
}

// ActivityLast7 — сколько раз активность отмечена за скользящие 7 календарных дней [asOf-6д, asOf].
func (d *Days) ActivityLast7(ctx context.Context, activityID int64, asOf time.Time) (int, error) {
	_, userLoc, err := d.TZ(ctx)
	if err != nil {
		return 0, err
	}
	return d.ActivityLast7OnDate(ctx, activityID, asOf.In(userLoc).Format("2006-01-02"))
}

// ActivityLast7OnDate — выполнений активности за скользящие 7 календарных дней [refDate-6д, refDate].
func (d *Days) ActivityLast7OnDate(ctx context.Context, activityID int64, refDate string) (int, error) {
	refT, err := time.Parse("2006-01-02", refDate)
	if err != nil {
		return 0, err
	}
	_, userLoc, err := d.TZ(ctx)
	if err != nil {
		return 0, err
	}
	weekStartDate := refT.AddDate(0, 0, -6).Format("2006-01-02")
	rows, err := d.s.db.QueryContext(ctx, `SELECT dy.wake_at, dy.tz FROM day_activities da
		JOIN days dy ON dy.id = da.day_id
		WHERE dy.user_id = ? AND da.activity_id = ? AND dy.wake_at >= ? AND dy.wake_at < ?`,
		d.uid, activityID, fmtTime(refT.Add(-8*24*time.Hour)), fmtTime(refT.Add(50*time.Hour)))
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	n := 0
	for rows.Next() {
		var (
			wake nullTime
			tzNm sql.NullString
		)
		if err := rows.Scan(&wake, &tzNm); err != nil {
			return 0, err
		}
		if wake.t == nil {
			continue
		}
		ld := wake.t.In(ResolveLocation(tzNm.String, userLoc)).Format("2006-01-02")
		if ld >= weekStartDate && ld <= refDate {
			n++
		}
	}
	return n, rows.Err()
}

// DayActivities возвращает список активностей для экрана дня: все активные плюс
// архивные, которые были отмечены именно в этот день, со статусом и счётчиком за 7 дней.
func (d *Days) DayActivities(ctx context.Context, day *Day) ([]ActivityStatus, error) {
	all, err := d.activities(ctx, d.s.db, true)
	if err != nil || len(all) == 0 {
		return nil, err
	}
	_, userLoc, err := d.TZ(ctx)
	if err != nil {
		return nil, err
	}

	doneSet := map[int64]bool{}
	rows, err := d.s.db.QueryContext(ctx, `SELECT activity_id FROM day_activities WHERE day_id = ?`, day.ID)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var aid int64
		if err := rows.Scan(&aid); err != nil {
			rows.Close()
			return nil, err
		}
		doneSet[aid] = true
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	refDate := day.LocalDate(userLoc)
	refT, _ := time.Parse("2006-01-02", refDate)
	weekStartDate := refT.AddDate(0, 0, -6).Format("2006-01-02")
	counts := map[int64]int{}
	crows, err := d.s.db.QueryContext(ctx, `SELECT da.activity_id, dy.wake_at, dy.tz FROM day_activities da
		JOIN days dy ON dy.id = da.day_id
		WHERE dy.user_id = ? AND dy.wake_at >= ? AND dy.wake_at < ?`,
		d.uid, fmtTime(refT.Add(-8*24*time.Hour)), fmtTime(refT.Add(50*time.Hour)))
	if err != nil {
		return nil, err
	}
	for crows.Next() {
		var (
			aid  int64
			wake nullTime
			tzNm sql.NullString
		)
		if err := crows.Scan(&aid, &wake, &tzNm); err != nil {
			crows.Close()
			return nil, err
		}
		if wake.t == nil {
			continue
		}
		ld := wake.t.In(ResolveLocation(tzNm.String, userLoc)).Format("2006-01-02")
		if ld >= weekStartDate && ld <= refDate {
			counts[aid]++
		}
	}
	crows.Close()
	if err := crows.Err(); err != nil {
		return nil, err
	}

	var out []ActivityStatus
	for _, a := range all {
		if a.ArchivedAt != nil && !doneSet[a.ID] {
			continue
		}
		out = append(out, ActivityStatus{
			Activity: a,
			Done:     doneSet[a.ID],
			Last7:    counts[a.ID],
		})
	}
	return out, nil
}

// attachActivities подгружает названия отмеченных активностей для набора записей пакетами.
func (d *Days) attachActivities(ctx context.Context, entries []Entry) error {
	const chunk = 500
	for start := 0; start < len(entries); start += chunk {
		part := entries[start:min(start+chunk, len(entries))]
		idxByID := make(map[int64]int, len(part))
		args := make([]any, 0, len(part)+1)
		args = append(args, d.uid)
		placeholders := make([]string, len(part))
		for i, e := range part {
			idxByID[e.ID] = i
			args = append(args, e.ID)
			placeholders[i] = "?"
		}
		q := `SELECT da.day_id, a.name FROM day_activities da
			JOIN activities a ON a.id = da.activity_id
			WHERE a.user_id = ? AND da.day_id IN (` + strings.Join(placeholders, ",") + `)
			ORDER BY a.archived_at IS NOT NULL, a.sort_order ASC, a.id ASC`
		rows, err := d.s.db.QueryContext(ctx, q, args...)
		if err != nil {
			return err
		}
		for rows.Next() {
			var (
				dayID int64
				name  string
			)
			if err := rows.Scan(&dayID, &name); err != nil {
				rows.Close()
				return err
			}
			if i, ok := idxByID[dayID]; ok {
				part[i].Activities = append(part[i].Activities, name)
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
	}
	return nil
}

// ensureActivityTx находит активность по имени (без учёта регистра) или создаёт новую в транзакции импорта.
func (d *Days) ensureActivityTx(ctx context.Context, tx *sql.Tx, name string, now time.Time) (int64, error) {
	clean, err := cleanActivityName(name)
	if err != nil {
		return 0, err
	}
	all, err := d.activities(ctx, tx, true)
	if err != nil {
		return 0, err
	}
	maxOrder := -1
	for _, a := range all {
		if a.ArchivedAt == nil && a.SortOrder > maxOrder {
			maxOrder = a.SortOrder
		}
		if strings.EqualFold(a.Name, clean) {
			return a.ID, nil
		}
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO activities (user_id, name, sort_order, created_at) VALUES (?, ?, ?, ?)`,
		d.uid, clean, maxOrder+1, fmtTime(now))
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}
