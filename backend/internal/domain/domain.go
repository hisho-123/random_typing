package domain

import (
	"crypto/sha256"
	"encoding/json"
	"math/big"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

type Error string

func (e Error) Error() string { return string(e) }

const (
	InvalidInput           Error = "invalid_input"
	InvalidCredentials     Error = "invalid_credentials"
	Unauthorized           Error = "unauthorized"
	InvalidCurrentPassword Error = "invalid_current_password"
	LoginIDTaken           Error = "login_id_taken"
	AccountChanged         Error = "account_changed"
	ResultConflict         Error = "result_conflict"
	StatsLimitReached      Error = "stats_limit_reached"
	Unavailable            Error = "unavailable"
)

var loginIDPattern = regexp.MustCompile(`^[a-zA-Z0-9_-]{3,50}$`)
var userIDPattern = regexp.MustCompile(`^[1-9][0-9]*$`)
var uuidPattern = regexp.MustCompile(`(?i)^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

func NormalizeLoginID(s string) (string, error) {
	if !loginIDPattern.MatchString(s) {
		return "", InvalidInput
	}
	return strings.ToLower(s), nil
}
func NormalizePassword(s string) (string, error) {
	if !utf8.ValidString(s) {
		return "", InvalidInput
	}
	s = norm.NFC.String(s)
	if n := utf8.RuneCountInString(s); n < 15 || n > 128 {
		return "", InvalidInput
	}
	return s, nil
}
func ValidUserID(s string) bool {
	_, err := strconv.ParseInt(s, 10, 64)
	return err == nil && userIDPattern.MatchString(s)
}
func ValidResultID(s string) bool { return uuidPattern.MatchString(s) }

// 出題順は文字コード順とは異なるため、ローマ字対応表の順序を一か所で固定する。
var hiraganaOrder = strings.Fields("あ い う え お か き く け こ さ し す せ そ た ち つ て と な に ぬ ね の は ひ ふ へ ほ ま み む め も や ゆ よ ら り る れ ろ わ を が ぎ ぐ げ ご ざ じ ず ぜ ぞ だ づ で ど ば び ぶ べ ぼ ぱ ぴ ぷ ぺ ぽ ん きゃ きゅ きょ しゃ しゅ しょ ちゃ ちゅ ちょ にゃ にゅ にょ ひゃ ひゅ ひょ みゃ みゅ みょ りゃ りゅ りょ ぎゃ ぎゅ ぎょ じゃ じゅ じょ びゃ びゅ びょ ぴゃ ぴゅ ぴょ っ")

func hiraganaIndex(s string) int {
	for i, v := range hiraganaOrder {
		if s == v {
			return i
		}
	}
	return -1
}

type LetterDelta struct {
	Letter            string `json:"letter"`
	TotalCount        int64  `json:"totalCount"`
	CorrectCount      int64  `json:"correctCount"`
	CorrectDurationMs int64  `json:"correctDurationMs"`
}
type HiraganaDelta struct {
	Unit                string `json:"unit"`
	AttemptCount        int64  `json:"attemptCount"`
	CompletedCount      int64  `json:"completedCount"`
	CleanCount          int64  `json:"cleanCount"`
	CompletedDurationMs int64  `json:"completedDurationMs"`
}
type Result struct {
	PlayUserID      string          `json:"playUserId"`
	DurationSeconds int64           `json:"durationSeconds"`
	Alphabet        []LetterDelta   `json:"alphabet"`
	Hiragana        []HiraganaDelta `json:"hiragana"`
}

func (r Result) Validate() error {
	if !ValidUserID(r.PlayUserID) || (r.DurationSeconds != 60 && r.DurationSeconds != 120 && r.DurationSeconds != 240) || r.Alphabet == nil || r.Hiragana == nil || len(r.Alphabet) > 26 || len(r.Hiragana) > 104 || len(r.Alphabet)+len(r.Hiragana) == 0 {
		return InvalidInput
	}
	maxMs := r.DurationSeconds * 1000
	seen := map[string]bool{}
	var total, duration int64
	for _, v := range r.Alphabet {
		if len(v.Letter) != 1 || v.Letter[0] < 'a' || v.Letter[0] > 'z' || seen[v.Letter] || v.TotalCount < 1 || v.TotalCount > 10000 || v.CorrectCount < 0 || v.CorrectCount > v.TotalCount || v.CorrectDurationMs < 0 || v.CorrectDurationMs > maxMs || (v.CorrectCount == 0 && v.CorrectDurationMs != 0) {
			return InvalidInput
		}
		seen[v.Letter] = true
		total += v.TotalCount
		duration += v.CorrectDurationMs
	}
	if total > 10000 || duration > maxMs {
		return InvalidInput
	}
	seen = map[string]bool{}
	total = 0
	duration = 0
	var completed int64
	for _, v := range r.Hiragana {
		if hiraganaIndex(v.Unit) < 0 || seen[v.Unit] || v.AttemptCount < 1 || v.AttemptCount > 10000 || v.CompletedCount < 0 || v.CompletedCount > v.AttemptCount || v.CleanCount < 0 || v.CleanCount > v.CompletedCount || v.CompletedDurationMs < 0 || v.CompletedDurationMs > maxMs || (v.CompletedCount == 0 && v.CompletedDurationMs != 0) {
			return InvalidInput
		}
		seen[v.Unit] = true
		total += v.AttemptCount
		completed += v.CompletedCount
		duration += v.CompletedDurationMs
	}
	if total > 10000 || duration > maxMs || total-completed > 1 {
		return InvalidInput
	}
	return nil
}
func (r Result) Digest() [32]byte {
	// コピーして整列し、呼出元が保持する確定差分を変更せずに再送の同一性を判定する。
	r.Alphabet = append([]LetterDelta{}, r.Alphabet...)
	r.Hiragana = append([]HiraganaDelta{}, r.Hiragana...)
	sort.Slice(r.Alphabet, func(i, j int) bool { return r.Alphabet[i].Letter < r.Alphabet[j].Letter })
	sort.Slice(r.Hiragana, func(i, j int) bool { return r.Hiragana[i].Unit < r.Hiragana[j].Unit })
	b, _ := json.Marshal(struct {
		Version string `json:"version"`
		Result  Result `json:"result"`
	}{"v1", r})
	return sha256.Sum256(b)
}

// big.Int で比を求めることで BIGINT 上限でも中間積のオーバーフローと浮動小数誤差を防ぐ。
func Ratio(n, d, scale int64) *string {
	if d == 0 {
		return nil
	}
	x := new(big.Int).Mul(big.NewInt(n), big.NewInt(scale))
	x.Mul(x, big.NewInt(10))
	q, rem := new(big.Int), new(big.Int)
	q.QuoRem(x, big.NewInt(d), rem)
	if rem.Mul(rem, big.NewInt(2)).Cmp(big.NewInt(d)) >= 0 {
		q.Add(q, big.NewInt(1))
	}
	whole, frac := new(big.Int), new(big.Int)
	whole.QuoRem(q, big.NewInt(10), frac)
	s := whole.String() + "." + frac.String()
	return &s
}

type LetterStats struct {
	Letter            string  `json:"letter"`
	TotalCount        string  `json:"totalCount"`
	CorrectCount      string  `json:"correctCount"`
	CorrectDurationMs string  `json:"correctDurationMs"`
	AccuracyPercent   *string `json:"accuracyPercent"`
	SpeedPerSecond    *string `json:"speedPerSecond"`
}
type HiraganaStats struct {
	Unit                string  `json:"unit"`
	AttemptCount        string  `json:"attemptCount"`
	CompletedCount      string  `json:"completedCount"`
	CleanCount          string  `json:"cleanCount"`
	CompletedDurationMs string  `json:"completedDurationMs"`
	AccuracyPercent     *string `json:"accuracyPercent"`
	SpeedPerSecond      *string `json:"speedPerSecond"`
}
type Stats struct {
	UserID   string          `json:"userId"`
	Alphabet []LetterStats   `json:"alphabet"`
	Hiragana []HiraganaStats `json:"hiragana"`
}

func MakeStats(id string, alphabet []LetterDelta, hiragana []HiraganaDelta) Stats {
	out := Stats{UserID: id, Alphabet: []LetterStats{}, Hiragana: []HiraganaStats{}}
	sort.Slice(alphabet, func(i, j int) bool { return alphabet[i].Letter < alphabet[j].Letter })
	sort.Slice(hiragana, func(i, j int) bool { return hiraganaIndex(hiragana[i].Unit) < hiraganaIndex(hiragana[j].Unit) })
	f := func(n int64) string { return strconv.FormatInt(n, 10) }
	for _, v := range alphabet {
		out.Alphabet = append(out.Alphabet, LetterStats{v.Letter, f(v.TotalCount), f(v.CorrectCount), f(v.CorrectDurationMs), Ratio(v.CorrectCount, v.TotalCount, 100), Ratio(v.CorrectCount, v.CorrectDurationMs, 1000)})
	}
	for _, v := range hiragana {
		out.Hiragana = append(out.Hiragana, HiraganaStats{v.Unit, f(v.AttemptCount), f(v.CompletedCount), f(v.CleanCount), f(v.CompletedDurationMs), Ratio(v.CleanCount, v.AttemptCount, 100), Ratio(v.CompletedCount, v.CompletedDurationMs, 1000)})
	}
	return out
}
