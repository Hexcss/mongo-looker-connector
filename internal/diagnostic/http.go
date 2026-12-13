// Package diagnostic records fixed HTTP operation names and public error reasons.
package diagnostic

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"log/slog"
	"net/http"
	"regexp"
	"time"
)

const RequestID = "X-Request-ID"

var validID = regexp.MustCompile("^[0-9a-f]{32}$")

// AdoptUpstreamID correlates the proxy response with the configured gateway.
// Public request headers never supply this ID.
func AdoptUpstreamID(w http.ResponseWriter, headers http.Header) {
	if id := headers.Get(RequestID); validID.MatchString(id) {
		w.Header().Set(RequestID, id)
	}
}

type responseLog struct {
	http.ResponseWriter
	status       int
	code, reason string
}

func (w *responseLog) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *responseLog) WriteHeader(status int) {
	if w.status == 0 && status >= 200 {
		w.status = status
	}
	w.ResponseWriter.WriteHeader(status)
}

func (w *responseLog) Write(body []byte) (int, error) {
	if w.status == 0 {
		w.WriteHeader(http.StatusOK)
	}
	return w.ResponseWriter.Write(body)
}

// Serve takes a registered route template or fixed operation name. It never uses
// a request URL, header, path parameter, body or database error as a log field.
func Serve(w http.ResponseWriter, r *http.Request, service, route string, pools *SourcePools, next http.HandlerFunc) {
	var random [16]byte
	rand.Read(random[:])
	w.Header().Set(RequestID, hex.EncodeToString(random[:]))
	rec := &responseLog{ResponseWriter: w}
	start := time.Now()
	next(rec, r)
	status := rec.status
	if status == 0 {
		status = http.StatusOK
	}
	level := slog.LevelInfo
	if status >= 500 {
		level = slog.LevelError
	} else if status >= 400 {
		level = slog.LevelWarn
	}
	attrs := []slog.Attr{
		slog.String("request_id", w.Header().Get(RequestID)), slog.String("service", service),
		slog.String("route", route), slog.Int("status", status),
		slog.Float64("duration_ms", float64(time.Since(start).Microseconds())/1000),
	}
	if pools != nil {
		attrs = append(attrs, slog.Group("source_pools", pools.Static.stats("static"), pools.Managed.stats("managed")))
	}
	if rec.code != "" {
		attrs = append(attrs, slog.String("error_code", rec.code))
	}
	if rec.reason != "" {
		attrs = append(attrs, slog.String("reason", rec.reason))
	}
	if cache := w.Header().Get("X-MLC-Cache"); cache == "HIT" || cache == "MISS" {
		attrs = append(attrs, slog.String("cache", cache))
	}
	slog.LogAttrs(r.Context(), level, "HTTP request", attrs...)
}

// Fail accepts only operator-reviewed codes, reasons and messages. Stage is the
// one-based pipeline position, or zero when the error has no stage.
func Fail(w http.ResponseWriter, status int, code, message, reason string, stage int) {
	if rec, ok := w.(*responseLog); ok {
		rec.code, rec.reason = code, reason
	}
	failure := struct {
		Code      string `json:"code"`
		Message   string `json:"message"`
		Reason    string `json:"reason,omitempty"`
		Stage     int    `json:"stage,omitempty"`
		RequestID string `json:"requestId,omitempty"`
	}{code, message, reason, stage, w.Header().Get(RequestID)}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"error": failure})
}
