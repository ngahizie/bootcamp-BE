package service

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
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
