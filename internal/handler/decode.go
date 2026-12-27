package handler

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"strings"
)

const maxJSONBodyBytes = 1 << 20

var (
	errUnsupportedMediaType = errors.New("unsupported media type")
	errPayloadTooLarge      = errors.New("payload too large")
	errInvalidJSON          = errors.New("invalid json")
)

// invalidJSONError membawa nama field penyebab body ditolak (field tidak
// dikenal atau tipe salah) agar response validasi bisa memberi detail aman
// tanpa membocorkan isi body.
type invalidJSONError struct {
	field string
}

func (e *invalidJSONError) Error() string { return errInvalidJSON.Error() }
func (e *invalidJSONError) Unwrap() error { return errInvalidJSON }

// decodeJSON membaca body JSON secara ketat: Content-Type application/json,
// maks 1 MB, field tidak dikenal ditolak, dan hanya satu nilai JSON.
func decodeJSON(w http.ResponseWriter, r *http.Request, dst any) error {
	contentType := r.Header.Get("Content-Type")
	mediaType, _, err := mime.ParseMediaType(contentType)
	if err != nil || mediaType != "application/json" {
		return errUnsupportedMediaType
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxJSONBodyBytes)
	// Baca body terbatas ke memori (maks 1 MB) agar NUL byte — literal
	// maupun escape JSON — ditolak 400 sebelum nilai string-nya
	// mencapai PostgreSQL dan menjadi 500 (pentest #15, issue #60).
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		var maxBytesErr *http.MaxBytesError
		if errors.As(err, &maxBytesErr) {
			return errPayloadTooLarge
		}
		return errInvalidJSON
	}
	if bytes.Contains(raw, []byte{0}) ||
		bytes.Contains(bytes.ToLower(raw), []byte(`\u0000`)) {
		return errInvalidJSON
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(dst); err != nil {
		var maxBytesErr *http.MaxBytesError
		if errors.As(err, &maxBytesErr) {
			return errPayloadTooLarge
		}
		return &invalidJSONError{field: invalidJSONField(err)}
	}
	// Pastikan tidak ada nilai JSON kedua / sampah setelah body utama.
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return errInvalidJSON
	}
	return nil
}

// invalidJSONField mengambil nama field dari error decode yang aman
// ditampilkan: field tidak dikenal atau field dengan tipe JSON salah
// (mis. harga desimal/string untuk field integer).
func invalidJSONField(err error) string {
	var typeErr *json.UnmarshalTypeError
	if errors.As(err, &typeErr) {
		return typeErr.Field
	}
	const unknownPrefix = `json: unknown field "`
	message := err.Error()
	if strings.HasPrefix(message, unknownPrefix) && strings.HasSuffix(message, `"`) {
		return strings.TrimSuffix(strings.TrimPrefix(message, unknownPrefix), `"`)
	}
	return ""
}

// writeDecodeError memetakan error decode ke envelope standar API.
func writeDecodeError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, errUnsupportedMediaType):
		WriteError(w, http.StatusUnsupportedMediaType, "UNSUPPORTED_MEDIA_TYPE", "Content-Type harus application/json", nil)
	case errors.Is(err, errPayloadTooLarge):
		WriteError(w, http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE", "Body request terlalu besar", nil)
	default:
		var details map[string]any
		var invalidErr *invalidJSONError
		if errors.As(err, &invalidErr) && invalidErr.field != "" {
			details = map[string]any{invalidErr.field: "field tidak dikenal atau tipe tidak valid"}
		}
		WriteError(w, http.StatusBadRequest, "VALIDATION_ERROR", "Body request tidak valid", details)
	}
}
