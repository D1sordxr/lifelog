package web

import (
	"bytes"
	"log"
	"net/url"
	"strings"
	"testing"
)

// Входы и события PIN пишутся в лог, а секреты — нет.
func TestAuditLog(t *testing.T) {
	var buf bytes.Buffer
	prev := log.Writer()
	log.SetOutput(&buf)
	defer log.SetOutput(prev)

	e := newTGEnv(t)
	stranger := e.initData(999, "nosy")
	e.req("POST", "/auth/telegram", "", url.Values{"init_data": {stranger}}, nil)

	link := e.initData(111, "")
	resp, _ := e.req("POST", "/auth/telegram", "", url.Values{"init_data": {link}}, nil)
	sessVal := cookieOf(resp, sessionCookie)
	sess := sessionCookie + "=" + sessVal
	e.req("POST", "/pin", sess, url.Values{"pin": {testPIN}, "pin2": {testPIN}}, nil)
	e.req("POST", "/auth/telegram", sess, url.Values{"init_data": {e.initData(111, "")}}, nil) // повторное открытие
	e.req("POST", "/pin", sess, url.Values{"pin": {"000000"}}, nil)
	resp, _ = e.req("POST", "/pin", sess, url.Values{"pin": {testPIN}}, nil)
	unlocked := sess + "; " + unlockCookie + "=" + cookieOf(resp, unlockCookie)
	resp, _ = e.req("POST", "/pin/change", unlocked, url.Values{"old": {testPIN}, "pin": {"246802"}, "pin2": {"246802"}}, nil)
	unlocked = sess + "; " + unlockCookie + "=" + cookieOf(resp, unlockCookie) // смена выдаёт новую разблокировку
	e.req("POST", "/pin/lock", unlocked, url.Values{}, nil)

	out := buf.String()
	for _, want := range []string{
		"auth: user 999 not allowed @nosy",
		"auth: login user 111 (new session)",
		"pin: set by user 111",
		"auth: open user 111 (existing session)",
		"pin: unlock wrong, user 111, attempts left 4",
		"pin: unlock ok, user 111",
		"pin: change ok, user 111",
		"pin: locked by user 111",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("log lacks %q", want)
		}
	}
	for _, secret := range []string{testPIN, "246802", "000000", botToken, sessVal, url.QueryEscape(link), "hash="} {
		if strings.Contains(out, secret) {
			t.Errorf("log leaks %q", secret)
		}
	}
	if t.Failed() {
		t.Log(out)
	}
}
