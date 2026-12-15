package api

import (
	"bytes"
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

	"github.com/golang-jwt/jwt/v5"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/harshkushwah5/LVHub/internal/audit"
)

func startTestJWKSServer(t *testing.T, kid string, pub *rsa.PublicKey) *httptest.Server {
	t.Helper()
	nB64 := base64.RawURLEncoding.EncodeToString(pub.N.Bytes())
	eB64 := base64.RawURLEncoding.EncodeToString(big.NewInt(int64(pub.E)).Bytes())
	jwks := map[string]any{
		"keys": []map[string]any{
			{
				"kty": "RSA",
				"kid": kid,
				"use": "sig",
				"alg": "RS256",
				"n":   nB64,
				"e":   eB64,
			},
		},
	}
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(jwks)
	}))
}

func signTestJWT(t *testing.T, priv *rsa.PrivateKey, kid, aud, email string) string {
	t.Helper()
	tok := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.MapClaims{
		"aud":   aud,
		"email": email,
		"exp":   time.Now().Add(1 * time.Hour).Unix(),
		"iat":   time.Now().Add(-1 * time.Minute).Unix(),
	})
	tok.Header["kid"] = kid
	signed, err := tok.SignedString(priv)
	require.NoError(t, err)
	return signed
}

func TestCFAccessAndServiceAuth(t *testing.T) {
	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	wrongPriv, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)

	jwksSrv := startTestJWKSServer(t, "test-kid-1", &priv.PublicKey)
	defer jwksSrv.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	const expectedAud = "cf-access-aud-123456"
	const serviceKey = "service-key-32-chars-minimum-123456"

	cfAccess, err := NewCFAccessFromJWKSURL(ctx, jwksSrv.URL, expectedAud)
	require.NoError(t, err)

	al := audit.NewLogger(nil, zerolog.Nop())
	h := NewHandlers(nil)
	h.AttachSecurity(serviceKey, map[string]bool{"admin@example.com": true}, cfAccess, al)
	app := NewServer(nil, h)

	// 1. Unauthenticated /api/health and /metrics -> 200
	for _, path := range []string{"/api/health", "/metrics"} {
		resp, err := app.Test(httptest.NewRequest(http.MethodGet, path, nil))
		require.NoError(t, err)
		assert.Equal(t, http.StatusOK, resp.StatusCode, path)
		_ = resp.Body.Close()
	}

	// 2. Service-to-service /api/signals/incoming with API key
	payload := []byte(`{"symbol":"NIFTY","direction":"CE","strategy":"orb","confidence":0.8}`)
	reqSvcBad := httptest.NewRequest(http.MethodPost, "/api/signals/incoming", bytes.NewReader(payload))
	reqSvcBad.Header.Set("Content-Type", "application/json")
	respSvcBad, err := app.Test(reqSvcBad)
	require.NoError(t, err)
	assert.Equal(t, http.StatusUnauthorized, respSvcBad.StatusCode)
	_ = respSvcBad.Body.Close()

	reqSvcOK := httptest.NewRequest(http.MethodPost, "/api/signals/incoming", bytes.NewReader(payload))
	reqSvcOK.Header.Set("Content-Type", "application/json")
	reqSvcOK.Header.Set("X-API-Key", serviceKey)
	respSvcOK, err := app.Test(reqSvcOK)
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, respSvcOK.StatusCode)
	_ = respSvcOK.Body.Close()

	// 3. Missing Cf-Access-Jwt-Assertion -> 401
	respMissing, err := app.Test(httptest.NewRequest(http.MethodGet, "/api/reports", nil))
	require.NoError(t, err)
	assert.Equal(t, http.StatusUnauthorized, respMissing.StatusCode)
	_ = respMissing.Body.Close()

	// 4. Invalid JWT (signed by wrong key) -> 401
	badSigJWT := signTestJWT(t, wrongPriv, "test-kid-1", expectedAud, "user@example.com")
	reqBadSig := httptest.NewRequest(http.MethodGet, "/api/reports", nil)
	reqBadSig.Header.Set("Cf-Access-Jwt-Assertion", badSigJWT)
	respBadSig, err := app.Test(reqBadSig)
	require.NoError(t, err)
	assert.Equal(t, http.StatusUnauthorized, respBadSig.StatusCode)
	_ = respBadSig.Body.Close()

	// 5. Valid JWT with wrong audience -> 401
	wrongAudJWT := signTestJWT(t, priv, "test-kid-1", "wrong-aud", "user@example.com")
	reqWrongAud := httptest.NewRequest(http.MethodGet, "/api/reports", nil)
	reqWrongAud.Header.Set("Cf-Access-Jwt-Assertion", wrongAudJWT)
	respWrongAud, err := app.Test(reqWrongAud)
	require.NoError(t, err)
	assert.Equal(t, http.StatusUnauthorized, respWrongAud.StatusCode)
	_ = respWrongAud.Body.Close()

	// 6. Valid JWT with right audience -> 200
	userJWT := signTestJWT(t, priv, "test-kid-1", expectedAud, "user@example.com")
	reqUser := httptest.NewRequest(http.MethodGet, "/api/reports", nil)
	reqUser.Header.Set("Cf-Access-Jwt-Assertion", userJWT)
	respUser, err := app.Test(reqUser)
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, respUser.StatusCode)
	_ = respUser.Body.Close()

	// 7. Admin endpoint with non-admin email -> 403
	reqNonAdmin := httptest.NewRequest(http.MethodGet, "/api/audit", nil)
	reqNonAdmin.Header.Set("Cf-Access-Jwt-Assertion", userJWT)
	respNonAdmin, err := app.Test(reqNonAdmin)
	require.NoError(t, err)
	assert.Equal(t, http.StatusForbidden, respNonAdmin.StatusCode)
	_ = respNonAdmin.Body.Close()

	// 8. Admin endpoint with admin email -> 200
	adminJWT := signTestJWT(t, priv, "test-kid-1", expectedAud, "admin@example.com")
	reqAdmin := httptest.NewRequest(http.MethodGet, "/api/audit", nil)
	reqAdmin.Header.Set("Cf-Access-Jwt-Assertion", adminJWT)
	respAdmin, err := app.Test(reqAdmin)
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, respAdmin.StatusCode)
	_ = respAdmin.Body.Close()
}
