package handler

import (
	"net/http"

	"github.com/ngahizie/bootcamp-be/internal/pkg/apiresponse"
)

// WriteSuccess menulis response sukses dengan envelope standar API.
// Semua handler wajib memakai fungsi ini agar format response konsisten.
func WriteSuccess(w http.ResponseWriter, status int, data, meta any) {
	apiresponse.WriteSuccess(w, status, data, meta)
}

// WriteError menulis response error dengan envelope standar API.
// Pesan error tidak boleh memuat detail internal (SQL, stack, path file, DSN).
func WriteError(w http.ResponseWriter, status int, code, message string, details map[string]any) {
	apiresponse.WriteError(w, status, code, message, details)
}
