package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// GoogleProfile adalah identitas terverifikasi dari Google.
type GoogleProfile struct {
	Sub   string
	Email string
	Nama  string
}

// GoogleExchanger menukar authorization code menjadi profil terverifikasi.
type GoogleExchanger interface {
	Exchange(ctx context.Context, code, redirectURI string) (GoogleProfile, error)
}

// ErrGoogleAuthFailed: code tidak valid/kedaluwarsa atau id_token ditolak.
// Handler memetakannya 401 generik; detail Google tidak diteruskan ke client.
var ErrGoogleAuthFailed = errors.New("google authentication failed")

const (
	googleTokenURL     = "https://oauth2.googleapis.com/token"
	googleTokenInfoURL = "https://oauth2.googleapis.com/tokeninfo"
)

// GoogleOAuthClient menukar code di endpoint token Google lalu memvalidasi
// id_token lewat endpoint tokeninfo Google (iss/aud/exp/email_verified).
// Dipilih agar tidak menambah dependency JWKS; tokeninfo adalah endpoint
// resmi Google untuk validasi id_token. Trade-off: satu panggilan HTTP
// ekstra dan ketergantungan pada ketersediaan endpoint tersebut.
type GoogleOAuthClient struct {
	clientID     string
	clientSecret string
	httpClient   *http.Client
	tokenURL     string
	tokenInfoURL string
	now          func() time.Time
}

// NewGoogleOAuthClient membuat client; nil bila kredensial kosong.
func NewGoogleOAuthClient(clientID, clientSecret string) *GoogleOAuthClient {
	if strings.TrimSpace(clientID) == "" || strings.TrimSpace(clientSecret) == "" {
		return nil
	}
	return &GoogleOAuthClient{
		clientID: clientID, clientSecret: clientSecret,
		httpClient:   &http.Client{Timeout: 10 * time.Second},
		tokenURL:     googleTokenURL,
		tokenInfoURL: googleTokenInfoURL,
		now:          time.Now,
	}
}

type googleTokenResponse struct {
	IDToken string `json:"id_token"`
}

type googleTokenInfo struct {
	Iss           string `json:"iss"`
	Aud           string `json:"aud"`
	Sub           string `json:"sub"`
	Email         string `json:"email"`
	EmailVerified string `json:"email_verified"`
	Name          string `json:"name"`
	Exp           string `json:"exp"`
}

// Exchange menukar code + memvalidasi id_token. redirectURI harus sama
// persis dengan yang dipakai FE saat meminta code (divalidasi Google).
func (c *GoogleOAuthClient) Exchange(ctx context.Context, code, redirectURI string) (GoogleProfile, error) {
	form := url.Values{
		"code":          {code},
		"client_id":     {c.clientID},
		"client_secret": {c.clientSecret},
		"redirect_uri":  {redirectURI},
		"grant_type":    {"authorization_code"},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return GoogleProfile{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	var tokenResp googleTokenResponse
	if err := c.doJSON(req, &tokenResp); err != nil {
		return GoogleProfile{}, err
	}
	if tokenResp.IDToken == "" {
		return GoogleProfile{}, ErrGoogleAuthFailed
	}

	// id_token dikirim di body POST, bukan query string: URL beserta
	// token tidak boleh muncul di log/error (security.md §7).
	infoForm := url.Values{"id_token": {tokenResp.IDToken}}
	infoReq, err := http.NewRequestWithContext(ctx, http.MethodPost, c.tokenInfoURL,
		strings.NewReader(infoForm.Encode()))
	if err != nil {
		return GoogleProfile{}, err
	}
	infoReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	var info googleTokenInfo
	if err := c.doJSON(infoReq, &info); err != nil {
		return GoogleProfile{}, err
	}
	if err := c.validateTokenInfo(info); err != nil {
		return GoogleProfile{}, err
	}
	return GoogleProfile{
		Sub:   info.Sub,
		Email: strings.ToLower(info.Email),
		Nama:  normalizeGoogleName(info.Name, info.Email),
	}, nil
}

func (c *GoogleOAuthClient) validateTokenInfo(info googleTokenInfo) error {
	if info.Iss != "https://accounts.google.com" && info.Iss != "accounts.google.com" {
		return ErrGoogleAuthFailed
	}
	if info.Aud != c.clientID || info.Sub == "" {
		return ErrGoogleAuthFailed
	}
	if info.EmailVerified != "true" {
		return ErrGoogleAuthFailed
	}
	if _, ok := normalizeEmail(info.Email); !ok {
		return ErrGoogleAuthFailed
	}
	exp, err := strconv.ParseInt(info.Exp, 10, 64)
	if err != nil || c.now().Unix() >= exp {
		return ErrGoogleAuthFailed
	}
	return nil
}

func (c *GoogleOAuthClient) doJSON(req *http.Request, dst any) error {
	resp, err := c.httpClient.Do(req)
	if err != nil {
		// *url.Error membawa URL lengkap; jangan bungkus apa adanya agar
		// kredensial tidak ikut tercatat di log pemanggil.
		// http.Client membungkus lagi error transport sebagai *url.Error
		// berlapis; kupas sampai error terdalam tanpa URL.
		inner := err
		var urlErr *url.Error
		for errors.As(inner, &urlErr) {
			inner = urlErr.Err
		}
		if inner != err {
			return fmt.Errorf("google oauth request: %w", inner)
		}
		return errors.New("google oauth request failed")
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return fmt.Errorf("read google oauth response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		// 4xx dari Google = code/token tidak valid; 5xx = gangguan upstream.
		if resp.StatusCode >= 400 && resp.StatusCode < 500 {
			return ErrGoogleAuthFailed
		}
		return fmt.Errorf("google oauth upstream status %d", resp.StatusCode)
	}
	if err := json.Unmarshal(body, dst); err != nil {
		return fmt.Errorf("decode google oauth response: %w", err)
	}
	return nil
}

// normalizeGoogleName memastikan nama dari Google selalu lolos constraint
// nama 2-120 karakter: trim, potong 120 rune, dan nama terlalu pendek
// diganti turunan bagian lokal email atau "Pelanggan". Tanpa ini pengguna
// bernama 1 karakter / >120 karakter gagal login Google permanen (500).
func normalizeGoogleName(name, email string) string {
	// Runtuhkan whitespace berurutan dulu agar pemotongan 120 rune tidak
	// menyisakan nama 1 karakter (mis. "a" + spasi panjang + teks panjang).
	nama := strings.Join(strings.Fields(name), " ")
	if utf8.RuneCountInString(nama) < 2 {
		local := strings.Split(email, "@")[0]
		local = strings.NewReplacer(".", " ", "_", " ", "-", " ", "+", " ").Replace(local)
		nama = strings.TrimSpace(local)
	}
	if utf8.RuneCountInString(nama) < 2 {
		nama = "Pelanggan"
	}
	if utf8.RuneCountInString(nama) > 120 {
		nama = strings.TrimSpace(string([]rune(nama)[:120]))
	}
	if utf8.RuneCountInString(nama) < 2 {
		nama = "Pelanggan"
	}
	return nama
}
