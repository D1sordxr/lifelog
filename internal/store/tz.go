package store

import (
	"errors"
	"strings"
	"sync"
	"time"
)

var locCache sync.Map // string → *time.Location

// LoadLocation загружает IANA-пояс с кэшированием.
func LoadLocation(name string) (*time.Location, error) {
	name = strings.TrimSpace(name)
	if name == "" || name == "Local" {
		return nil, errors.New("укажи часовой пояс IANA, например Asia/Yerevan")
	}
	if v, ok := locCache.Load(name); ok {
		return v.(*time.Location), nil
	}
	loc, err := time.LoadLocation(name)
	if err != nil {
		return nil, errors.New("неизвестный часовой пояс: " + name)
	}
	locCache.Store(name, loc)
	return loc, nil
}

// ResolveLocation возвращает IANA-пояс по имени или fallback, если имя пусто или невалидно.
func ResolveLocation(name string, fallback *time.Location) *time.Location {
	if name != "" {
		if loc, err := LoadLocation(name); err == nil {
			return loc
		}
	}
	if fallback != nil {
		return fallback
	}
	return time.UTC
}

// CanonicalTZ возвращает IANA-имя пояса, если loc — настоящий IANA-пояс (не Local и не FixedZone).
func CanonicalTZ(loc *time.Location) string {
	if loc == nil || loc == time.Local {
		return ""
	}
	name := loc.String()
	if _, err := LoadLocation(name); err != nil {
		return ""
	}
	return name
}
