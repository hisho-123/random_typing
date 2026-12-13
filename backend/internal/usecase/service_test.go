package usecase

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/hisho-123/random_typing_backend/internal/domain"
)

type fakeRepo struct {
	err     error
	findErr error
	user    User
	calls   int
}

func (f *fakeRepo) CreateUser(context.Context, string, string) (User, error) {
	f.calls++
	return f.user, f.err
}
func (f *fakeRepo) FindUser(context.Context, string) (User, error) {
	f.calls++
	return f.user, f.findErr
}
func (f *fakeRepo) IssueSession(context.Context, User, [32]byte, [32]byte, time.Time) error {
	f.calls++
	return f.err
}
func (f *fakeRepo) Me(context.Context, [32]byte) (User, error) { f.calls++; return f.user, f.err }
func (f *fakeRepo) Logout(context.Context, [32]byte) error     { f.calls++; return f.err }
func (f *fakeRepo) ChangePassword(context.Context, [32]byte, string, string) error {
	f.calls++
	return f.err
}
func (f *fakeRepo) DeleteUser(context.Context, [32]byte, string) error { f.calls++; return f.err }
func (f *fakeRepo) Save(context.Context, [32]byte, string, domain.Result, [32]byte) error {
	f.calls++
	return f.err
}
func (f *fakeRepo) Stats(context.Context, [32]byte) (string, []domain.LetterDelta, []domain.HiraganaDelta, error) {
	f.calls++
	return f.user.ID, nil, nil, f.err
}

type fakePasswords struct {
	hashErr, verifyErr error
	match, blocked     bool
	verifiedHash       string
}

func (p *fakePasswords) Hash(string) (string, error) { return "hashed", p.hashErr }
func (p *fakePasswords) Verify(hash, password string) (bool, error) {
	p.verifiedHash = hash
	return p.match, p.verifyErr
}
func (p *fakePasswords) Blocked(string) bool { return p.blocked }

type fakeTokens struct{ err error }

func (f *fakeTokens) New() (string, [32]byte, error) { return "issued", DigestToken("issued"), f.err }

type fakeClock struct{}

func (fakeClock) Now() time.Time { return time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC) }
func newService(t *testing.T) (*Service, *fakeRepo, *fakePasswords, *fakeTokens) {
	t.Helper()
	r := &fakeRepo{user: User{"42", "valid_id", "stored"}}
	p := &fakePasswords{match: true}
	tokens := &fakeTokens{}
	s, err := New(r, p, tokens, fakeClock{})
	if err != nil {
		t.Fatal(err)
	}
	return s, r, p, tokens
}

const pw = "a-private-password-123"

func TestBU01_RegistrationUsecase(t *testing.T) {
	for _, tc := range []struct {
		name, id, password          string
		blocked                     bool
		hashErr, repoErr, errorWant error
	}{{"valid", "ABC_123", pw, false, nil, nil, nil}, {"badID", "a", pw, false, nil, nil, domain.InvalidInput}, {"badPW", "valid_id", "short", false, nil, nil, domain.InvalidInput}, {"blocked", "valid_id", pw, true, nil, nil, domain.InvalidInput}, {"hashError", "valid_id", pw, false, errors.New("random failed"), nil, errors.New("random failed")}, {"taken", "valid_id", pw, false, nil, domain.LoginIDTaken, domain.LoginIDTaken}} {
		t.Run(tc.name, func(t *testing.T) {
			s, r, p, _ := newService(t)
			p.blocked = tc.blocked
			p.hashErr = tc.hashErr
			r.err = tc.repoErr
			_, err := s.Register(context.Background(), tc.id, tc.password)
			if (err == nil) != (tc.errorWant == nil) || err != nil && err.Error() != tc.errorWant.Error() {
				t.Fatal(err)
			}
		})
	}
	if _, err := New(nil, &fakePasswords{hashErr: errors.New("random")}, nil, fakeClock{}); err == nil {
		t.Fatal("constructor ignored entropy failure")
	}
}
func TestBI01_LoginUsecaseBranches(t *testing.T) {
	for _, tc := range []struct {
		name, id, password                    string
		findErr, verifyErr, tokenErr, repoErr error
		match                                 bool
		want                                  error
	}{{"valid", "valid_id", pw, nil, nil, nil, nil, true, nil}, {"badID", "x", pw, nil, nil, nil, nil, true, domain.InvalidInput}, {"badPW", "valid_id", "short", nil, nil, nil, nil, true, domain.InvalidInput}, {"dbFind", "valid_id", pw, domain.Unavailable, nil, nil, nil, true, domain.Unavailable}, {"unknown", "valid_id", pw, domain.InvalidCredentials, nil, nil, nil, true, domain.InvalidCredentials}, {"mismatch", "valid_id", pw, nil, nil, nil, nil, false, domain.InvalidCredentials}, {"hashFailure", "valid_id", pw, nil, domain.Unavailable, nil, nil, true, domain.Unavailable}, {"tokenFailure", "valid_id", pw, nil, nil, domain.Unavailable, nil, true, domain.Unavailable}, {"sessionFailure", "valid_id", pw, nil, nil, nil, domain.InvalidCredentials, true, domain.InvalidCredentials}} {
		t.Run(tc.name, func(t *testing.T) {
			s, r, p, tokens := newService(t)
			r.findErr = tc.findErr
			r.err = tc.repoErr
			p.verifyErr = tc.verifyErr
			p.match = tc.match
			tokens.err = tc.tokenErr
			called := false
			s.AfterLoginVerified = func(context.Context) { called = true }
			_, token, expires, err := s.Login(context.Background(), tc.id, tc.password, "")
			if !errors.Is(err, tc.want) {
				t.Fatal(err, tc.want)
			}
			if tc.want == nil && (token != "issued" || expires.Sub(s.Clock.Now()) != 7*24*time.Hour || !called) {
				t.Fatal(token, expires, called)
			}
			if tc.findErr == domain.InvalidCredentials && p.verifiedHash != s.DummyHash {
				t.Fatal("unknown account skipped equal work")
			}
		})
	}
}
func TestBI02_AuthenticatedUsecaseBranches(t *testing.T) {
	for _, tc := range []struct {
		name, token, current, newPassword string
		repoErr, verifyErr, hashErr       error
		match, blocked                    bool
		want                              error
	}{{"valid", "token", pw, pw, nil, nil, nil, true, false, nil}, {"missingSession", "", pw, pw, nil, nil, nil, true, false, domain.Unauthorized}, {"sessionError", "token", pw, pw, domain.Unauthorized, nil, nil, true, false, domain.Unauthorized}, {"badCurrentLength", "token", "short", pw, nil, nil, nil, true, false, domain.InvalidCurrentPassword}, {"currentMismatch", "token", pw, pw, nil, nil, nil, false, false, domain.InvalidCurrentPassword}, {"verifyFailure", "token", pw, pw, nil, domain.Unavailable, nil, true, false, domain.Unavailable}, {"badNew", "token", pw, "short", nil, nil, nil, true, false, domain.InvalidInput}, {"blockedNew", "token", pw, pw, nil, nil, nil, true, true, domain.InvalidInput}, {"hashFailure", "token", pw, pw, nil, nil, domain.Unavailable, true, false, domain.Unavailable}} {
		t.Run(tc.name, func(t *testing.T) {
			s, r, p, _ := newService(t)
			r.err = tc.repoErr
			p.verifyErr = tc.verifyErr
			p.hashErr = tc.hashErr
			p.match = tc.match
			p.blocked = tc.blocked
			err := s.ChangePassword(context.Background(), tc.token, tc.current, tc.newPassword)
			if !errors.Is(err, tc.want) {
				t.Fatal(err, tc.want)
			}
			if tc.name == "valid" || tc.name == "missingSession" || tc.name == "currentMismatch" {
				err = s.DeleteUser(context.Background(), tc.token, tc.current)
				if !errors.Is(err, tc.want) {
					t.Fatal(err, tc.want)
				}
			}
		})
	}
	s, r, _, _ := newService(t)
	if err := s.Logout(context.Background(), ""); err != nil || r.calls != 0 {
		t.Fatal(err)
	}
	if err := s.Logout(context.Background(), "token"); err != nil || r.calls != 1 {
		t.Fatal(err)
	}
	if _, err := s.Me(context.Background(), "token"); err != nil {
		t.Fatal(err)
	}
}
func TestBU05_SaveAndStatsUsecase(t *testing.T) {
	s, r, _, _ := newService(t)
	ctx := context.Background()
	valid := domain.Result{PlayUserID: "42", DurationSeconds: 60, Alphabet: []domain.LetterDelta{{Letter: "a", TotalCount: 1}}, Hiragana: []domain.HiraganaDelta{}}
	for _, tc := range []struct {
		token, id string
		body      domain.Result
		want      error
	}{{"", "12345678-1234-4234-8234-123456789abc", valid, domain.Unauthorized}, {"token", "invalid", valid, domain.InvalidInput}, {"token", "12345678-1234-4234-8234-123456789abc", domain.Result{}, domain.InvalidInput}, {"token", "12345678-1234-4234-8234-123456789abc", valid, nil}} {
		if err := s.Save(ctx, tc.token, tc.id, tc.body); !errors.Is(err, tc.want) {
			t.Fatal(err)
		}
	}
	if _, err := s.Stats(ctx, ""); !errors.Is(err, domain.Unauthorized) {
		t.Fatal(err)
	}
	if out, err := s.Stats(ctx, "token"); err != nil || out.UserID != "42" || out.Alphabet == nil {
		t.Fatal(out, err)
	}
	r.err = domain.Unavailable
	if _, err := s.Stats(ctx, "token"); !errors.Is(err, domain.Unavailable) {
		t.Fatal(err)
	}
}
