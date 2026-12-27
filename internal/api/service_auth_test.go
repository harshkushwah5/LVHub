package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestServiceRoutesFailClosedAndHealthFlag(t *testing.T) {
	routes := []string{"/api/signals/incoming", "/api/lvtrade/callback"}

	// 1. No service API key configured -> 503 on both routes, health reports false
	hEmpty := NewHandlers(nil)
	appEmpty := NewServer(nil, hEmpty)
	for _, path := range routes {
		req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader([]byte(`{}`)))
		req.Header.Set("Content-Type", "application/json")
		resp, err := appEmpty.Test(req)
		require.NoError(t, err, path)
		assert.Equal(t, http.StatusServiceUnavailable, resp.StatusCode, path)
		_ = resp.Body.Close()
	}

	reqHealthEmpty := httptest.NewRequest(http.MethodGet, "/api/health", nil)
	respHealthEmpty, err := appEmpty.Test(reqHealthEmpty)
	require.NoError(t, err)
	defer respHealthEmpty.Body.Close()
	var bodyEmpty map[string]any
	require.NoError(t, json.NewDecoder(respHealthEmpty.Body).Decode(&bodyEmpty))
	assert.Equal(t, false, bodyEmpty["service_api_key_set"])

	// 2. Service API key configured -> missing/wrong key returns 401; right key passes middleware
	const secret = "super-secret-test-key-xyz"
	hSet := NewHandlers(nil)
	hSet.AttachSecurity(secret, nil, nil, nil)
	appSet := NewServer(nil, hSet)

	for _, path := range routes {
		reqMissing := httptest.NewRequest(http.MethodPost, path, bytes.NewReader([]byte(`{}`)))
		reqMissing.Header.Set("Content-Type", "application/json")
		respMissing, err := appSet.Test(reqMissing)
		require.NoError(t, err, path)
		assert.Equal(t, http.StatusUnauthorized, respMissing.StatusCode, path+" missing")
		_ = respMissing.Body.Close()

		reqWrong := httptest.NewRequest(http.MethodPost, path, bytes.NewReader([]byte(`{}`)))
		reqWrong.Header.Set("Content-Type", "application/json")
		reqWrong.Header.Set("X-API-Key", "wrong-key")
		respWrong, err := appSet.Test(reqWrong)
		require.NoError(t, err, path)
		assert.Equal(t, http.StatusUnauthorized, respWrong.StatusCode, path+" wrong")
		_ = respWrong.Body.Close()

		reqRight := httptest.NewRequest(http.MethodPost, path, bytes.NewReader([]byte(`{}`)))
		reqRight.Header.Set("Content-Type", "application/json")
		reqRight.Header.Set("X-API-Key", secret)
		respRight, err := appSet.Test(reqRight)
		require.NoError(t, err, path)
		assert.NotEqual(t, http.StatusUnauthorized, respRight.StatusCode, path+" right")
		assert.NotEqual(t, http.StatusServiceUnavailable, respRight.StatusCode, path+" right")
		_ = respRight.Body.Close()
	}

	reqHealthSet := httptest.NewRequest(http.MethodGet, "/api/health", nil)
	respHealthSet, err := appSet.Test(reqHealthSet)
	require.NoError(t, err)
	defer respHealthSet.Body.Close()
	raw := new(bytes.Buffer)
	_, err = raw.ReadFrom(respHealthSet.Body)
	require.NoError(t, err)
	assert.False(t, strings.Contains(raw.String(), secret), "health must never expose API key value")
	var bodySet map[string]any
	require.NoError(t, json.Unmarshal(raw.Bytes(), &bodySet))
	assert.Equal(t, true, bodySet["service_api_key_set"])
}

func TestHealthIncludesServiceKeyFlagWithCustomCallback(t *testing.T) {
	h := NewHandlers(nil)
	h.AttachSecurity("abc", nil, nil, nil)
	h.AttachHealth(func(dbOK bool) map[string]any {
		return map[string]any{"status": "healthy", "postgres_ok": dbOK}
	})
	app := NewServer(nil, h)

	req := httptest.NewRequest(http.MethodGet, "/api/health", nil)
	resp, err := app.Test(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	var body map[string]any
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&body))
	assert.Equal(t, true, body["service_api_key_set"])
}
