// Package redact menyediakan redaksi nilai sensitif untuk log, misalnya
// kode booking (capability token tiket publik) pada path request, agar token
// tidak pernah tercatat mentah di access log maupun log panic.
package redact

import "strings"

// RedactedValue menggantikan segmen path yang disembunyikan.
const RedactedValue = "[REDACTED]"

// Path mengembalikan path request yang aman di-log: segmen kode booking pada
// rute tiket publik (/api/v1/bookings/{kode}) dan segmen apa pun yang
// berbentuk kode booking (INV-XXXXXX) diganti "[REDACTED]". Query string
// tidak pernah ikut karena pemanggil hanya mengirim r.URL.Path.
func Path(path string) string {
	segments := strings.Split(path, "/")
	for i, segment := range segments {
		if segment == "" {
			continue
		}
		if looksLikeBookingCode(segment) || isPublicTicketPathSegment(segments, i) {
			segments[i] = RedactedValue
		}
	}
	return strings.Join(segments, "/")
}

// looksLikeBookingCode melaporkan apakah segmen berbentuk kode booking
// (prefix INV- + 6 karakter), tanpa membedakan huruf besar/kecil.
func looksLikeBookingCode(segment string) bool {
	return len(segment) == 10 && strings.EqualFold(segment[:4], "INV-")
}

// isPublicTicketPathSegment melaporkan apakah segmen pada index adalah
// parameter {kode_booking} pada rute /api/v1/bookings/{kode_booking}.
func isPublicTicketPathSegment(segments []string, index int) bool {
	if index < 4 {
		return false
	}
	return segments[index-4] == "" && segments[index-3] == "api" &&
		segments[index-2] == "v1" && segments[index-1] == "bookings"
}
