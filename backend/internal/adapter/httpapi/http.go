package httpapi

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"reflect"
	"strconv"
	"time"
	"unicode/utf8"

	"github.com/hisho-123/random_typing_backend/internal/domain"
	"github.com/hisho-123/random_typing_backend/internal/usecase"
)

const CookieName = "__Host-random_typing_session"
const MaxBodyBytes = 32 * 1024

type Limiter interface {
	Allow([]string, time.Time) (bool, time.Duration)
}
type Config struct {
	PublicOrigin   string
	TrustedProxies []netip.Prefix
	Logger         *slog.Logger
}
type Handler struct {
	service *usecase.Service
	config  Config
	limiter Limiter
	mux     *http.ServeMux
}

func New(service *usecase.Service, limiter Limiter, config Config) (http.Handler, error) {
	u, err := url.Parse(config.PublicOrigin)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" || len(config.TrustedProxies) == 0 {
		return nil, fmt.Errorf("HTTPS public origin and trusted proxy CIDRs are required")
	}
	if config.Logger == nil {
		config.Logger = slog.New(slog.NewJSONHandler(io.Discard, nil))
	}
	h := &Handler{service: service, config: config, limiter: limiter, mux: http.NewServeMux()}
	h.mux.HandleFunc("POST /api/v1/users", h.register)
	h.mux.HandleFunc("POST /api/v1/sessions", h.login)
	h.mux.HandleFunc("DELETE /api/v1/sessions/current", h.logout)
	h.mux.HandleFunc("GET /api/v1/me", h.me)
	h.mux.HandleFunc("PUT /api/v1/me/password", h.password)
	h.mux.HandleFunc("POST /api/v1/me/deletion", h.deletion)
	h.mux.HandleFunc("PUT /api/v1/me/typing-results/{resultId}", h.save)
	h.mux.HandleFunc("GET /api/v1/me/typing-stats", h.stats)
	return h, nil
}

type responseWriter struct {
	http.ResponseWriter
	status int
}

func (w *responseWriter) WriteHeader(status int) {
	if w.status == 0 {
		w.status = status
		w.ResponseWriter.WriteHeader(status)
	}
}
func (w *responseWriter) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.WriteHeader(200)
	}
	return w.ResponseWriter.Write(b)
}
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	started := time.Now()
	rw := &responseWriter{ResponseWriter: w}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	var idBytes [16]byte
	_, _ = rand.Read(idBytes[:])
	id := hex.EncodeToString(idBytes[:])
	w.Header().Set("X-Request-ID", id)
	defer func() {
		if recover() != nil {
			writeError(rw, 500, "internal_error")
		}
		route := r.Pattern
		if route == "" {
			route = "unmatched"
		}
		if rw.status == 0 {
			rw.status = 200
		}
		// ログ項目を許可リストにし、URL・ヘッダー・本文・内部エラーに含まれる秘密を記録しない。
		h.config.Logger.Info("request", "requestId", id, "route", route, "status", rw.status, "durationMs", time.Since(started).Milliseconds())
	}()
	source, ok := h.source(r)
	if !ok {
		writeError(rw, 400, "invalid_input")
		return
	}
	if r.Method != "GET" && r.Method != "HEAD" && (len(r.Header.Values("Origin")) != 1 || r.Header.Get("Origin") != h.config.PublicOrigin) {
		writeError(rw, 403, "invalid_origin")
		return
	}
	r = r.WithContext(context.WithValue(r.Context(), sourceKey{}, source))
	h.mux.ServeHTTP(rw, r)
}

type sourceKey struct{}

func (h *Handler) source(r *http.Request) (string, bool) {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return "", false
	}
	peer, err := netip.ParseAddr(host)
	if err != nil {
		return "", false
	}
	peer = peer.Unmap()
	trusted := false
	for _, prefix := range h.config.TrustedProxies {
		if prefix.Contains(peer) {
			trusted = true
			break
		}
	}
	if !trusted || len(r.Header.Values("X-Real-IP")) != 1 {
		return "", false
	}
	source, err := netip.ParseAddr(r.Header.Get("X-Real-IP"))
	if err != nil || source.Zone() != "" {
		return "", false
	}
	return source.Unmap().String(), true
}
func writeError(w http.ResponseWriter, status int, code string) {
	writeJSON(w, status, struct {
		Code string `json:"code"`
	}{code})
}
func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
func fail(w http.ResponseWriter, err error) {
	status := 500
	code := "internal_error"
	var e domain.Error
	if errors.As(err, &e) {
		code = string(e)
		switch e {
		case domain.InvalidInput, domain.InvalidCurrentPassword:
			status = 400
		case domain.Unauthorized, domain.InvalidCredentials:
			status = 401
		case domain.LoginIDTaken, domain.AccountChanged, domain.ResultConflict, domain.StatsLimitReached:
			status = 409
		case domain.Unavailable:
			status = 503
		default:
			code = "internal_error"
		}
	}
	writeError(w, status, code)
}
func cookie(r *http.Request) string {
	all := r.CookiesNamed(CookieName)
	if len(all) != 1 {
		return ""
	}
	return all[0].Value
}
func setCookie(w http.ResponseWriter, token string, expires time.Time) {
	http.SetCookie(w, &http.Cookie{Name: CookieName, Value: token, Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode, Expires: expires, MaxAge: 7 * 24 * 60 * 60})
}
func clearCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{Name: CookieName, Value: "", Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode, Expires: time.Unix(1, 0), MaxAge: -1})
}
func (h *Handler) rate(w http.ResponseWriter, r *http.Request, id string) bool {
	key := "source:" + r.Context().Value(sourceKey{}).(string)
	if id != "" {
		key = "login:" + id
	}
	ok, retry := h.limiter.Allow([]string{key}, h.service.Clock.Now())
	if !ok {
		w.Header().Set("Retry-After", strconv.Itoa(int(math.Ceil(retry.Seconds()))))
		writeError(w, 429, "rate_limited")
	}
	return ok
}
func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || media != "application/json" {
		writeError(w, 415, "unsupported_media_type")
		return false
	}
	b, err := io.ReadAll(io.LimitReader(r.Body, MaxBodyBytes+1))
	if err != nil {
		writeError(w, 400, "invalid_input")
		return false
	}
	if len(b) > MaxBodyBytes {
		writeError(w, 413, "body_too_large")
		return false
	}
	if !utf8.Valid(b) {
		writeError(w, 400, "invalid_input")
		return false
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	if err = shape(d, reflect.TypeOf(v).Elem()); err == nil {
		_, err = d.Token()
		if errors.Is(err, io.EOF) {
			err = nil
		} else if err == nil {
			err = domain.InvalidInput
		}
	}
	if err == nil {
		err = json.Unmarshal(b, v)
	}
	if err != nil {
		writeError(w, 400, "invalid_input")
		return false
	}
	return true
}

// encoding/json の通常の構造体変換は重複・大文字違い・null・欠落を許すため、全階層で先に形を確認する。
func shape(d *json.Decoder, t reflect.Type) error {
	token, err := d.Token()
	if err != nil {
		return err
	}
	if token == nil {
		return domain.InvalidInput
	}
	switch t.Kind() {
	case reflect.Struct:
		if token != json.Delim('{') {
			return domain.InvalidInput
		}
		fields := map[string]reflect.Type{}
		for i := 0; i < t.NumField(); i++ {
			f := t.Field(i)
			fields[f.Tag.Get("json")] = f.Type
		}
		seen := map[string]bool{}
		for d.More() {
			key, err := d.Token()
			if err != nil {
				return err
			}
			name, ok := key.(string)
			typ, exists := fields[name]
			if !ok || !exists || seen[name] {
				return domain.InvalidInput
			}
			seen[name] = true
			if err = shape(d, typ); err != nil {
				return err
			}
		}
		if _, err = d.Token(); err != nil {
			return err
		}
		if len(seen) != len(fields) {
			return domain.InvalidInput
		}
	case reflect.Slice:
		if token != json.Delim('[') {
			return domain.InvalidInput
		}
		for d.More() {
			if err = shape(d, t.Elem()); err != nil {
				return err
			}
		}
		if _, err = d.Token(); err != nil {
			return err
		}
	case reflect.String:
		if _, ok := token.(string); !ok {
			return domain.InvalidInput
		}
	case reflect.Int64:
		number, ok := token.(json.Number)
		if !ok {
			return domain.InvalidInput
		}
		if _, err = number.Int64(); err != nil {
			return domain.InvalidInput
		}
	default:
		return domain.InvalidInput
	}
	return nil
}

type credentials struct {
	LoginID  string `json:"loginId"`
	Password string `json:"password"`
}

func (h *Handler) register(w http.ResponseWriter, r *http.Request) {
	if !h.rate(w, r, "") {
		return
	}
	var body credentials
	if !decode(w, r, &body) {
		return
	}
	u, err := h.service.Register(r.Context(), body.LoginID, body.Password)
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, 201, u)
}
func (h *Handler) login(w http.ResponseWriter, r *http.Request) {
	if !h.rate(w, r, "") {
		return
	}
	var body credentials
	if !decode(w, r, &body) {
		return
	}
	id, err := domain.NormalizeLoginID(body.LoginID)
	if err != nil {
		fail(w, err)
		return
	}
	if !h.rate(w, r, id) {
		return
	}
	u, token, expires, err := h.service.Login(r.Context(), body.LoginID, body.Password, cookie(r))
	if err != nil {
		fail(w, err)
		return
	}
	setCookie(w, token, expires)
	writeJSON(w, 200, u)
}
func (h *Handler) logout(w http.ResponseWriter, r *http.Request) {
	if err := h.service.Logout(r.Context(), cookie(r)); err != nil {
		fail(w, err)
		return
	}
	clearCookie(w)
	w.WriteHeader(204)
}
func (h *Handler) me(w http.ResponseWriter, r *http.Request) {
	u, err := h.service.Me(r.Context(), cookie(r))
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, 200, u)
}
func (h *Handler) password(w http.ResponseWriter, r *http.Request) {
	if !h.rate(w, r, "") {
		return
	}
	var body struct {
		CurrentPassword string `json:"currentPassword"`
		NewPassword     string `json:"newPassword"`
	}
	if !decode(w, r, &body) {
		return
	}
	if err := h.service.ChangePassword(r.Context(), cookie(r), body.CurrentPassword, body.NewPassword); err != nil {
		fail(w, err)
		return
	}
	clearCookie(w)
	w.WriteHeader(204)
}
func (h *Handler) deletion(w http.ResponseWriter, r *http.Request) {
	if !h.rate(w, r, "") {
		return
	}
	var body struct {
		CurrentPassword string `json:"currentPassword"`
	}
	if !decode(w, r, &body) {
		return
	}
	if err := h.service.DeleteUser(r.Context(), cookie(r), body.CurrentPassword); err != nil {
		fail(w, err)
		return
	}
	clearCookie(w)
	w.WriteHeader(204)
}
func (h *Handler) save(w http.ResponseWriter, r *http.Request) {
	var body domain.Result
	if !decode(w, r, &body) {
		return
	}
	if err := h.service.Save(r.Context(), cookie(r), r.PathValue("resultId"), body); err != nil {
		fail(w, err)
		return
	}
	w.WriteHeader(204)
}
func (h *Handler) stats(w http.ResponseWriter, r *http.Request) {
	stats, err := h.service.Stats(r.Context(), cookie(r))
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, 200, stats)
}
