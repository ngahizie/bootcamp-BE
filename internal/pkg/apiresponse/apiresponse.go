package apiresponse

import (
	"encoding/json"
	"net/http"
)

const contentTypeJSON = "application/json; charset=utf-8"

// SuccessEnvelope adalah format response sukses standar API.
type SuccessEnvelope struct {
	Success bool `json:"success"`
	Data    any  `json:"data"`
	Meta    any  `json:"meta,omitempty"`
}

// ErrorBody menjelaskan detail error yang aman dikirim ke client.
type ErrorBody struct {
	Code    string         `json:"code"`
	Message string         `json:"message"`
	Details map[string]any `json:"details,omitempty"`
}

// ErrorEnvelope adalah format response error standar API.
type ErrorEnvelope struct {
	Success bool      `json:"success"`
	Error   ErrorBody `json:"error"`
}

// WriteJSON menulis payload JSON dengan status code tertentu.
// Jika encoding gagal setelah header terkirim, error diabaikan karena response tidak dapat diubah lagi.
func WriteJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", contentTypeJSON)
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

// WriteSuccess menulis response sukses dengan envelope standar.
func WriteSuccess(w http.ResponseWriter, status int, data, meta any) {
	WriteJSON(w, status, SuccessEnvelope{Success: true, Data: data, Meta: meta})
}

// WriteError menulis response error dengan envelope standar.
func WriteError(w http.ResponseWriter, status int, code, message string, details map[string]any) {
	WriteJSON(w, status, ErrorEnvelope{
		Success: false,
		Error: ErrorBody{
			Code:    code,
			Message: message,
			Details: details,
		},
	})
}
