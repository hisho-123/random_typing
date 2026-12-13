package security

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type brokenReader struct{}

func (brokenReader) Read([]byte) (int, error) { return 0, errors.New("entropy unavailable") }
func TestBU01_ArgonAndTokens(t *testing.T) {
	p := Passwords{Random: bytes.NewReader(bytes.Repeat([]byte{1}, 32))}
	h, err := p.Hash("a calm private password")
	if err != nil || !strings.HasPrefix(h, "$argon2id$v=19$m=19456,t=2,p=1$") {
		t.Fatal(h, err)
	}
	for _, tc := range []struct {
		pw   string
		want bool
	}{{"a calm private password", true}, {" a calm private password", false}, {"wrong", false}} {
		got, err := p.Verify(h, tc.pw)
		if err != nil || got != tc.want {
			t.Fatal(got, err)
		}
	}
	h2, err := (Passwords{}).Hash("a calm private password")
	if err != nil || h == h2 {
		t.Fatal("salt not unique", err)
	}
	if _, err = (Passwords{Random: brokenReader{}}).Hash("x"); err == nil {
		t.Fatal("entropy error")
	}
	token, d, err := (Tokens{Random: bytes.NewReader(make([]byte, 32))}).New()
	if err != nil || len(token) != 43 || d != sha256.Sum256([]byte(token)) {
		t.Fatal(token, d, err)
	}
	if _, _, err = (Tokens{Random: brokenReader{}}).New(); err == nil {
		t.Fatal("entropy error")
	}
}
func TestBU01_StoredHashValidation(t *testing.T) {
	p := Passwords{}
	for _, s := range []string{"x", "$argon2id$v=18$m=19456,t=2,p=1$a$b", "$argon2id$v=19$m=19456,t=2$a$b", "$argon2id$v=19$t=19456,t=2,p=1$a$b", "$argon2id$v=19$m=no,t=2,p=1$a$b", "$argon2id$v=19$m=19456,t=0,p=1$a$b", "$argon2id$v=19$m=19456,t=2,p=0$a$b", "$argon2id$v=19$m=1,t=2,p=1$a$b", "$argon2id$v=19$m=19456,t=2,p=1$a$b", "$argon2id$v=19$m=19456,t=2,p=1$AAAAAAAAAAAAAAAAAAAAAA$b"} {
		if _, err := p.Verify(s, "x"); err == nil {
			t.Fatal(s)
		}
	}
}
func TestBU01_Blocklist(t *testing.T) {
	p := Passwords{}
	if !p.Blocked("passwordpassword") || p.Blocked(" passwordpassword") {
		t.Fatal("exact match")
	}
	path := filepath.Join(t.TempDir(), "blocklist")
	if err := os.WriteFile(path, []byte("custom denylist password\n"), 0600); err != nil {
		t.Fatal(err)
	}
	p, err := LoadPasswords(path)
	if err != nil || !p.Blocked("custom denylist password") || !p.Blocked("passwordpassword") {
		t.Fatal(err)
	}
	if _, err = LoadPasswords(path + ".missing"); err == nil {
		t.Fatal("missing file")
	}
	if err = os.WriteFile(path, []byte("short\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = LoadPasswords(path); err == nil {
		t.Fatal("invalid list")
	}
	if _, err = LoadPasswords(""); err != nil {
		t.Fatal(err)
	}
}
func TestBI02_RateWindow(t *testing.T) {
	l := NewLimiter()
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for i := 0; i < 10; i++ {
		if ok, _ := l.Allow([]string{"source:a", "login:b"}, now); !ok {
			t.Fatal(i)
		}
	}
	if ok, retry := l.Allow([]string{"source:a"}, now.Add(time.Millisecond)); ok || retry != time.Minute-time.Millisecond {
		t.Fatal(ok, retry)
	}
	if ok, _ := l.Allow([]string{"source:c", "login:b"}, now); ok {
		t.Fatal("ID bypass")
	}
	if ok, _ := l.Allow([]string{"source:a"}, now.Add(time.Minute)); !ok {
		t.Fatal("boundary")
	}
	if _, ok := l.windows["login:b"]; ok {
		t.Fatal("expired key retained")
	}
}
