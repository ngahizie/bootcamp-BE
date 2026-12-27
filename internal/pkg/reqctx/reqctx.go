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

// Identity adalah identitas admin terverifikasi yang disimpan middleware Auth ke context.
type Identity struct {
	UserID     string
	BusinessID string
}

const identityKey contextKey = "auth_identity"

// WithIdentity menyimpan identitas admin terverifikasi ke context request.
func WithIdentity(ctx context.Context, identity Identity) context.Context {
	return context.WithValue(ctx, identityKey, identity)
}

// IdentityFromContext mengambil identitas admin dari context; ok=false bila belum terautentikasi.
func IdentityFromContext(ctx context.Context) (Identity, bool) {
	identity, ok := ctx.Value(identityKey).(Identity)
	return identity, ok && identity.UserID != "" && identity.BusinessID != ""
}

// CustomerIdentity adalah identitas pelanggan terverifikasi dari cookie customer_session.
type CustomerIdentity struct {
	CustomerID string
}

const customerIdentityKey contextKey = "customer_identity"

// WithCustomerIdentity menyimpan identitas pelanggan terverifikasi ke context.
func WithCustomerIdentity(ctx context.Context, identity CustomerIdentity) context.Context {
	return context.WithValue(ctx, customerIdentityKey, identity)
}

// CustomerIdentityFromContext mengambil identitas pelanggan; ok=false bila belum login.
func CustomerIdentityFromContext(ctx context.Context) (CustomerIdentity, bool) {
	identity, ok := ctx.Value(customerIdentityKey).(CustomerIdentity)
	return identity, ok && identity.CustomerID != ""
}
