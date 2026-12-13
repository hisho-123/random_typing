package usecase

import (
	"context"
	"crypto/sha256"
	"errors"
	"time"

	"github.com/hisho-123/random_typing_backend/internal/domain"
)

type User struct {
	ID           string `json:"userId"`
	LoginID      string `json:"loginId"`
	PasswordHash string `json:"-"`
}
type Clock interface{ Now() time.Time }
type Passwords interface {
	Hash(string) (string, error)
	Verify(string, string) (bool, error)
	Blocked(string) bool
}
type Tokens interface {
	New() (string, [32]byte, error)
}

// 原子性が必要な操作は保存先の責務に閉じ、ユースケースへ SQL トランザクションを漏らさない。
type Repository interface {
	CreateUser(context.Context, string, string) (User, error)
	FindUser(context.Context, string) (User, error)
	IssueSession(context.Context, User, [32]byte, [32]byte, time.Time) error
	Me(context.Context, [32]byte) (User, error)
	Logout(context.Context, [32]byte) error
	ChangePassword(context.Context, [32]byte, string, string) error
	DeleteUser(context.Context, [32]byte, string) error
	Save(context.Context, [32]byte, string, domain.Result, [32]byte) error
	Stats(context.Context, [32]byte) (string, []domain.LetterDelta, []domain.HiraganaDelta, error)
}
type Service struct {
	Repo      Repository
	Passwords Passwords
	Tokens    Tokens
	Clock     Clock
	DummyHash string
	// 本番では nil。実際の照合成功と行ロックの間だけを制御し、競合試験を速度に依存させない。
	AfterLoginVerified func(context.Context)
}

func New(repo Repository, passwords Passwords, tokens Tokens, clock Clock) (*Service, error) {
	dummy, err := passwords.Hash("dummy-account-password-for-equal-work")
	if err != nil {
		return nil, err
	}
	return &Service{Repo: repo, Passwords: passwords, Tokens: tokens, Clock: clock, DummyHash: dummy}, nil
}
func DigestToken(token string) [32]byte { return sha256.Sum256([]byte(token)) }
func (s *Service) Register(ctx context.Context, loginID, password string) (User, error) {
	id, err := domain.NormalizeLoginID(loginID)
	if err != nil {
		return User{}, err
	}
	pw, err := domain.NormalizePassword(password)
	if err != nil {
		return User{}, err
	}
	if s.Passwords.Blocked(pw) {
		return User{}, domain.InvalidInput
	}
	hash, err := s.Passwords.Hash(pw)
	if err != nil {
		return User{}, err
	}
	return s.Repo.CreateUser(ctx, id, hash)
}
func (s *Service) Login(ctx context.Context, loginID, password, oldToken string) (User, string, time.Time, error) {
	id, err := domain.NormalizeLoginID(loginID)
	if err != nil {
		return User{}, "", time.Time{}, err
	}
	pw, err := domain.NormalizePassword(password)
	if err != nil {
		return User{}, "", time.Time{}, err
	}
	user, err := s.Repo.FindUser(ctx, id)
	if err != nil && !errors.Is(err, domain.InvalidCredentials) {
		return User{}, "", time.Time{}, err
	}
	hash := user.PasswordHash
	if errors.Is(err, domain.InvalidCredentials) {
		hash = s.DummyHash
	}
	ok, verifyErr := s.Passwords.Verify(hash, pw)
	if verifyErr != nil {
		return User{}, "", time.Time{}, verifyErr
	}
	if !ok || err != nil {
		return User{}, "", time.Time{}, domain.InvalidCredentials
	}
	if s.AfterLoginVerified != nil {
		s.AfterLoginVerified(ctx)
	}
	token, digest, err := s.Tokens.New()
	if err != nil {
		return User{}, "", time.Time{}, err
	}
	expires := s.Clock.Now().Add(7 * 24 * time.Hour)
	err = s.Repo.IssueSession(ctx, user, digest, DigestToken(oldToken), expires)
	if err != nil {
		return User{}, "", time.Time{}, err
	}
	return user, token, expires, nil
}
func (s *Service) Me(ctx context.Context, token string) (User, error) {
	if token == "" {
		return User{}, domain.Unauthorized
	}
	return s.Repo.Me(ctx, DigestToken(token))
}
func (s *Service) Logout(ctx context.Context, token string) error {
	if token == "" {
		return nil
	}
	return s.Repo.Logout(ctx, DigestToken(token))
}
func (s *Service) current(ctx context.Context, token, password string) (User, error) {
	u, err := s.Me(ctx, token)
	if err != nil {
		return User{}, err
	}
	pw, err := domain.NormalizePassword(password)
	if err != nil {
		return User{}, domain.InvalidCurrentPassword
	}
	ok, err := s.Passwords.Verify(u.PasswordHash, pw)
	if err != nil {
		return User{}, err
	}
	if !ok {
		return User{}, domain.InvalidCurrentPassword
	}
	return u, nil
}
func (s *Service) ChangePassword(ctx context.Context, token, current, newPassword string) error {
	u, err := s.current(ctx, token, current)
	if err != nil {
		return err
	}
	pw, err := domain.NormalizePassword(newPassword)
	if err != nil {
		return err
	}
	if s.Passwords.Blocked(pw) {
		return domain.InvalidInput
	}
	hash, err := s.Passwords.Hash(pw)
	if err != nil {
		return err
	}
	return s.Repo.ChangePassword(ctx, DigestToken(token), u.PasswordHash, hash)
}
func (s *Service) DeleteUser(ctx context.Context, token, current string) error {
	u, err := s.current(ctx, token, current)
	if err != nil {
		return err
	}
	return s.Repo.DeleteUser(ctx, DigestToken(token), u.PasswordHash)
}
func (s *Service) Save(ctx context.Context, token, resultID string, result domain.Result) error {
	if token == "" {
		return domain.Unauthorized
	}
	if !domain.ValidResultID(resultID) {
		return domain.InvalidInput
	}
	if err := result.Validate(); err != nil {
		return err
	}
	return s.Repo.Save(ctx, DigestToken(token), resultID, result, result.Digest())
}
func (s *Service) Stats(ctx context.Context, token string) (domain.Stats, error) {
	if token == "" {
		return domain.Stats{}, domain.Unauthorized
	}
	id, a, h, err := s.Repo.Stats(ctx, DigestToken(token))
	if err != nil {
		return domain.Stats{}, err
	}
	return domain.MakeStats(id, a, h), nil
}
