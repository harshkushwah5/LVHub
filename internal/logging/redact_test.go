package logging

import (
	"bytes"
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSecretRedactor(t *testing.T) {
	r := NewSecretRedactor()

	msg := "connecting with api_key=sk-proj-abc123456789 and Bearer eyJhbGciOiJIUzI1NiJ9.payload.sig"
	redacted := r.Redact(msg)
	assert.NotContains(t, redacted, "sk-proj-abc123456789")
	assert.NotContains(t, redacted, "eyJhbGciOiJIUzI1NiJ9")
	assert.Contains(t, redacted, RedactedPlaceholder)

	dbMsg := "dialing postgres://lvhub_app:SuperSecretPass123@db.internal:5432/lvhub?sslmode=require"
	dbRedacted := r.Redact(dbMsg)
	assert.NotContains(t, dbRedacted, "SuperSecretPass123")
	assert.Contains(t, dbRedacted, "postgres://lvhub_app:***REDACTED***@")

	var buf bytes.Buffer
	logger := zerolog.New(NewRedactingWriter(&buf, r)).Hook(r)
	logger.Info().Str("token", "my_secret_token_987654").Msg("auth check with password=MyPassword99")
	out := buf.String()
	require.NotEmpty(t, out)
	assert.NotContains(t, out, "my_secret_token_987654")
	assert.NotContains(t, out, "MyPassword99")
	assert.Contains(t, out, RedactedPlaceholder)
}
