package reqctx

import "context"

type contextKey string

const requestIDKey contextKey = "request_id"

// WithRequestID menyimpan request ID ke context agar bisa dipakai logger, handler, dan error response.
func WithRequestID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, requestIDKey, id)
}

// RequestID mengambil request ID dari context; mengembalikan string kosong jika tidak ada.
func RequestID(ctx context.Context) string {
	id, _ := ctx.Value(requestIDKey).(string)
	return id
}
