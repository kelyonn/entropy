package middleware

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	pkgAuth "github.com/entropy/pkg/auth"
	"github.com/golang-jwt/jwt/v5"
)

func TestOIDCValidatorVerifiesSignatureIssuerAndClientAudience(t *testing.T) {
	privateKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	kid := "test-key"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"keys": []map[string]string{{
				"kid": kid,
				"kty": "RSA",
				"n":   base64.RawURLEncoding.EncodeToString(privateKey.N.Bytes()),
				"e":   base64.RawURLEncoding.EncodeToString(big.NewInt(int64(privateKey.E)).Bytes()),
			}},
		})
	}))
	defer server.Close()

	validator := pkgAuth.NewOIDCValidator(server.URL, server.URL, "web-client")

	claims := struct {
		jwt.RegisteredClaims
		PreferredUsername string `json:"preferred_username,omitempty"`
	}{
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer:    server.URL,
			Subject:   "user-123",
			Audience:  jwt.ClaimStrings{"web-client"},
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour)),
		},
	}

	token := jwt.NewWithClaims(jwt.SigningMethodRS256, claims)
	token.Header["kid"] = kid
	raw, err := token.SignedString(privateKey)
	if err != nil {
		t.Fatal(err)
	}

	subject, err := validator.Verify(context.Background(), raw)
	if err != nil {
		t.Fatalf("verify valid token: %v", err)
	}
	if subject != "user-123" {
		t.Fatalf("unexpected subject %q", subject)
	}
}

func signedTestToken(t *testing.T, key *rsa.PrivateKey, kid string, claims jwt.Claims) string {
	t.Helper()
	token := jwt.NewWithClaims(jwt.SigningMethodRS256, claims)
	token.Header["kid"] = kid
	raw, err := token.SignedString(key)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func jwksServer(t *testing.T, key *rsa.PrivateKey, kid string) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"keys": []map[string]string{{
				"kid": kid,
				"kty": "RSA",
				"n":   base64.RawURLEncoding.EncodeToString(key.N.Bytes()),
				"e":   base64.RawURLEncoding.EncodeToString(big.NewInt(int64(key.E)).Bytes()),
			}},
		})
	}))
}

// Keycloak access tokens use "account" as the audience and name the client in azp.
func TestOIDCValidatorAcceptsKeycloakAuthorizedParty(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	server := jwksServer(t, key, "k1")
	defer server.Close()

	type kcClaims struct {
		jwt.RegisteredClaims
		Azp               string `json:"azp"`
		PreferredUsername string `json:"preferred_username"`
	}
	base := jwt.RegisteredClaims{
		Issuer:    server.URL,
		Subject:   "abc",
		Audience:  jwt.ClaimStrings{"account"},
		ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour)),
	}
	validator := pkgAuth.NewOIDCValidator(server.URL, server.URL, "entropy-app")

	ok := signedTestToken(t, key, "k1", kcClaims{RegisteredClaims: base, Azp: "entropy-app", PreferredUsername: "user@example.com"})
	user, err := validator.Verify(context.Background(), ok)
	if err != nil {
		t.Fatalf("azp token rejected: %v", err)
	}
	if user != "user@example.com" {
		t.Fatalf("unexpected user %q", user)
	}

	other := signedTestToken(t, key, "k1", kcClaims{RegisteredClaims: base, Azp: "another-client"})
	if _, err := validator.Verify(context.Background(), other); err == nil {
		t.Fatal("token for another client was accepted")
	}
}

// A guest request must not be able to pick its own user ID.
func TestAuthMiddlewareDropsSpoofedUserID(t *testing.T) {
	var seen string
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = r.Header.Get("X-User-Id")
		w.WriteHeader(http.StatusOK)
	})

	for _, issuer := range []string{"", "http://issuer.invalid/realms/entropy"} {
		t.Setenv("OIDC_ISSUER_URL", issuer)
		t.Setenv("OIDC_JWKS_URL", "")
		t.Setenv("OIDC_CLIENT_ID", "")
		handler := AuthMiddleware(next)

		seen = "unset"
		req := httptest.NewRequest(http.MethodGet, "/api/session/new", nil)
		req.Header.Set("X-Guest", "1")
		req.Header.Set("X-User-Id", "victim@example.com")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("issuer %q: guest request status %d", issuer, rec.Code)
		}
		if seen != "" {
			t.Fatalf("issuer %q: spoofed user id reached handler: %q", issuer, seen)
		}
	}
}
