package handler

import (
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
)

const maxJSONBodyBytes = 1 << 20

var (
	errUnsupportedMediaType = errors.New("unsupported media type")
	errPayloadTooLarge      = errors.New("payload too large")
	errInvalidJSON          = errors.New("invalid json")
)

// decodeJSON membaca body JSON secara ketat: Content-Type application/json,
// maks 1 MB, field tidak dikenal ditolak, dan hanya satu nilai JSON.
func decodeJSON(w http.ResponseWriter, r *http.Request, dst any) error {
	contentType := r.Header.Get("Content-Type")
	mediaType, _, err := mime.ParseMediaType(contentType)
	if err != nil || mediaType != "application/json" {
		return errUnsupportedMediaType
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxJSONBodyBytes)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(dst); err != nil {
		var maxBytesErr *http.MaxBytesError
		if errors.As(err, &maxBytesErr) {
			return errPayloadTooLarge
		}
		return errInvalidJSON
	}
	// Pastikan tidak ada nilai JSON kedua / sampah setelah body utama.
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return errInvalidJSON
	}
	return nil
}

// writeDecodeError memetakan error decode ke envelope standar API.
func writeDecodeError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, errUnsupportedMediaType):
		WriteError(w, http.StatusUnsupportedMediaType, "UNSUPPORTED_MEDIA_TYPE", "Content-Type harus application/json", nil)
	case errors.Is(err, errPayloadTooLarge):
		WriteError(w, http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE", "Body request terlalu besar", nil)
	default:
		WriteError(w, http.StatusBadRequest, "VALIDATION_ERROR", "Body request tidak valid", nil)
	}
}
