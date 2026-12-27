package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestGoogleOAuthExchangeValidatesTokenInfo(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		if r.Form.Get("grant_type") != "authorization_code" || r.Form.Get("code") != "code-uji" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		fmt.Fprint(w, `{"id_token":"id-token-uji"}`)
	})
	mux.HandleFunc("/tokeninfo", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		if r.Method != http.MethodPost || r.Form.Get("id_token") != "id-token-uji" ||
			strings.Contains(r.URL.RawQuery, "id-token-uji") {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		fmt.Fprintf(w, `{"iss":"https://accounts.google.com","aud":"client-uji","sub":"sub-1",`+
			`"email":"Budi@Example.com","email_verified":"true","name":"Budi","exp":"%d"}`,
			time.Now().Add(time.Hour).Unix())
	})
	server := httptest.NewServer(mux)
	defer server.Close()

	client := NewGoogleOAuthClient("client-uji", "secret-uji")
	client.tokenURL = server.URL + "/token"
	client.tokenInfoURL = server.URL + "/tokeninfo"
	profile, err := client.Exchange(context.Background(), "code-uji", "https://app.example/callback")
	if err != nil {
		t.Fatal(err)
	}
	if profile.Sub != "sub-1" || profile.Email != "budi@example.com" || profile.Nama != "Budi" {
		t.Fatalf("profile = %+v", profile)
	}
	if NewGoogleOAuthClient("", "") != nil {
		t.Fatal("client tanpa kredensial harus nil")
	}
}

func TestGoogleOAuthRejectsWrongAudience(t *testing.T) {
	client := NewGoogleOAuthClient("client-uji", "secret-uji")
	err := client.validateTokenInfo(googleTokenInfo{
		Iss: "https://accounts.google.com", Aud: "client-lain", Sub: "sub-1",
		Email: "budi@example.com", EmailVerified: "true",
		Exp: fmt.Sprint(time.Now().Add(time.Hour).Unix()),
	})
	if err == nil {
		t.Fatal("aud salah diterima")
	}
}

func TestNormalizeGoogleName(t *testing.T) {
	if got := normalizeGoogleName("B", "budi.santoso@example.com"); got != "budi santoso" {
		t.Fatalf("nama 1 char: %q", got)
	}
	if got := normalizeGoogleName("", "x@example.com"); got != "Pelanggan" {
		t.Fatalf("nama kosong: %q", got)
	}
	long := strings.Repeat("a", 200)
	if got := normalizeGoogleName(long, "budi@example.com"); len([]rune(got)) != 120 {
		t.Fatalf("nama panjang: %d rune", len([]rune(got)))
	}
	edge := "a" + strings.Repeat(" ", 200) + strings.Repeat("b", 200)
	if got := normalizeGoogleName(edge, "budi@example.com"); utf8.RuneCountInString(got) < 2 || utf8.RuneCountInString(got) > 120 {
		t.Fatalf("edge spasi panjang: %q (%d rune)", got, utf8.RuneCountInString(got))
	}
	if got := normalizeGoogleName("  Budi  ", "budi@example.com"); got != "Budi" {
		t.Fatalf("trim: %q", got)
	}
}

type failingTransport struct{}

func (failingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return nil, &url.Error{Op: "Post", URL: req.URL.String(), Err: errors.New("connection refused")}
}

func TestGoogleOAuthErrorDoesNotLeakToken(t *testing.T) {
	client := NewGoogleOAuthClient("client-uji", "secret-uji")
	client.httpClient = &http.Client{Transport: failingTransport{}}
	client.tokenURL = "https://oauth2.googleapis.com/token"
	_, err := client.Exchange(context.Background(), "code-rahasia", "https://app.example/callback")
	if err == nil {
		t.Fatal("harus error")
	}
	if strings.Contains(err.Error(), "oauth2.googleapis.com") || strings.Contains(err.Error(), "code-rahasia") {
		t.Fatalf("error membocorkan URL/token: %v", err)
	}
	_ = io.EOF
}
