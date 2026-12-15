package ru

import "testing"

func TestDaysAgo(t *testing.T) {
	cases := []struct {
		n    int
		want string
	}{
		{-1, "сегодня"},
		{0, "сегодня"},
		{1, "вчера"},
		{2, "2 дня назад"},
		{4, "4 дня назад"},
		{5, "5 дней назад"},
		{11, "11 дней назад"},
		{12, "12 дней назад"},
		{14, "14 дней назад"},
		{20, "20 дней назад"},
		{21, "21 день назад"},
		{22, "22 дня назад"},
		{25, "25 дней назад"},
		{111, "111 дней назад"},
	}
	for _, c := range cases {
		if got := DaysAgo(c.n); got != c.want {
			t.Errorf("DaysAgo(%d) = %q, want %q", c.n, got, c.want)
		}
	}
}
