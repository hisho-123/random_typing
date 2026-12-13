package domain

import (
	"encoding/json"
	"math"
	"strings"
	"testing"
)

func TestBU01_LoginID(t *testing.T) {
	for _, tc := range []struct {
		in, out string
		valid   bool
	}{{"ab", "", false}, {"Ab_", "ab_", true}, {strings.Repeat("A", 50), strings.Repeat("a", 50), true}, {strings.Repeat("a", 51), "", false}, {"a-b", "a-b", true}, {" abc", "", false}, {"abc ", "", false}, {"Ａbc", "", false}, {"a\tb", "", false}} {
		t.Run(tc.in, func(t *testing.T) {
			out, err := NormalizeLoginID(tc.in)
			if (err == nil) != tc.valid || out != tc.out {
				t.Fatalf("got %q %v", out, err)
			}
		})
	}
}
func TestBU01_PasswordNFC(t *testing.T) {
	for _, n := range []int{14, 15, 128, 129} {
		t.Run(strings.Repeat("x", n), func(t *testing.T) {
			_, err := NormalizePassword(strings.Repeat("界", n))
			if (err == nil) != (n >= 15 && n <= 128) {
				t.Fatal(err)
			}
		})
	}
	a, _ := NormalizePassword(strings.Repeat("é", 15))
	b, err := NormalizePassword(strings.Repeat("e\u0301", 15))
	if err != nil || a != b {
		t.Fatalf("NFC %q %q %v", a, b, err)
	}
	if s, err := NormalizePassword("  keep spaces  "); err != nil || s != "  keep spaces  " {
		t.Fatal(s, err)
	}
	if _, err := NormalizePassword(string([]byte{0xff})); err == nil {
		t.Fatal("invalid utf8 accepted")
	}
}
func TestBU04_Ratio(t *testing.T) {
	for _, tc := range []struct {
		n, d, scale int64
		want        string
	}{{1, 2, 100, "50.0"}, {1, 150, 1000, "6.7"}, {1, 3, 100, "33.3"}, {2, 600, 1000, "3.3"}, {9, 60000, 1000, "0.2"}, {math.MaxInt64, math.MaxInt64, 100, "100.0"}, {0, 1, 1000, "0.0"}, {math.MaxInt64, 1, 1000, "9223372036854775807000.0"}} {
		got := Ratio(tc.n, tc.d, tc.scale)
		if got == nil || *got != tc.want {
			t.Fatalf("%+v got %v", tc, got)
		}
	}
	if Ratio(1, 0, 1000) != nil {
		t.Fatal("zero divisor")
	}
}
func validResult() Result {
	return Result{"42", 60, []LetterDelta{{"a", 1, 1, 200}, {"k", 1, 1, 100}}, []HiraganaDelta{{"か", 1, 1, 1, 300}}}
}
func TestBU05_ResultValidation(t *testing.T) {
	for _, tc := range []struct {
		name  string
		edit  func(*Result)
		valid bool
	}{
		{"valid", func(r *Result) {}, true}, {"invalidUser", func(r *Result) { r.PlayUserID = "042" }, false}, {"overflowUser", func(r *Result) { r.PlayUserID = "9223372036854775808" }, false},
		{"duration120", func(r *Result) { r.DurationSeconds = 120 }, true}, {"duration240", func(r *Result) { r.DurationSeconds = 240 }, true}, {"durationOther", func(r *Result) { r.DurationSeconds = 61 }, false},
		{"missingAlphabet", func(r *Result) { r.Alphabet = nil }, false}, {"missingHiragana", func(r *Result) { r.Hiragana = nil }, false}, {"alphabetOnly", func(r *Result) { r.Hiragana = []HiraganaDelta{} }, true}, {"hiraganaOnly", func(r *Result) { r.Alphabet = []LetterDelta{} }, true}, {"bothEmpty", func(r *Result) { r.Alphabet = []LetterDelta{}; r.Hiragana = []HiraganaDelta{} }, false},
		{"duplicateLetter", func(r *Result) { r.Alphabet[1].Letter = "a" }, false}, {"uppercase", func(r *Result) { r.Alphabet[0].Letter = "A" }, false}, {"emptyLetter", func(r *Result) { r.Alphabet[0].Letter = "" }, false}, {"wrongLetter", func(r *Result) { r.Alphabet[0].Letter = "'" }, false}, {"negativeLetter", func(r *Result) { r.Alphabet[0].CorrectCount = -1 }, false}, {"zeroLetter", func(r *Result) { r.Alphabet[0].TotalCount = 0 }, false}, {"correctOver", func(r *Result) { r.Alphabet[0].CorrectCount = 2 }, false}, {"zeroCorrectTime", func(r *Result) { r.Alphabet[0].CorrectCount = 0 }, false},
		{"letterTimeAt", func(r *Result) { r.Alphabet[0].CorrectDurationMs = 59900 }, true}, {"letterTimeOver", func(r *Result) { r.Alphabet[0].CorrectDurationMs = 59901 }, false}, {"letterNegativeTime", func(r *Result) { r.Alphabet[0].CorrectDurationMs = -1 }, false}, {"letterHugeTime", func(r *Result) { r.Alphabet[0].CorrectDurationMs = math.MaxInt64 }, false}, {"letterCountAt", func(r *Result) { r.Alphabet[0].TotalCount = 9999 }, true}, {"letterCountOver", func(r *Result) { r.Alphabet[0].TotalCount = 10000 }, false}, {"letterHugeCount", func(r *Result) { r.Alphabet[0].TotalCount = math.MaxInt64 }, false},
		{"duplicateUnit", func(r *Result) { r.Hiragana = append(r.Hiragana, r.Hiragana[0]) }, false}, {"wrongUnit", func(r *Result) { r.Hiragana[0].Unit = "ぢ" }, false}, {"zeroAttempt", func(r *Result) { r.Hiragana[0].AttemptCount = 0 }, false}, {"negativeClean", func(r *Result) { r.Hiragana[0].CleanCount = -1 }, false}, {"cleanOver", func(r *Result) { r.Hiragana[0].CleanCount = 2 }, false}, {"completedOver", func(r *Result) { r.Hiragana[0].CompletedCount = 2 }, false}, {"negativeCompleted", func(r *Result) { r.Hiragana[0].CompletedCount = -1 }, false}, {"zeroCompletedTime", func(r *Result) { r.Hiragana[0].CompletedCount = 0; r.Hiragana[0].CleanCount = 0 }, false},
		{"hiraganaTimeAt", func(r *Result) { r.Hiragana[0].CompletedDurationMs = 60000 }, true}, {"hiraganaTimeOver", func(r *Result) { r.Hiragana[0].CompletedDurationMs = 60001 }, false}, {"hiraganaNegativeTime", func(r *Result) { r.Hiragana[0].CompletedDurationMs = -1 }, false}, {"hiraganaCountAt", func(r *Result) { r.Hiragana[0].AttemptCount = 10000; r.Hiragana[0].CompletedCount = 9999 }, true}, {"hiraganaCountOver", func(r *Result) { r.Hiragana[0].AttemptCount = 10001; r.Hiragana[0].CompletedCount = 10000 }, false},
		{"twoIncomplete", func(r *Result) { r.Hiragana[0].AttemptCount = 3 }, false}, {"oneIncomplete", func(r *Result) { r.Hiragana[0].AttemptCount = 2 }, true}, {"sumHiraganaTimeOver", func(r *Result) {
			r.Hiragana[0].CompletedDurationMs = 60000
			r.Hiragana = append(r.Hiragana, HiraganaDelta{"ん", 1, 1, 1, 1})
		}, false}, {"sumHiraganaCountOver", func(r *Result) {
			r.Hiragana[0].AttemptCount = 10000
			r.Hiragana[0].CompletedCount = 10000
			r.Hiragana = append(r.Hiragana, HiraganaDelta{"ん", 1, 1, 1, 1})
		}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := validResult()
			tc.edit(&r)
			err := r.Validate()
			if (err == nil) != tc.valid {
				t.Fatalf("valid=%v err=%v result=%+v", tc.valid, err, r)
			}
		})
	}
}
func TestBU05_DigestCanonical(t *testing.T) {
	a := validResult()
	b := validResult()
	b.Alphabet[0], b.Alphabet[1] = b.Alphabet[1], b.Alphabet[0]
	if a.Digest() != b.Digest() {
		t.Fatal("row order changed digest")
	}
	if b.Alphabet[0].Letter != "k" {
		t.Fatal("mutated input")
	}
	b.DurationSeconds = 120
	if a.Digest() == b.Digest() {
		t.Fatal("different content same digest")
	}
	a = validResult()
	data := []byte(`{"hiragana":[{"completedDurationMs":300,"cleanCount":1,"unit":"か","completedCount":1,"attemptCount":1}],"alphabet":[{"letter":"k","totalCount":1,"correctCount":1,"correctDurationMs":100},{"letter":"a","totalCount":1,"correctCount":1,"correctDurationMs":200}],"durationSeconds":60,"playUserId":"42"}`)
	if err := json.Unmarshal(data, &b); err != nil {
		t.Fatal(err)
	}
	if a.Digest() != b.Digest() {
		t.Fatal("json layout changed digest")
	}
}
func TestBU04_StatsOrdering(t *testing.T) {
	if len(hiraganaOrder) != 104 {
		t.Fatal(len(hiraganaOrder))
	}
	seen := map[string]bool{}
	for _, s := range hiraganaOrder {
		if seen[s] {
			t.Fatal(s)
		}
		seen[s] = true
	}
	s := MakeStats("1", []LetterDelta{{"z", 2, 1, 150}, {"a", 1, 0, 0}}, []HiraganaDelta{{"っ", 3, 2, 1, 600}, {"ん", 1, 0, 0, 0}, {"あ", 1, 1, 1, 0}})
	if s.Alphabet[0].Letter != "a" || s.Hiragana[0].Unit != "あ" || s.Hiragana[1].Unit != "ん" || s.Hiragana[2].Unit != "っ" || s.Hiragana[0].SpeedPerSecond != nil || *s.Alphabet[1].SpeedPerSecond != "6.7" {
		t.Fatalf("%+v", s)
	}
}
func TestBU05_ResultID(t *testing.T) {
	for _, s := range []string{"12345678-1234-4234-8234-123456789abc", "12345678-1234-4234-B234-123456789ABC"} {
		if !ValidResultID(s) {
			t.Fatal(s)
		}
	}
	for _, s := range []string{"", "12345678-1234-1234-8234-123456789abc", "12345678-1234-4234-7234-123456789abc"} {
		if ValidResultID(s) {
			t.Fatal(s)
		}
	}
}
