package postgres

import (
	"bytes"
	"context"
	"database/sql"
	"database/sql/driver"
	_ "embed"
	"errors"
	"fmt"
	"net"
	"time"

	"github.com/hisho-123/random_typing_backend/internal/domain"
	"github.com/hisho-123/random_typing_backend/internal/usecase"
	"github.com/jackc/pgx/v5/pgconn"
	_ "github.com/jackc/pgx/v5/stdlib"
)

//go:embed schema.sql
var schema string

type Store struct {
	DB    *sql.DB
	Clock usecase.Clock
}

func Open(ctx context.Context, url string, clock usecase.Clock) (*Store, error) {
	db, err := sql.Open("pgx", url)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(16)
	db.SetMaxIdleConns(4)
	db.SetConnMaxLifetime(30 * time.Minute)
	if err = db.PingContext(ctx); err != nil {
		db.Close()
		return nil, err
	}
	return &Store{db, clock}, nil
}
func (s *Store) Migrate(ctx context.Context) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// 複数プロセスの初回起動でも、同じマイグレーションが競合して部分適用されないようにする。
	if _, err = tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(607442101)"); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "CREATE TABLE IF NOT EXISTS schema_migrations(version integer PRIMARY KEY, applied_at timestamptz NOT NULL)"); err != nil {
		return err
	}
	var version int
	err = tx.QueryRowContext(ctx, "SELECT COALESCE(MAX(version),0) FROM schema_migrations").Scan(&version)
	if err != nil {
		return err
	}
	if version > 1 {
		return fmt.Errorf("database schema is newer than this application")
	}
	if version == 0 {
		if _, err = tx.ExecContext(ctx, schema); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "INSERT INTO schema_migrations VALUES (1,$1)", s.Clock.Now()); err != nil {
			return err
		}
	}
	return tx.Commit()
}
func mapped(err error) error {
	if err == nil {
		return nil
	}
	var pe *pgconn.PgError
	if errors.As(err, &pe) {
		switch pe.Code {
		case "22003":
			return domain.StatsLimitReached
		case "53300", "53400", "57P01", "57P02", "57P03", "40001", "40P01":
			return domain.Unavailable
		}
		if len(pe.Code) >= 2 && pe.Code[:2] == "08" {
			return domain.Unavailable
		}
	}
	var ne net.Error
	if errors.As(err, &ne) || errors.Is(err, driver.ErrBadConn) || errors.Is(err, sql.ErrConnDone) || errors.Is(err, context.DeadlineExceeded) {
		return domain.Unavailable
	}
	return err
}
func (s *Store) CreateUser(ctx context.Context, id, hash string) (usecase.User, error) {
	var u usecase.User
	err := s.DB.QueryRowContext(ctx, "INSERT INTO users(login_id,password_hash,created_at,updated_at) VALUES($1,$2,$3,$3) RETURNING id::text,login_id,password_hash", id, hash, s.Clock.Now()).Scan(&u.ID, &u.LoginID, &u.PasswordHash)
	var pe *pgconn.PgError
	if errors.As(err, &pe) && pe.Code == "23505" {
		return u, domain.LoginIDTaken
	}
	return u, mapped(err)
}
func (s *Store) FindUser(ctx context.Context, id string) (usecase.User, error) {
	var u usecase.User
	err := s.DB.QueryRowContext(ctx, "SELECT id::text,login_id,password_hash FROM users WHERE login_id=$1", id).Scan(&u.ID, &u.LoginID, &u.PasswordHash)
	if errors.Is(err, sql.ErrNoRows) {
		return u, domain.InvalidCredentials
	}
	return u, mapped(err)
}
func (s *Store) IssueSession(ctx context.Context, user usecase.User, digest, oldDigest [32]byte, expires time.Time) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return mapped(err)
	}
	defer tx.Rollback()
	// 別アカウントの提示セッションも失効するため、両ユーザーを ID 順でロックして相互ログインのデッドロックを防ぐ。
	rows, err := tx.QueryContext(ctx, "SELECT id FROM users WHERE id=$1 OR id=(SELECT user_id FROM auth_sessions WHERE token_digest=$2) ORDER BY id FOR UPDATE", user.ID, oldDigest[:])
	if err != nil {
		return mapped(err)
	}
	for rows.Next() {
		var id int64
		if err = rows.Scan(&id); err != nil {
			rows.Close()
			return mapped(err)
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return mapped(err)
	}
	var hash string
	err = tx.QueryRowContext(ctx, "SELECT password_hash FROM users WHERE id=$1", user.ID).Scan(&hash)
	if errors.Is(err, sql.ErrNoRows) || err == nil && hash != user.PasswordHash {
		return domain.InvalidCredentials
	}
	if err != nil {
		return mapped(err)
	}
	now := s.Clock.Now()
	if !now.Before(expires) {
		return domain.InvalidCredentials
	}
	if _, err = tx.ExecContext(ctx, "DELETE FROM auth_sessions WHERE token_digest=$1", oldDigest[:]); err != nil {
		return mapped(err)
	}
	if _, err = tx.ExecContext(ctx, "INSERT INTO auth_sessions(token_digest,user_id,created_at,expires_at) VALUES($1,$2,$3,$4)", digest[:], user.ID, expires.Add(-7*24*time.Hour), expires); err != nil {
		return mapped(err)
	}
	return mapped(tx.Commit())
}

type querier interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func session(ctx context.Context, q querier, digest [32]byte, now time.Time) (usecase.User, error) {
	var u usecase.User
	err := q.QueryRowContext(ctx, "SELECT u.id::text,u.login_id,u.password_hash FROM users u JOIN auth_sessions a ON a.user_id=u.id WHERE a.token_digest=$1 AND a.expires_at>$2", digest[:], now).Scan(&u.ID, &u.LoginID, &u.PasswordHash)
	if errors.Is(err, sql.ErrNoRows) {
		return u, domain.Unauthorized
	}
	return u, mapped(err)
}
func (s *Store) Me(ctx context.Context, digest [32]byte) (usecase.User, error) {
	return session(ctx, s.DB, digest, s.Clock.Now())
}
func (s *Store) lockedSession(ctx context.Context, tx *sql.Tx, digest [32]byte) (usecase.User, error) {
	var id string
	err := tx.QueryRowContext(ctx, "SELECT u.id::text FROM users u WHERE u.id=(SELECT user_id FROM auth_sessions WHERE token_digest=$1) FOR UPDATE", digest[:]).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return usecase.User{}, domain.Unauthorized
	}
	if err != nil {
		return usecase.User{}, mapped(err)
	}
	// 待機中のログアウト・変更と有効期限を、行ロック取得後の現在時刻でもう一度確認する。
	return session(ctx, tx, digest, s.Clock.Now())
}
func (s *Store) Logout(ctx context.Context, digest [32]byte) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return mapped(err)
	}
	defer tx.Rollback()
	_, err = s.lockedSession(ctx, tx, digest)
	if errors.Is(err, domain.Unauthorized) {
		return nil
	}
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "DELETE FROM auth_sessions WHERE token_digest=$1", digest[:]); err != nil {
		return mapped(err)
	}
	return mapped(tx.Commit())
}
func (s *Store) change(ctx context.Context, digest [32]byte, oldHash, newHash string, deletion bool) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return mapped(err)
	}
	defer tx.Rollback()
	u, err := s.lockedSession(ctx, tx, digest)
	if err != nil {
		return err
	}
	if u.PasswordHash != oldHash {
		return domain.Unauthorized
	}
	if deletion {
		_, err = tx.ExecContext(ctx, "DELETE FROM users WHERE id=$1", u.ID)
	} else {
		_, err = tx.ExecContext(ctx, "UPDATE users SET password_hash=$2,updated_at=$3 WHERE id=$1", u.ID, newHash, s.Clock.Now())
		if err == nil {
			_, err = tx.ExecContext(ctx, "DELETE FROM auth_sessions WHERE user_id=$1", u.ID)
		}
	}
	if err != nil {
		return mapped(err)
	}
	return mapped(tx.Commit())
}
func (s *Store) ChangePassword(ctx context.Context, digest [32]byte, oldHash, newHash string) error {
	return s.change(ctx, digest, oldHash, newHash, false)
}
func (s *Store) DeleteUser(ctx context.Context, digest [32]byte, oldHash string) error {
	return s.change(ctx, digest, oldHash, "", true)
}
func (s *Store) Save(ctx context.Context, digest [32]byte, resultID string, r domain.Result, payload [32]byte) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return mapped(err)
	}
	defer tx.Rollback()
	u, err := s.lockedSession(ctx, tx, digest)
	if err != nil {
		return err
	}
	if u.ID != r.PlayUserID {
		return domain.AccountChanged
	}
	var existing []byte
	err = tx.QueryRowContext(ctx, "SELECT payload_digest FROM typing_result_receipts WHERE user_id=$1 AND result_id=$2", u.ID, resultID).Scan(&existing)
	if err == nil {
		if bytes.Equal(existing, payload[:]) {
			return nil
		}
		return domain.ResultConflict
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return mapped(err)
	}
	now := s.Clock.Now()
	if _, err = tx.ExecContext(ctx, "INSERT INTO typing_result_receipts(user_id,result_id,payload_digest,created_at) VALUES($1,$2,$3,$4)", u.ID, resultID, payload[:], now); err != nil {
		return mapped(err)
	}
	for _, v := range r.Alphabet {
		_, err = tx.ExecContext(ctx, `INSERT INTO user_letter_stats(user_id,letter,total_count,correct_count,correct_duration_ms,created_at,updated_at) VALUES($1,$2,$3,$4,$5,$6,$6)
 ON CONFLICT(user_id,letter) DO UPDATE SET total_count=user_letter_stats.total_count+EXCLUDED.total_count,correct_count=user_letter_stats.correct_count+EXCLUDED.correct_count,correct_duration_ms=user_letter_stats.correct_duration_ms+EXCLUDED.correct_duration_ms,updated_at=EXCLUDED.updated_at`, u.ID, v.Letter, v.TotalCount, v.CorrectCount, v.CorrectDurationMs, now)
		if err != nil {
			return mapped(err)
		}
	}
	for _, v := range r.Hiragana {
		_, err = tx.ExecContext(ctx, `INSERT INTO user_hiragana_stats(user_id,unit,attempt_count,completed_count,clean_count,completed_duration_ms,created_at,updated_at) VALUES($1,$2,$3,$4,$5,$6,$7,$7)
 ON CONFLICT(user_id,unit) DO UPDATE SET attempt_count=user_hiragana_stats.attempt_count+EXCLUDED.attempt_count,completed_count=user_hiragana_stats.completed_count+EXCLUDED.completed_count,clean_count=user_hiragana_stats.clean_count+EXCLUDED.clean_count,completed_duration_ms=user_hiragana_stats.completed_duration_ms+EXCLUDED.completed_duration_ms,updated_at=EXCLUDED.updated_at`, u.ID, v.Unit, v.AttemptCount, v.CompletedCount, v.CleanCount, v.CompletedDurationMs, now)
		if err != nil {
			return mapped(err)
		}
	}
	return mapped(tx.Commit())
}
func (s *Store) Stats(ctx context.Context, digest [32]byte) (string, []domain.LetterDelta, []domain.HiraganaDelta, error) {
	// 認証と両配列を一つのスナップショットで読む。保存途中の片側だけを利用者に見せない。
	tx, err := s.DB.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return "", nil, nil, mapped(err)
	}
	defer tx.Rollback()
	u, err := session(ctx, tx, digest, s.Clock.Now())
	if err != nil {
		return "", nil, nil, err
	}
	a := []domain.LetterDelta{}
	h := []domain.HiraganaDelta{}
	rows, err := tx.QueryContext(ctx, "SELECT letter,total_count,correct_count,correct_duration_ms FROM user_letter_stats WHERE user_id=$1", u.ID)
	if err != nil {
		return "", nil, nil, mapped(err)
	}
	for rows.Next() {
		var v domain.LetterDelta
		if err = rows.Scan(&v.Letter, &v.TotalCount, &v.CorrectCount, &v.CorrectDurationMs); err != nil {
			rows.Close()
			return "", nil, nil, mapped(err)
		}
		a = append(a, v)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return "", nil, nil, mapped(err)
	}
	rows, err = tx.QueryContext(ctx, "SELECT unit,attempt_count,completed_count,clean_count,completed_duration_ms FROM user_hiragana_stats WHERE user_id=$1", u.ID)
	if err != nil {
		return "", nil, nil, mapped(err)
	}
	for rows.Next() {
		var v domain.HiraganaDelta
		if err = rows.Scan(&v.Unit, &v.AttemptCount, &v.CompletedCount, &v.CleanCount, &v.CompletedDurationMs); err != nil {
			rows.Close()
			return "", nil, nil, mapped(err)
		}
		h = append(h, v)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return "", nil, nil, mapped(err)
	}
	if err = tx.Commit(); err != nil {
		return "", nil, nil, mapped(err)
	}
	return u.ID, a, h, nil
}
func (s *Store) DeleteExpiredSessions(ctx context.Context) error {
	_, err := s.DB.ExecContext(ctx, "DELETE FROM auth_sessions WHERE expires_at<=$1", s.Clock.Now())
	return mapped(err)
}
