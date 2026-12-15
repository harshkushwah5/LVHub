package api

import (
	"fmt"

	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/middleware/cors"

	"github.com/harshkushwah5/LVHub/internal/storage"
)

// NewServer creates and configures the Fiber HTTP server on :8080.
func NewServer(store *storage.Store, customHandlers ...*Handlers) *fiber.App {
	app := fiber.New(fiber.Config{DisableStartupMessage: true})
	app.Use(cors.New())

	h := NewHandlers(store)
	if len(customHandlers) > 0 && customHandlers[0] != nil {
		h = customHandlers[0]
	}

	api := app.Group("/api")
	api.Get("/health", h.GetHealth)
	api.Get("/reports", h.GetReports)
	api.Get("/signals", h.GetSignals)
	api.Get("/options/:symbol", h.GetOptionsBySymbol)
	api.Get("/pnl/daily", h.GetDailyPnL)

	return app
}

// Listen starts the Fiber server on the given port (default 8080).
func Listen(app *fiber.App, port int) error {
	if port <= 0 {
		port = 8080
	}
	return app.Listen(fmt.Sprintf(":%d", port))
}
