//go:build integration

package httpapi_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hisho-123/random_typing_backend/internal/adapter/httpapi"
	"github.com/hisho-123/random_typing_backend/internal/adapter/postgres"
	"github.com/hisho-123/random_typing_backend/internal/adapter/security"
	"github.com/hisho-123/random_typing_backend/internal/domain"
	"github.com/hisho-123/random_typing_backend/internal/usecase"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
)

const password = "a-calm-private-password-123"
const newPassword = "a-different-private-password-456"
const origin = "https://typing.example"
const resultID = "12345678-1234-4234-8234-123456789abc"

type fixedClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *fixedClock) Now() time.Time    { c.mu.Lock(); defer c.mu.Unlock(); return c.now }
func (c *fixedClock) Set(now time.Time) { c.mu.Lock(); defer c.mu.Unlock(); c.now = now }

type logBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (b *logBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.Write(p)
}
func (b *logBuffer) String() string { b.mu.Lock(); defer b.mu.Unlock(); return b.b.String() }

type fixture struct {
	t       *testing.T
	store   *postgres.Store
	service *usecase.Service
	h       http.Handler
	clock   *fixedClock
	logs    *logBuffer
	source  atomic.Uint64
}

func setup(t *testing.T) *fixture {
	t.Helper()
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Fatal("integration requires dedicated TEST_DATABASE_URL")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	base, err := sql.Open("pgx", url)
	if err != nil {
		t.Fatal(err)
	}
	var random [12]byte
	if _, err = rand.Read(random[:]); err != nil {
		t.Fatal(err)
	}
	schema := "typing_test_" + hex.EncodeToString(random[:])
	if _, err = base.ExecContext(ctx, "CREATE SCHEMA "+schema); err != nil {
		base.Close()
		t.Fatal(err)
	}
	config, err := pgx.ParseConfig(url)
	if err != nil {
		t.Fatal(err)
	}
	config.RuntimeParams["search_path"] = schema
	db := sql.OpenDB(stdlib.GetConnector(*config))
	db.SetMaxOpenConns(8)
	t.Cleanup(func() {
		db.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if _, err := base.ExecContext(ctx, "DROP SCHEMA "+schema+" CASCADE"); err != nil {
			t.Errorf("cleanup: %v", err)
		}
		base.Close()
	})
	clock := &fixedClock{now: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)}
	store := &postgres.Store{DB: db, Clock: clock}
	if err = store.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if err = store.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	service, err := usecase.New(store, security.Passwords{}, security.Tokens{}, clock)
	if err != nil {
		t.Fatal(err)
	}
	logs := &logBuffer{}
	h, err := httpapi.New(service, security.NewLimiter(), httpapi.Config{PublicOrigin: origin, TrustedProxies: []netip.Prefix{netip.MustParsePrefix("127.0.0.1/32")}, Logger: slog.New(slog.NewJSONHandler(logs, nil))})
	if err != nil {
		t.Fatal(err)
	}
	return &fixture{t: t, store: store, service: service, h: h, clock: clock, logs: logs}
}
func (f *fixture) request(method, path string, body any, session *http.Cookie) *httptest.ResponseRecorder {
	var raw string
	switch v := body.(type) {
	case string:
		raw = v
	case nil:
	default:
		b, err := json.Marshal(v)
		if err != nil {
			f.t.Fatal(err)
		}
		raw = string(b)
	}
	req := httptest.NewRequest(method, "https://typing.example/api/v1"+path, strings.NewReader(raw))
	req.RemoteAddr = "127.0.0.1:45678"
	req.Header.Set("Origin", origin)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Real-IP", fmt.Sprintf("192.0.%d.%d", f.source.Load()/250, (f.source.Add(1)%250)+1))
	if session != nil {
		req.AddCookie(session)
	}
	w := httptest.NewRecorder()
	f.h.ServeHTTP(w, req)
	return w
}
func mustStatus(t *testing.T, w *httptest.ResponseRecorder, want int) {
	t.Helper()
	if w.Code != want {
		t.Fatalf("status=%d want=%d body=%s", w.Code, want, w.Body.String())
	}
	if w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("missing no-store")
	}
}
func mustCode(t *testing.T, w *httptest.ResponseRecorder, status int, code string) {
	t.Helper()
	mustStatus(t, w, status)
	if strings.TrimSpace(w.Body.String()) != fmt.Sprintf(`{"code":%q}`, code) {
		t.Fatalf("body=%s", w.Body.String())
	}
}
func (f *fixture) register(id string) usecase.User {
	f.t.Helper()
	w := f.request("POST", "/users", map[string]string{"loginId": id, "password": password}, nil)
	mustStatus(f.t, w, 201)
	var u usecase.User
	if err := json.Unmarshal(w.Body.Bytes(), &u); err != nil {
		f.t.Fatal(err)
	}
	return u
}
func (f *fixture) login(id, pw string) *http.Cookie {
	f.t.Helper()
	w := f.request("POST", "/sessions", map[string]string{"loginId": id, "password": pw}, nil)
	mustStatus(f.t, w, 200)
	cookies := w.Result().Cookies()
	if len(cookies) != 1 {
		f.t.Fatal(cookies)
	}
	return cookies[0]
}
func payload(id string) domain.Result {
	return domain.Result{PlayUserID: id, DurationSeconds: 60, Alphabet: []domain.LetterDelta{{Letter: "a", TotalCount: 1, CorrectCount: 1, CorrectDurationMs: 200}, {Letter: "k", TotalCount: 1, CorrectCount: 1, CorrectDurationMs: 100}}, Hiragana: []domain.HiraganaDelta{{Unit: "か", AttemptCount: 1, CompletedCount: 1, CleanCount: 1, CompletedDurationMs: 300}}}
}
func (f *fixture) snapshot() string {
	f.t.Helper()
	var b strings.Builder
	for _, table := range []string{"users", "auth_sessions", "user_letter_stats", "user_hiragana_stats", "typing_result_receipts"} {
		var s string
		if err := f.store.DB.QueryRow("SELECT COALESCE(jsonb_agg(to_jsonb(t) ORDER BY to_jsonb(t)::text),'[]'::jsonb)::text FROM " + table + " t").Scan(&s); err != nil {
			f.t.Fatal(err)
		}
		b.WriteString(table + ":" + s + "\n")
	}
	return b.String()
}
func (f *fixture) assertCount(table string, want int) {
	f.t.Helper()
	var n int
	if err := f.store.DB.QueryRow("SELECT count(*) FROM " + table).Scan(&n); err != nil || n != want {
		f.t.Fatalf("%s count=%d want=%d err=%v", table, n, want, err)
	}
}
func TestBI01_RegistrationCredentialsCookieExpiryAndLogs(t *testing.T) {
	f := setup(t)
	u := f.register("typist_01")
	mustCode(t, f.request("POST", "/users", map[string]string{"loginId": "TYPIST_01", "password": password}, nil), 409, "login_id_taken")
	for _, id := range []string{"unknown_id", "typist_01"} {
		mustCode(t, f.request("POST", "/sessions", map[string]string{"loginId": id, "password": "an-incorrect-private-password"}, nil), 401, "invalid_credentials")
	}
	c := f.login("TYPIST_01", password)
	if c.Name != httpapi.CookieName || c.Path != "/" || !c.Secure || !c.HttpOnly || c.SameSite != http.SameSiteStrictMode || c.Domain != "" || c.MaxAge != 604800 {
		t.Fatalf("cookie=%+v", c)
	}
	var hash string
	var digest []byte
	var created, expires time.Time
	if err := f.store.DB.QueryRow("SELECT password_hash FROM users WHERE id=$1", u.ID).Scan(&hash); err != nil {
		t.Fatal(err)
	}
	if err := f.store.DB.QueryRow("SELECT token_digest,created_at,expires_at FROM auth_sessions").Scan(&digest, &created, &expires); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(hash, "$argon2id$v=19$m=19456,t=2,p=1$") || strings.Contains(hash, password) || len(digest) != 32 || expires.Sub(created) != 7*24*time.Hour {
		t.Fatal("stored secrets or expiry invalid")
	}
	mustStatus(t, f.request("GET", "/me", nil, c), 200)
	f.clock.Set(expires.Add(-time.Millisecond))
	mustStatus(t, f.request("GET", "/me", nil, c), 200)
	f.clock.Set(expires)
	mustCode(t, f.request("GET", "/me", nil, c), 401, "unauthorized")
	for _, secret := range []string{password, c.Value, hash, hex.EncodeToString(digest), "typist_01"} {
		if strings.Contains(f.logs.String(), secret) {
			t.Fatalf("secret in logs: %q", secret)
		}
	}
	// 要求側の URL・ヘッダーはログ値として採用せず、経路テンプレートだけを残す。
	mustCode(t, f.request("PUT", "/me/typing-results/password-in-url", payload(u.ID), c), 400, "invalid_input")
	if strings.Contains(f.logs.String(), "password-in-url") || !strings.Contains(f.logs.String(), "PUT /api/v1/me/typing-results/{resultId}") {
		t.Fatal(f.logs.String())
	}
	if err := f.store.DeleteExpiredSessions(context.Background()); err != nil {
		t.Fatal(err)
	}
	f.assertCount("auth_sessions", 0)
}
func TestBI02_ChangeDeletionAndLogout(t *testing.T) {
	f := setup(t)
	a := f.register("account_a")
	b := f.register("account_b")
	ca := f.login(a.LoginID, password)
	ca2 := f.login(a.LoginID, password)
	cb := f.login(b.LoginID, password)
	mustStatus(t, f.request("PUT", "/me/typing-results/"+resultID, payload(a.ID), ca), 204)
	before := f.snapshot()
	for _, op := range []struct {
		method, path string
		body         any
	}{{"PUT", "/me/password", map[string]string{"currentPassword": "wrong-password-123", "newPassword": newPassword}}, {"POST", "/me/deletion", map[string]string{"currentPassword": "wrong-password-123"}}} {
		mustCode(t, f.request(op.method, op.path, op.body, ca), 400, "invalid_current_password")
		if f.snapshot() != before {
			t.Fatal("failed password mutated DB")
		}
	}
	w := f.request("PUT", "/me/password", map[string]string{"currentPassword": password, "newPassword": newPassword}, ca)
	mustStatus(t, w, 204)
	if w.Result().Cookies()[0].MaxAge != -1 {
		t.Fatal("cookie not deleted")
	}
	for _, c := range []*http.Cookie{ca, ca2} {
		mustCode(t, f.request("GET", "/me", nil, c), 401, "unauthorized")
	}
	mustStatus(t, f.request("GET", "/me", nil, cb), 200)
	mustCode(t, f.request("POST", "/sessions", map[string]string{"loginId": a.LoginID, "password": password}, nil), 401, "invalid_credentials")
	ca = f.login(a.LoginID, newPassword)
	mustStatus(t, f.request("POST", "/me/deletion", map[string]string{"currentPassword": newPassword}, ca), 204)
	for _, table := range []string{"user_letter_stats", "user_hiragana_stats", "typing_result_receipts"} {
		f.assertCount(table, 0)
	}
	f.assertCount("users", 1)
	f.assertCount("auth_sessions", 1)
	mustStatus(t, f.request("GET", "/me", nil, cb), 200)
	for _, c := range []*http.Cookie{ca, nil, cb, cb} {
		w := f.request("DELETE", "/sessions/current", nil, c)
		mustStatus(t, w, 204)
		if w.Result().Cookies()[0].MaxAge != -1 {
			t.Fatal("cookie not cleared")
		}
	}
	f.assertCount("auth_sessions", 0)
}
func TestBI02_LoginRotation(t *testing.T) {
	f := setup(t)
	a := f.register("rotation_a")
	b := f.register("rotation_b")
	ca := f.login(a.LoginID, password)
	cb := f.login(b.LoginID, password)
	w := f.request("POST", "/sessions", map[string]string{"loginId": b.LoginID, "password": password}, ca)
	mustStatus(t, w, 200)
	mustCode(t, f.request("GET", "/me", nil, ca), 401, "unauthorized")
	mustStatus(t, f.request("GET", "/me", nil, cb), 200)
	mustStatus(t, f.request("GET", "/me", nil, w.Result().Cookies()[0]), 200)
	f.assertCount("auth_sessions", 2)
}
func TestBI02_OriginProxyAndRateLimit(t *testing.T) {
	f := setup(t)
	send := func(body, src, idOrigin, peer string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", "https://typing.example/api/v1/sessions", strings.NewReader(body))
		r.RemoteAddr = peer
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-Real-IP", src)
		if idOrigin != "" {
			r.Header.Set("Origin", idOrigin)
		}
		w := httptest.NewRecorder()
		f.h.ServeHTTP(w, r)
		return w
	}
	raw := `{"loginId":"unknown","password":"a-calm-private-password-123"}`
	for _, s := range []string{"", "null", "https://evil.example", origin + "/"} {
		mustCode(t, send(raw, "192.0.2.1", s, "127.0.0.1:123"), 403, "invalid_origin")
	}
	mustCode(t, send(raw, "192.0.2.1", origin, "203.0.113.1:123"), 400, "invalid_input")
	for _, src := range []string{"", "192.0.2.1, 192.0.2.2", "spoof"} {
		mustCode(t, send(raw, src, origin, "127.0.0.1:123"), 400, "invalid_input")
	}
	for i := 0; i < 10; i++ {
		mustCode(t, send("{", "192.0.2.2", origin, "127.0.0.1:123"), 400, "invalid_input")
	}
	w := send(raw, "192.0.2.2", origin, "127.0.0.1:123")
	mustCode(t, w, 429, "rate_limited")
	if w.Header().Get("Retry-After") != "60" {
		t.Fatal(w.Header())
	}
	f.clock.Set(f.clock.Now().Add(time.Minute))
	mustCode(t, send(raw, "192.0.2.2", origin, "127.0.0.1:123"), 401, "invalid_credentials")
	f.clock.Set(f.clock.Now().Add(time.Minute))
	for i := 0; i < 10; i++ {
		body := strings.ReplaceAll(raw, "unknown", "UnKnOwN")
		mustCode(t, send(body, fmt.Sprintf("198.51.100.%d", i+1), origin, "127.0.0.1:123"), 401, "invalid_credentials")
	}
	mustCode(t, send(raw, "198.51.100.100", origin, "127.0.0.1:123"), 429, "rate_limited")
}
func TestBI02_LoginConcurrentCredentialInvalidation(t *testing.T) {
	for _, deletion := range []bool{false, true} {
		name := "password-change-first"
		if deletion {
			name = "deletion-first"
		}
		t.Run(name, func(t *testing.T) {
			f := setup(t)
			a := f.register("concurrent_a")
			b := f.register("concurrent_b")
			ca := f.login(a.LoginID, password)
			_ = f.login(b.LoginID, password)
			mustStatus(t, f.request("PUT", "/me/typing-results/"+resultID, payload(a.ID), ca), 204)
			reached := make(chan struct{})
			release := make(chan struct{})
			var once sync.Once
			defer once.Do(func() { close(release) })
			f.service.AfterLoginVerified = func(ctx context.Context) {
				close(reached)
				select {
				case <-release:
				case <-ctx.Done():
				}
			}
			done := make(chan *httptest.ResponseRecorder, 1)
			go func() {
				done <- f.request("POST", "/sessions", map[string]string{"loginId": a.LoginID, "password": password}, nil)
			}()
			select {
			case <-reached:
			case <-time.After(10 * time.Second):
				t.Fatal("verification barrier not reached")
			}
			if deletion {
				mustStatus(t, f.request("POST", "/me/deletion", map[string]string{"currentPassword": password}, ca), 204)
			} else {
				mustStatus(t, f.request("PUT", "/me/password", map[string]string{"currentPassword": password, "newPassword": newPassword}, ca), 204)
			}
			var n int
			if err := f.store.DB.QueryRow("SELECT count(*) FROM auth_sessions WHERE user_id=$1", a.ID).Scan(&n); err != nil || n != 0 {
				t.Fatal(n, err)
			}
			if deletion {
				for _, table := range []string{"users", "auth_sessions", "user_letter_stats", "user_hiragana_stats", "typing_result_receipts"} {
					column := "user_id"
					if table == "users" {
						column = "id"
					}
					if err := f.store.DB.QueryRow("SELECT count(*) FROM "+table+" WHERE "+column+"=$1", a.ID).Scan(&n); err != nil || n != 0 {
						t.Fatal(table, n, err)
					}
				}
			} else {
				u, err := f.store.FindUser(context.Background(), a.LoginID)
				if err != nil {
					t.Fatal(err)
				}
				ok, err := f.service.Passwords.Verify(u.PasswordHash, newPassword)
				if err != nil || !ok {
					t.Fatal("new hash not committed", err)
				}
			}
			before := f.snapshot()
			once.Do(func() { close(release) })
			select {
			case w := <-done:
				mustCode(t, w, 401, "invalid_credentials")
				if len(w.Result().Cookies()) != 0 {
					t.Fatal("stale login set cookie")
				}
			case <-time.After(10 * time.Second):
				t.Fatal("login not completed")
			}
			if before != f.snapshot() {
				t.Fatal("stale login changed DB")
			}
		})
	}
}
func TestBI03_CumulativeStatsAndStrings(t *testing.T) {
	f := setup(t)
	u := f.register("stats_user")
	c := f.login(u.LoginID, password)
	w := f.request("GET", "/me/typing-stats", nil, c)
	mustStatus(t, w, 200)
	var s domain.Stats
	if err := json.Unmarshal(w.Body.Bytes(), &s); err != nil {
		t.Fatal(err)
	}
	if s.UserID != u.ID || len(s.Alphabet) != 0 || len(s.Hiragana) != 0 || s.Alphabet == nil || s.Hiragana == nil {
		t.Fatal(s)
	}
	mustStatus(t, f.request("PUT", "/me/typing-results/"+resultID, payload(u.ID), c), 204)
	second := domain.Result{PlayUserID: u.ID, DurationSeconds: 60, Alphabet: []domain.LetterDelta{{Letter: "a", TotalCount: 2, CorrectCount: 1, CorrectDurationMs: 400}, {Letter: "k", TotalCount: 1, CorrectCount: 1, CorrectDurationMs: 200}, {Letter: "q", TotalCount: 1}}, Hiragana: []domain.HiraganaDelta{{Unit: "か", AttemptCount: 2, CompletedCount: 1, CompletedDurationMs: 700}}}
	mustStatus(t, f.request("PUT", "/me/typing-results/22345678-1234-4234-8234-123456789abc", second, c), 204)
	w = f.request("GET", "/me/typing-stats", nil, c)
	mustStatus(t, w, 200)
	if err := json.Unmarshal(w.Body.Bytes(), &s); err != nil {
		t.Fatal(err)
	}
	if s.Alphabet[0].Letter != "a" || s.Alphabet[0].TotalCount != "3" || *s.Alphabet[0].AccuracyPercent != "66.7" || *s.Alphabet[0].SpeedPerSecond != "3.3" || *s.Hiragana[0].AccuracyPercent != "33.3" || *s.Hiragana[0].SpeedPerSecond != "2.0" || s.Alphabet[2].SpeedPerSecond != nil {
		t.Fatalf("%s", w.Body.String())
	}
}
func TestBI04_IdempotencyAndConcurrentSaves(t *testing.T) {
	f := setup(t)
	u := f.register("atomic_user")
	c := f.login(u.LoginID, password)
	r := payload(u.ID)
	concurrent := func(ids []string) {
		t.Helper()
		start := make(chan struct{})
		done := make(chan *httptest.ResponseRecorder, len(ids))
		for _, id := range ids {
			go func(id string) { <-start; done <- f.request("PUT", "/me/typing-results/"+id, r, c) }(id)
		}
		close(start)
		for range ids {
			select {
			case w := <-done:
				mustStatus(t, w, 204)
			case <-time.After(10 * time.Second):
				t.Fatal("concurrent save timeout")
			}
		}
	}
	concurrent([]string{resultID, resultID})
	f.assertCount("typing_result_receipts", 1)
	changed := payload(u.ID)
	changed.DurationSeconds = 120
	before := f.snapshot()
	mustCode(t, f.request("PUT", "/me/typing-results/"+resultID, changed, c), 409, "result_conflict")
	if before != f.snapshot() {
		t.Fatal("conflict changed state")
	}
	reordered := payload(u.ID)
	reordered.Alphabet[0], reordered.Alphabet[1] = reordered.Alphabet[1], reordered.Alphabet[0]
	mustStatus(t, f.request("PUT", "/me/typing-results/"+strings.ToUpper(resultID), reordered, c), 204)
	concurrent([]string{"22345678-1234-4234-8234-123456789abc", "32345678-1234-4234-8234-123456789abc"})
	f.assertCount("typing_result_receipts", 3)
	var count int64
	if err := f.store.DB.QueryRow("SELECT total_count FROM user_letter_stats WHERE user_id=$1 AND letter='a'", u.ID).Scan(&count); err != nil || count != 3 {
		t.Fatal(count, err)
	}
	other := f.register("other_atomic")
	oc := f.login(other.LoginID, password)
	mustStatus(t, f.request("PUT", "/me/typing-results/"+resultID, payload(other.ID), oc), 204)
	f.assertCount("typing_result_receipts", 4)
}
func TestBI04_PartialFailureRollbackAndOverflow(t *testing.T) {
	f := setup(t)
	u := f.register("rollback_user")
	c := f.login(u.LoginID, password)
	before := f.snapshot()
	if _, err := f.store.DB.Exec(`CREATE FUNCTION reject_hiragana() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'forced database error'; END $$; CREATE TRIGGER force_failure BEFORE INSERT OR UPDATE ON user_hiragana_stats FOR EACH ROW EXECUTE FUNCTION reject_hiragana()`); err != nil {
		t.Fatal(err)
	}
	mustCode(t, f.request("PUT", "/me/typing-results/"+resultID, payload(u.ID), c), 500, "internal_error")
	if before != f.snapshot() {
		t.Fatal("partial failure not rolled back")
	}
	if _, err := f.store.DB.Exec("DROP TRIGGER force_failure ON user_hiragana_stats"); err != nil {
		t.Fatal(err)
	}
	mustStatus(t, f.request("PUT", "/me/typing-results/"+resultID, payload(u.ID), c), 204)
	mustStatus(t, f.request("PUT", "/me/typing-results/"+resultID, payload(u.ID), c), 204)
	f.assertCount("typing_result_receipts", 1)
	for _, column := range []string{"total_count", "correct_count", "correct_duration_ms", "attempt_count", "completed_count", "clean_count", "completed_duration_ms"} {
		t.Run(column, func(t *testing.T) {
			// 列の上限を個別に超過させ、先行した受付・英字更新まで必ず戻ることを確認する。
			if _, err := f.store.DB.Exec("UPDATE user_letter_stats SET total_count=1,correct_count=1,correct_duration_ms=200"); err != nil {
				t.Fatal(err)
			}
			if _, err := f.store.DB.Exec("UPDATE user_hiragana_stats SET attempt_count=1,completed_count=1,clean_count=1,completed_duration_ms=300"); err != nil {
				t.Fatal(err)
			}
			table := "user_letter_stats"
			assign := column + "=9223372036854775807"
			switch column {
			case "correct_count":
				assign = "total_count=9223372036854775807,correct_count=9223372036854775807"
			case "attempt_count", "completed_count", "clean_count", "completed_duration_ms":
				table = "user_hiragana_stats"
				if column == "completed_count" {
					assign = "attempt_count=9223372036854775807,completed_count=9223372036854775807"
				}
				if column == "clean_count" {
					assign = "attempt_count=9223372036854775807,completed_count=9223372036854775807,clean_count=9223372036854775807"
				}
			}
			if _, err := f.store.DB.Exec("UPDATE " + table + " SET " + assign); err != nil {
				t.Fatal(err)
			}
			before := f.snapshot()
			mustCode(t, f.request("PUT", "/me/typing-results/22345678-1234-4234-8234-123456789abc", payload(u.ID), c), 409, "stats_limit_reached")
			if before != f.snapshot() {
				t.Fatal("overflow not rolled back")
			}
		})
	}
}
func TestBI05_SubjectAndRevocation(t *testing.T) {
	f := setup(t)
	a := f.register("subject_a")
	b := f.register("subject_b")
	ca := f.login(a.LoginID, password)
	cb := f.login(b.LoginID, password)
	before := f.snapshot()
	mustCode(t, f.request("PUT", "/me/typing-results/"+resultID, payload(a.ID), cb), 409, "account_changed")
	mustCode(t, f.request("PUT", "/me/typing-results/"+resultID, payload(a.ID), nil), 401, "unauthorized")
	if before != f.snapshot() {
		t.Fatal("rejected save mutated state")
	}
	mustStatus(t, f.request("PUT", "/me/typing-results/"+resultID, payload(a.ID), ca), 204)
	mustStatus(t, f.request("PUT", "/me/typing-results/"+resultID, payload(b.ID), cb), 204)
	for _, tc := range []struct {
		id string
		c  *http.Cookie
	}{{a.ID, ca}, {b.ID, cb}} {
		w := f.request("GET", "/me/typing-stats", nil, tc.c)
		mustStatus(t, w, 200)
		var s domain.Stats
		if err := json.Unmarshal(w.Body.Bytes(), &s); err != nil || s.UserID != tc.id || s.Alphabet[0].TotalCount != "1" {
			t.Fatal(s, err)
		}
	}
	issued := f.clock.Now()
	f.clock.Set(issued.Add(7 * 24 * time.Hour))
	before = f.snapshot()
	mustCode(t, f.request("PUT", "/me/typing-results/"+resultID, payload(a.ID), ca), 401, "unauthorized")
	if before != f.snapshot() {
		t.Fatal("expired save changed state")
	}
	f.clock.Set(issued)
	mustStatus(t, f.request("PUT", "/me/password", map[string]string{"currentPassword": password, "newPassword": newPassword}, ca), 204)
	mustCode(t, f.request("PUT", "/me/typing-results/"+resultID, payload(a.ID), ca), 401, "unauthorized")
	ca = f.login(a.LoginID, newPassword)
	mustStatus(t, f.request("DELETE", "/sessions/current", nil, ca), 204)
	before = f.snapshot()
	mustCode(t, f.request("PUT", "/me/typing-results/"+resultID, payload(a.ID), ca), 401, "unauthorized")
	if before != f.snapshot() {
		t.Fatal("logged out save changed state")
	}
	ca = f.login(a.LoginID, newPassword)
	mustStatus(t, f.request("POST", "/me/deletion", map[string]string{"currentPassword": newPassword}, ca), 204)
	before = f.snapshot()
	mustCode(t, f.request("PUT", "/me/typing-results/"+resultID, payload(a.ID), ca), 401, "unauthorized")
	if before != f.snapshot() {
		t.Fatal("deleted save changed state")
	}
}
func TestBI08_AttemptAndBodyBoundaries(t *testing.T) {
	for _, kind := range []string{"alphabet", "hiragana"} {
		t.Run(kind, func(t *testing.T) {
			f := setup(t)
			u := f.register("boundary_user")
			c := f.login(u.LoginID, password)
			r := payload(u.ID)
			if kind == "alphabet" {
				r.Alphabet[0].TotalCount = 9999
			} else {
				r.Hiragana[0].AttemptCount = 10000
				r.Hiragana[0].CompletedCount = 9999
			}
			mustStatus(t, f.request("PUT", "/me/typing-results/"+resultID, r, c), 204)
			before := f.snapshot()
			if kind == "alphabet" {
				r.Alphabet[0].TotalCount++
			} else {
				r.Hiragana[0].AttemptCount++
				r.Hiragana[0].CompletedCount++
			}
			mustCode(t, f.request("PUT", "/me/typing-results/22345678-1234-4234-8234-123456789abc", r, c), 400, "invalid_input")
			if before != f.snapshot() {
				t.Fatal("upper boundary changed state")
			}
		})
	}
	f := setup(t)
	u := f.register("body_user")
	c := f.login(u.LoginID, password)
	raw, err := json.Marshal(payload(u.ID))
	if err != nil {
		t.Fatal(err)
	}
	padded := string(raw) + strings.Repeat(" ", httpapi.MaxBodyBytes-len(raw))
	mustStatus(t, f.request("PUT", "/me/typing-results/"+resultID, padded, c), 204)
	before := f.snapshot()
	mustCode(t, f.request("PUT", "/me/typing-results/"+resultID, padded+" ", c), 413, "body_too_large")
	if before != f.snapshot() {
		t.Fatal("oversize changed DB")
	}
	r := httptest.NewRequest("PUT", "https://typing.example/api/v1/me/typing-results/"+resultID, strings.NewReader(string(raw)))
	r.RemoteAddr = "127.0.0.1:123"
	r.Header.Set("X-Real-IP", "192.0.2.1")
	r.Header.Set("Origin", origin)
	r.Header.Set("Content-Type", "text/plain")
	r.AddCookie(c)
	w := httptest.NewRecorder()
	f.h.ServeHTTP(w, r)
	mustCode(t, w, 415, "unsupported_media_type")
	if before != f.snapshot() {
		t.Fatal("content type changed DB")
	}
}

func TestBU05_StrictJSONDoesNotMutateDatabase(t *testing.T) {
	f := setup(t)
	u := f.register("strict_json")
	c := f.login(u.LoginID, password)
	raw, err := json.Marshal(payload(u.ID))
	if err != nil {
		t.Fatal(err)
	}
	valid := string(raw)
	before := f.snapshot()
	for _, body := range []string{strings.Replace(valid, `"playUserId":`, `"unknown":0,"playUserId":`, 1), strings.Replace(valid, `"letter":`, `"letter":"a","letter":`, 1), strings.Replace(valid, `"unit":`, `"extra":0,"unit":`, 1), strings.Replace(valid, `"attemptCount":1`, `"attemptCount":null`, 1), strings.Replace(valid, `"totalCount":1`, `"totalCount":1.5`, 1), valid + `{}`} {
		mustCode(t, f.request("PUT", "/me/typing-results/"+resultID, body, c), 400, "invalid_input")
		if before != f.snapshot() {
			t.Fatal("invalid JSON changed database")
		}
	}
}
func TestBI01_DatabaseUnavailableHidesDetails(t *testing.T) {
	f := setup(t)
	u := f.register("unavailable_user")
	c := f.login(u.LoginID, password)
	config, err := pgx.ParseConfig(os.Getenv("TEST_DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	config.Host = t.TempDir()
	config.ConnectTimeout = time.Second
	db := sql.OpenDB(stdlib.GetConnector(*config))
	defer db.Close()
	f.service.Repo = &postgres.Store{DB: db, Clock: f.clock}
	mustCode(t, f.request("GET", "/me", nil, c), 503, "unavailable")
	if strings.Contains(f.logs.String(), config.Host) {
		t.Fatal("database details in log")
	}
}

func TestBI10_DatabaseLockDeadlineAndRetry(t *testing.T) {
	f := setup(t)
	u := f.register("deadline_user")
	c := f.login(u.LoginID, password)
	lock, err := f.store.DB.BeginTx(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Rollback()
	if _, err = lock.Exec("SELECT id FROM users WHERE id=$1 FOR UPDATE", u.ID); err != nil {
		t.Fatal(err)
	}
	before := f.snapshot()
	raw, err := json.Marshal(payload(u.ID))
	if err != nil {
		t.Fatal(err)
	}
	// 通常 entrypoint と同じリクエスト context の期限を、実 DB の行ロックまで伝える。
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	r := httptest.NewRequestWithContext(ctx, "PUT", "https://typing.example/api/v1/me/typing-results/"+resultID, bytes.NewReader(raw))
	r.RemoteAddr = "127.0.0.1:123"
	r.Header.Set("X-Real-IP", "192.0.2.1")
	r.Header.Set("Origin", origin)
	r.Header.Set("Content-Type", "application/json")
	r.AddCookie(c)
	w := httptest.NewRecorder()
	f.h.ServeHTTP(w, r)
	mustCode(t, w, 503, "unavailable")
	if !errors.Is(ctx.Err(), context.DeadlineExceeded) {
		t.Fatal("request did not reach deadline", ctx.Err())
	}
	if before != f.snapshot() {
		t.Fatal("deadline changed receipt or statistics")
	}
	if err = lock.Rollback(); err != nil {
		t.Fatal(err)
	}
	mustStatus(t, f.request("PUT", "/me/typing-results/"+resultID, payload(u.ID), c), 204)
	f.assertCount("typing_result_receipts", 1)
}
