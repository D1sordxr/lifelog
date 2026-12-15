package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

// OwnerID — пользователь, которому принадлежат дни, записанные без входа
// (локальный режим без Telegram и данные до миграции 0002).
const OwnerID int64 = 1

// User — пользователь журнала.
type User struct {
	ID        int64
	TGID      int64 // 0 — ещё не привязан к Telegram
	Username  string
	TZ        string // IANA-пояс пользователя; пусто = пояс сервера
	CreatedAt time.Time
}

func scanUser(sc scanner) (*User, error) {
	var (
		u       User
		tgID    sql.NullInt64
		name    sql.NullString
		tz      sql.NullString
		created nullTime
	)
	if err := sc.Scan(&u.ID, &tgID, &name, &tz, &created); err != nil {
		return nil, err
	}
	u.TGID = tgID.Int64
	u.Username = name.String
	u.TZ = tz.String
	if created.t != nil {
		u.CreatedAt = *created.t
	}
	return &u, nil
}

// UserByID — пользователь по id или ErrUserNotFound.
func (s *Store) UserByID(ctx context.Context, id int64) (*User, error) {
	u, err := scanUser(s.db.QueryRowContext(ctx, `SELECT id, tg_id, username, tz, created_at FROM users WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrUserNotFound
	}
	return u, err
}

// ErrUserNotFound — нет такого пользователя.
var ErrUserNotFound = errors.New("пользователь не найден")

// TelegramUser находит или создаёт пользователя по Telegram id и обновляет username.
// claimOwner: если пользователя с таким tg_id ещё нет, он занимает строку OwnerID,
// пока она не привязана к Telegram (так владелец получает свои старые записи).
func (s *Store) TelegramUser(ctx context.Context, tgID int64, username string, claimOwner bool) (*User, error) {
	username = strings.TrimPrefix(username, "@")
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	u, err := scanUser(tx.QueryRowContext(ctx, `SELECT id, tg_id, username, tz, created_at FROM users WHERE tg_id = ?`, tgID))
	switch {
	case err == nil:
		if u.Username != username {
			if _, err := tx.ExecContext(ctx, `UPDATE users SET username = ? WHERE id = ?`, nullStr(username), u.ID); err != nil {
				return nil, err
			}
			u.Username = username
		}
	case errors.Is(err, sql.ErrNoRows):
		claimed := false
		if claimOwner {
			res, err := tx.ExecContext(ctx, `UPDATE users SET tg_id = ?, username = ? WHERE id = ? AND tg_id IS NULL`, tgID, nullStr(username), OwnerID)
			if err != nil {
				return nil, err
			}
			n, _ := res.RowsAffected()
			claimed = n == 1
		}
		if !claimed {
			if _, err := tx.ExecContext(ctx, `INSERT INTO users (tg_id, username, created_at) VALUES (?, ?, ?)`,
				tgID, nullStr(username), fmtTime(s.now())); err != nil {
				return nil, err
			}
		}
		u, err = scanUser(tx.QueryRowContext(ctx, `SELECT id, tg_id, username, tz, created_at FROM users WHERE tg_id = ?`, tgID))
		if err != nil {
			return nil, err
		}
	default:
		return nil, err
	}
	return u, tx.Commit()
}

// TZ возвращает часовой пояс пользователя (или пояс сервера, если не задан).
func (d *Days) TZ(ctx context.Context) (string, *time.Location, error) {
	return d.tz(ctx, d.s.db)
}

func (d *Days) tz(ctx context.Context, q querier) (string, *time.Location, error) {
	var raw sql.NullString
	err := q.QueryRowContext(ctx, `SELECT tz FROM users WHERE id = ?`, d.uid).Scan(&raw)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", nil, err
	}
	if raw.String != "" {
		return raw.String, ResolveLocation(raw.String, d.s.loc), nil
	}
	return CanonicalTZ(d.s.loc), d.s.loc, nil
}

// SetTZ задаёт часовой пояс пользователя (IANA). Если updateCurrent=true и у пользователя
// есть текущий открытый день, обновляет пояс и у него (прошлые дни не трогаются).
func (d *Days) SetTZ(ctx context.Context, tz string, updateCurrent bool) error {
	tz = strings.TrimSpace(tz)
	if _, err := LoadLocation(tz); err != nil {
		return &InputError{err}
	}
	tx, err := d.s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	res, err := tx.ExecContext(ctx, `UPDATE users SET tz = ? WHERE id = ?`, tz, d.uid)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrUserNotFound
	}
	if updateCurrent {
		last, err := d.latest(ctx, tx)
		if err != nil {
			return err
		}
		if last != nil && last.BedAt == nil {
			if _, err := tx.ExecContext(ctx, `UPDATE days SET tz = ?, updated_at = ? WHERE id = ? AND user_id = ?`,
				tz, fmtTime(d.s.now()), last.ID, d.uid); err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}
