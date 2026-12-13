package httpapi

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/hisho-123/random_typing_backend/internal/adapter/security"
	"github.com/hisho-123/random_typing_backend/internal/domain"
)

const validJSON = `{"playUserId":"42","durationSeconds":60,"alphabet":[{"letter":"a","totalCount":1,"correctCount":1,"correctDurationMs":200}],"hiragana":[{"unit":"か","attemptCount":1,"completedCount":1,"cleanCount":1,"completedDurationMs":300}]}`

func TestBU05_StrictJSON(t *testing.T) {
	tests := []struct {
		name, body string
		status     int
	}{
		{"valid", validJSON, 200}, {"trailingWhitespace", validJSON + " \n\t", 200},
		{"rootUnknown", strings.Replace(validJSON, `"playUserId"`, `"unknown":0,"playUserId"`, 1), 400},
		{"rootDuplicate", strings.Replace(validJSON, `"playUserId"`, `"playUserId":"42","playUserId"`, 1), 400},
		{"escapedDuplicate", strings.Replace(validJSON, `"playUserId"`, `"play\u0055serId":"42","playUserId"`, 1), 400},
		{"letterUnknown", strings.Replace(validJSON, `"letter"`, `"extra":1,"letter"`, 1), 400},
		{"letterDuplicate", strings.Replace(validJSON, `"totalCount"`, `"totalCount":1,"totalCount"`, 1), 400},
		{"unitUnknown", strings.Replace(validJSON, `"unit"`, `"extra":1,"unit"`, 1), 400},
		{"unitDuplicate", strings.Replace(validJSON, `"attemptCount"`, `"attemptCount":1,"attemptCount"`, 1), 400},
		{"missingRoot", strings.Replace(validJSON, `"durationSeconds":60,`, "", 1), 400},
		{"missingLetter", strings.Replace(validJSON, `"correctCount":1,`, "", 1), 400},
		{"missingUnit", strings.Replace(validJSON, `"cleanCount":1,`, "", 1), 400},
		{"nullID", strings.Replace(validJSON, `"42"`, `null`, 1), 400},
		{"nullDuration", strings.Replace(validJSON, `:60`, `:null`, 1), 400},
		{"nullArray", strings.Replace(validJSON, `[{"letter":"a","totalCount":1,"correctCount":1,"correctDurationMs":200}]`, `null`, 1), 400},
		{"nullRow", strings.Replace(validJSON, `{"letter":"a","totalCount":1,"correctCount":1,"correctDurationMs":200}`, `null`, 1), 400},
		{"nullCounter", strings.Replace(validJSON, `"correctCount":1`, `"correctCount":null`, 1), 400},
		{"fraction", strings.Replace(validJSON, `"totalCount":1`, `"totalCount":1.0`, 1), 400},
		{"overflow", strings.Replace(validJSON, `"totalCount":1`, `"totalCount":9223372036854775808`, 1), 400},
		{"stringCounter", strings.Replace(validJSON, `"totalCount":1`, `"totalCount":"1"`, 1), 400},
		{"booleanCounter", strings.Replace(validJSON, `"totalCount":1`, `"totalCount":true`, 1), 400},
		{"arrayObject", strings.Replace(validJSON, `"alphabet":[`, `"alphabet":{`, 1), 400},
		{"rootNull", `null`, 400}, {"rootArray", `[]`, 400}, {"rootPrimitive", `0`, 400}, {"extraValue", validJSON + `{}`, 400}, {"extraNull", validJSON + `null`, 400}, {"trailingGarbage", validJSON + `x`, 400}, {"caseAlias", strings.Replace(validJSON, `playUserId`, `PlayUserId`, 1), 400}, {"truncated", validJSON[:len(validJSON)-1], 400}, {"empty", "", 400}, {"invalidUTF8", string([]byte{0xff}), 400},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest("PUT", "/", strings.NewReader(tc.body))
			r.Header.Set("Content-Type", "application/json; charset=utf-8")
			w := httptest.NewRecorder()
			var v domain.Result
			ok := decode(w, r, &v)
			if ok != (tc.status == 200) || w.Code != tc.status {
				t.Fatalf("ok=%v status=%d body=%s", ok, w.Code, w.Body.String())
			}
		})
	}
}

type failingBody struct{}

func (failingBody) Read([]byte) (int, error) { return 0, errors.New("private body details") }
func (failingBody) Close() error             { return nil }
func TestBU05_BodyAndMedia(t *testing.T) {
	for _, tc := range []struct {
		media, body string
		want        int
	}{{"text/plain", validJSON, 415}, {"", validJSON, 415}, {"application/json;invalid", validJSON, 415}, {"application/json", validJSON + strings.Repeat(" ", MaxBodyBytes-len(validJSON)), 200}, {"application/json", validJSON + strings.Repeat(" ", MaxBodyBytes-len(validJSON)+1), 413}} {
		r := httptest.NewRequest("PUT", "/", strings.NewReader(tc.body))
		r.Header.Set("Content-Type", tc.media)
		w := httptest.NewRecorder()
		var result domain.Result
		decode(w, r, &result)
		if w.Code != tc.want {
			t.Fatal(w.Code, w.Body.String())
		}
	}
	r := httptest.NewRequest("PUT", "/", nil)
	r.Header.Set("Content-Type", "application/json")
	r.Body = failingBody{}
	w := httptest.NewRecorder()
	var result domain.Result
	if decode(w, r, &result) || w.Code != 400 || strings.Contains(w.Body.String(), "private") {
		t.Fatal(w.Code, w.Body.String())
	}
}
func TestBU05_ErrorMapping(t *testing.T) {
	for _, tc := range []struct {
		err    error
		status int
		code   string
	}{{domain.InvalidInput, 400, "invalid_input"}, {domain.InvalidCurrentPassword, 400, "invalid_current_password"}, {domain.Unauthorized, 401, "unauthorized"}, {domain.InvalidCredentials, 401, "invalid_credentials"}, {domain.LoginIDTaken, 409, "login_id_taken"}, {domain.AccountChanged, 409, "account_changed"}, {domain.ResultConflict, 409, "result_conflict"}, {domain.StatsLimitReached, 409, "stats_limit_reached"}, {domain.Unavailable, 503, "unavailable"}, {domain.Error("unexpected-secret"), 500, "internal_error"}, {errors.New("database-password"), 500, "internal_error"}} {
		w := httptest.NewRecorder()
		fail(w, tc.err)
		if w.Code != tc.status || strings.TrimSpace(w.Body.String()) != `{"code":"`+tc.code+`"}` {
			t.Fatal(w.Code, w.Body.String())
		}
	}
}
func TestBI02_TrustedProxyBoundary(t *testing.T) {
	h := &Handler{config: Config{TrustedProxies: []netip.Prefix{netip.MustParsePrefix("127.0.0.1/32"), netip.MustParsePrefix("::1/128")}}}
	for _, tc := range []struct {
		peer, source string
		want         bool
	}{{"127.0.0.1:123", "192.0.2.1", true}, {"[::1]:123", "::ffff:192.0.2.1", true}, {"bad", "192.0.2.1", false}, {"bad:123", "192.0.2.1", false}, {"192.0.2.1:123", "198.51.100.1", false}, {"127.0.0.1:123", "", false}, {"127.0.0.1:123", "192.0.2.1, 198.51.100.1", false}, {"127.0.0.1:123", "fe80::1%lo0", false}} {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = tc.peer
		r.Header.Set("X-Real-IP", tc.source)
		r.Header.Set("X-Forwarded-For", "spoofed")
		_, ok := h.source(r)
		if ok != tc.want {
			t.Fatal(tc, ok)
		}
	}
	r := httptest.NewRequest("GET", "/", nil)
	r.RemoteAddr = "127.0.0.1:123"
	r.Header.Add("X-Real-IP", "192.0.2.1")
	r.Header.Add("X-Real-IP", "198.51.100.1")
	if _, ok := h.source(r); ok {
		t.Fatal("duplicate source trusted")
	}
}
func TestBI01_CookieAndConfiguration(t *testing.T) {
	r := httptest.NewRequest("GET", "/", nil)
	if cookie(r) != "" {
		t.Fatal("unset cookie")
	}
	r.AddCookie(&http.Cookie{Name: CookieName, Value: "one"})
	if cookie(r) != "one" {
		t.Fatal("cookie")
	}
	r.AddCookie(&http.Cookie{Name: CookieName, Value: "two"})
	if cookie(r) != "" {
		t.Fatal("ambiguous cookie")
	}
	w := httptest.NewRecorder()
	clearCookie(w)
	c := w.Result().Cookies()[0]
	if c.Name != CookieName || c.MaxAge != -1 || !c.Secure || !c.HttpOnly || c.Domain != "" || c.Path != "/" || c.SameSite != http.SameSiteStrictMode {
		t.Fatal(c)
	}
	w = httptest.NewRecorder()
	setCookie(w, "token", time.Unix(100, 0))
	if len(w.Result().Cookies()) != 1 {
		t.Fatal("missing cookie")
	}
	for _, origin := range []string{"", "http://example.com", "https://example.com/", "https://user@example.com", "https://example.com?x=y", "https://example.com#x", "%"} {
		if _, err := New(nil, security.NewLimiter(), Config{PublicOrigin: origin, TrustedProxies: []netip.Prefix{netip.MustParsePrefix("127.0.0.1/32")}}); err == nil {
			t.Fatal(origin)
		}
	}
	if _, err := New(nil, security.NewLimiter(), Config{PublicOrigin: "https://example.com"}); err == nil {
		t.Fatal("missing trust")
	}
}
func TestBI01_MiddlewareSafeFailure(t *testing.T) {
	h, err := New(nil, security.NewLimiter(), Config{PublicOrigin: "https://example.com", TrustedProxies: []netip.Prefix{netip.MustParsePrefix("127.0.0.1/32")}})
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest("GET", "/api/v1/me", nil)
	r.RemoteAddr = "127.0.0.1:123"
	r.Header.Set("X-Real-IP", "192.0.2.1")
	r.AddCookie(&http.Cookie{Name: CookieName, Value: "cause-nil-service"})
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 500 || !strings.Contains(w.Body.String(), "internal_error") {
		t.Fatal(w.Code, w.Body.String())
	}
	rw := &responseWriter{ResponseWriter: httptest.NewRecorder()}
	rw.WriteHeader(201)
	rw.WriteHeader(500)
	if rw.status != 201 {
		t.Fatal(rw.status)
	}
	rw = &responseWriter{ResponseWriter: httptest.NewRecorder()}
	if _, err := io.Copy(rw, bytes.NewBufferString("ok")); err != nil || rw.status != 200 {
		t.Fatal(err)
	}
}
