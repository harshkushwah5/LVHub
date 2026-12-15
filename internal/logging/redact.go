package logging

import (
	"io"
	"regexp"

	"github.com/rs/zerolog"
)

const RedactedPlaceholder = "***REDACTED***"

// SecretRedactor scrubs secrets from log lines and implements zerolog.Hook.
type SecretRedactor struct {
	patterns []*regexp.Regexp
}

// NewSecretRedactor constructs a SecretRedactor with patterns for API keys, tokens, passwords, MPIN, TOTP, Bearer tokens, and DB URLs.
func NewSecretRedactor() *SecretRedactor {
	return &SecretRedactor{
		patterns: []*regexp.Regexp{
			regexp.MustCompile(`(?i)(api[_-]?key|token|secret|password|mpin|totp)["':=\s]+[A-Za-z0-9+/=_\-]{6,}`),
			regexp.MustCompile(`Bearer\s+[A-Za-z0-9\-._~+/]+=*`),
			regexp.MustCompile(`postgres(?:ql)?://([^:]+):([^@]+)@`),
		},
	}
}

// Redact replaces any detected secret in s with ***REDACTED***.
func (r *SecretRedactor) Redact(s string) string {
	if r == nil || s == "" {
		return s
	}
	out := r.patterns[0].ReplaceAllString(s, "${1}=***REDACTED***")
	out = r.patterns[1].ReplaceAllString(out, "Bearer ***REDACTED***")
	out = r.patterns[2].ReplaceAllString(out, "postgres://${1}:***REDACTED***@")
	return out
}

// Run implements zerolog.Hook.
func (r *SecretRedactor) Run(e *zerolog.Event, level zerolog.Level, message string) {
	if r == nil {
		return
	}
	redacted := r.Redact(message)
	if redacted != message {
		e.Str("redacted_msg", redacted)
	}
}

// RedactingWriter wraps an io.Writer and scrubs secrets from every written log line.
type RedactingWriter struct {
	out      io.Writer
	redactor *SecretRedactor
}

// NewRedactingWriter creates a RedactingWriter around out.
func NewRedactingWriter(out io.Writer, redactor *SecretRedactor) io.Writer {
	if redactor == nil {
		redactor = NewSecretRedactor()
	}
	return &RedactingWriter{out: out, redactor: redactor}
}

// Write redacts p before forwarding to the underlying writer.
func (w *RedactingWriter) Write(p []byte) (int, error) {
	redacted := w.redactor.Redact(string(p))
	_, err := w.out.Write([]byte(redacted))
	if err != nil {
		return 0, err
	}
	return len(p), nil
}
