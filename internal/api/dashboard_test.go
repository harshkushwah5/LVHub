package api

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDashboardStaticAndRedirect(t *testing.T) {
	h := NewHandlers(nil)
	app := NewServer(nil, h)

	// GET / -> 302 redirect to /ui/
	reqRoot := httptest.NewRequest(http.MethodGet, "/", nil)
	respRoot, err := app.Test(reqRoot)
	require.NoError(t, err)
	assert.Equal(t, http.StatusFound, respRoot.StatusCode)
	assert.Equal(t, "/ui/", respRoot.Header.Get("Location"))
	_ = respRoot.Body.Close()

	// GET /ui/ -> 200 text/html
	reqHTML := httptest.NewRequest(http.MethodGet, "/ui/", nil)
	respHTML, err := app.Test(reqHTML)
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, respHTML.StatusCode)
	assert.Contains(t, respHTML.Header.Get("Content-Type"), "text/html")
	_ = respHTML.Body.Close()

	// GET /ui/style.css -> 200 text/css
	reqCSS := httptest.NewRequest(http.MethodGet, "/ui/style.css", nil)
	respCSS, err := app.Test(reqCSS)
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, respCSS.StatusCode)
	assert.Contains(t, respCSS.Header.Get("Content-Type"), "text/css")
	_ = respCSS.Body.Close()

	// GET /ui/app.js -> 200 javascript
	reqJS := httptest.NewRequest(http.MethodGet, "/ui/app.js", nil)
	respJS, err := app.Test(reqJS)
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, respJS.StatusCode)
	assert.Contains(t, respJS.Header.Get("Content-Type"), "javascript")
	_ = respJS.Body.Close()

	// GET /api/realtime/quotes -> 200 JSON
	reqQuotes := httptest.NewRequest(http.MethodGet, "/api/realtime/quotes", nil)
	respQuotes, err := app.Test(reqQuotes)
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, respQuotes.StatusCode)
	_ = respQuotes.Body.Close()
}
