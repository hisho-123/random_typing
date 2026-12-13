package security

import (
	"bufio"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"fmt"
	"github.com/hisho-123/random_typing_backend/internal/domain"
	"io"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/argon2"
)

type Passwords struct {
	Random            io.Reader
	AdditionalBlocked map[string]bool
}

func (p Passwords) Hash(password string) (string, error) {
	r := p.Random
	if r == nil {
		r = rand.Reader
	}
	salt := make([]byte, 16)
	if _, err := io.ReadFull(r, salt); err != nil {
		return "", err
	}
	h := argon2.IDKey([]byte(password), salt, 2, 19*1024, 1, 32)
	return fmt.Sprintf("$argon2id$v=19$m=19456,t=2,p=1$%s$%s", base64.RawStdEncoding.EncodeToString(salt), base64.RawStdEncoding.EncodeToString(h)), nil
}
func (p Passwords) Verify(encoded, password string) (bool, error) {
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[1] != "argon2id" || parts[2] != "v=19" {
		return false, fmt.Errorf("invalid stored password format")
	}
	var memory, iterations, parallelism uint64
	fields := strings.Split(parts[3], ",")
	if len(fields) != 3 {
		return false, fmt.Errorf("invalid stored password parameters")
	}
	targets := []*uint64{&memory, &iterations, &parallelism}
	prefixes := []string{"m=", "t=", "p="}
	for i, f := range fields {
		if !strings.HasPrefix(f, prefixes[i]) {
			return false, fmt.Errorf("invalid stored password parameters")
		}
		n, err := strconv.ParseUint(strings.TrimPrefix(f, prefixes[i]), 10, 32)
		if err != nil {
			return false, err
		}
		*targets[i] = n
	}
	if memory < 8*parallelism || memory > 256*1024 || iterations < 1 || iterations > 10 || parallelism < 1 || parallelism > 16 {
		return false, fmt.Errorf("invalid stored password parameters")
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil || len(salt) != 16 {
		return false, fmt.Errorf("invalid stored salt")
	}
	want, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil || len(want) != 32 {
		return false, fmt.Errorf("invalid stored hash")
	}
	got := argon2.IDKey([]byte(password), salt, uint32(iterations), uint32(memory), uint8(parallelism), 32)
	return subtle.ConstantTimeCompare(want, got) == 1, nil
}

// 最低長を満たす既知の頻出値も拒否する。NFC 正規化済みの完全一致で比較し、空白は削らない。
var blocked = map[string]bool{
	"passwordpassword": true, "password123456789": true, "123456789012345": true, "1234567890123456": true,
	"qwertyuiopasdfgh": true, "qwertyuiop123456": true, "letmeinletmein123": true, "iloveyouiloveyou": true,
	"correct horse battery staple": true,
}

func (p Passwords) Blocked(password string) bool {
	return blocked[password] || p.AdditionalBlocked[password]
}
func LoadPasswords(path string) (Passwords, error) {
	p := Passwords{AdditionalBlocked: map[string]bool{}}
	if path == "" {
		return p, nil
	}
	f, err := os.Open(path)
	if err != nil {
		return p, err
	}
	defer f.Close()
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 1024), 4096)
	for scanner.Scan() {
		line := scanner.Text()
		normalized, err := domain.NormalizePassword(line)
		if err != nil {
			return p, fmt.Errorf("invalid password blocklist entry")
		}
		p.AdditionalBlocked[normalized] = true
	}
	return p, scanner.Err()
}

type Tokens struct{ Random io.Reader }

func (t Tokens) New() (string, [32]byte, error) {
	r := t.Random
	if r == nil {
		r = rand.Reader
	}
	b := make([]byte, 32)
	if _, err := io.ReadFull(r, b); err != nil {
		return "", [32]byte{}, err
	}
	token := base64.RawURLEncoding.EncodeToString(b)
	return token, sha256.Sum256([]byte(token)), nil
}

type RealClock struct{}

func (RealClock) Now() time.Time { return time.Now() }

type window struct {
	Count int
	Until time.Time
}
type Limiter struct {
	mu      sync.Mutex
	windows map[string]window
}

func NewLimiter() *Limiter { return &Limiter{windows: map[string]window{}} }
func (l *Limiter) Allow(keys []string, now time.Time) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	// 期限切れキーを要求処理時に回収し、攻撃で異なる ID を作られても永久保持しない。
	for k, v := range l.windows {
		if !now.Before(v.Until) {
			delete(l.windows, k)
		}
	}
	var retry time.Duration
	for _, key := range keys {
		v := l.windows[key]
		if v.Count >= 10 && v.Until.Sub(now) > retry {
			retry = v.Until.Sub(now)
		}
	}
	if retry > 0 {
		return false, retry
	}
	for _, key := range keys {
		v := l.windows[key]
		if v.Count == 0 {
			v.Until = now.Add(time.Minute)
		}
		v.Count++
		l.windows[key] = v
	}
	return true, 0
}
