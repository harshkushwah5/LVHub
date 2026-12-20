package api

import (
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/middleware/cors"
	"github.com/rs/zerolog"

	"github.com/harshkushwah5/LVHub/internal/monitoring"
	"github.com/harshkushwah5/LVHub/internal/storage"
)

// NewServer creates and configures the Fiber HTTP server on :8080 with Prometheus /metrics.
func NewServer(store *storage.Store, customHandlers ...*Handlers) *fiber.App {
	app := fiber.New(fiber.Config{DisableStartupMessage: true})
	app.Use(cors.New())
	app.Use(func(c *fiber.Ctx) error {
		start := time.Now()
		err := c.Next()
		monitoring.APIRequestDuration.WithLabelValues(strings.Clone(c.Path())).Observe(time.Since(start).Seconds())
		return err
	})

	h := NewHandlers(store)
	if len(customHandlers) > 0 && customHandlers[0] != nil {
		h = customHandlers[0]
	}

	app.Get("/metrics", monitoring.FiberMetricsHandler)
	app.Get("/api/health", h.GetHealth)

	// Service-to-service endpoint (LVTrade bridge posting back) — authenticated via service API key
	serviceMW := func(c *fiber.Ctx) error { return c.Next() }
	if h.serviceAPIKey != "" {
		serviceMW = APIKeyMiddleware(h.serviceAPIKey, h.audit)
	}
	app.Post("/api/signals/incoming", serviceMW, h.PostIncomingSignal)
	if h.lvCallback != nil {
		app.Post("/api/lvtrade/callback", serviceMW, h.lvCallback.HandleCallback)
	} else {
		cb := NewLVTradeCallbackHandler(h.store, h.bus, zerolog.Nop())
		app.Post("/api/lvtrade/callback", serviceMW, cb.HandleCallback)
	}

	api := app.Group("/api")
	if h.cfAccess != nil {
		api.Use(h.cfAccess.Middleware())
	}

	remoteIP := h.remoteIP
	if remoteIP == nil {
		remoteIP = peerIP
	}
	adminMW := requireLocalCaller(remoteIP, h.audit)
	if h.cfAccess != nil || len(h.adminEmails) > 0 {
		adminMW = requireAdminEmail(h.adminEmails, h.audit)
	}

	api.Get("/reports", h.GetReports)
	api.Get("/scorecard", h.GetScorecard)
	api.Get("/signals", h.GetSignals)
	api.Get("/options/signals", h.GetOptionsSignals)
	api.Get("/options/trades", h.GetOptionsTrades)
	api.Get("/options/performance", h.GetOptionsPerformance)
	api.Get("/options/:symbol", h.GetOptionsBySymbol)
	api.Get("/pnl/daily", h.GetDailyPnL)

	// Learning, analytics, backtest summaries and the watchlist
	api.Get("/learning/patterns", h.GetLearningPatterns)
	api.Get("/learning/configs/:strategy", h.GetLearningConfigs)
	api.Get("/learning/ab-tests", h.GetLearningABTests)
	api.Get("/analytics/sectors", h.GetAnalyticsSectors)
	api.Get("/analytics/breadth", h.GetAnalyticsBreadth)
	api.Get("/analytics/sr/:symbol", h.GetAnalyticsSR)
	api.Get("/backtest/:strategy", h.GetBacktest)
	api.Get("/watchlist", h.GetWatchlist)
	api.Post("/watchlist", adminMW, h.PostWatchlist)
	api.Delete("/watchlist/:symbol", adminMW, h.DeleteWatchlist)

	// Realtime data, risk state, audit and the paper book
	api.Get("/realtime/quotes", h.GetRealtimeQuotes)
	api.Get("/realtime/ticks/:symbol", h.GetRealtimeTicks)
	api.Get("/realtime/oi-changes/:symbol", h.GetRealtimeOIChanges)
	api.Get("/mtf/:symbol", h.GetMTF)
	api.Get("/greeks/:symbol", h.GetGreeks)
	api.Get("/correlation", h.GetCorrelation)
	api.Get("/vix", h.GetVIX)
	api.Get("/session-profiles", h.GetSessionProfiles)
	api.Get("/risk/state", h.GetRiskState)
	api.Post("/risk/killswitch/reset", adminMW, h.PostRiskKillSwitchReset)
	api.Get("/audit", adminMW, h.GetAudit)
	api.Get("/paper/positions", h.GetPaperPositions)
	api.Get("/paper/positions/:id", h.GetPaperPositionByID)
	api.Get("/paper/pnl", h.GetPaperPnL)
	api.Post("/paper/positions/:id/close", adminMW, h.PostPaperPositionClose)
	app.Get("/paper", h.GetPaperDashboard)

	// Strategy composer
	api.Get("/composer/strategies", h.GetComposerStrategies)
	api.Get("/composer/strategies/:id", h.GetComposerStrategyByID)
	api.Post("/composer/strategies", adminMW, h.PostComposerStrategy)
	api.Post("/composer/strategies/:id/mutate", adminMW, h.PostComposerMutate)
	api.Post("/composer/strategies/:id/promote", adminMW, h.PostComposerPromote)
	api.Post("/composer/strategies/:id/retire", adminMW, h.PostComposerRetire)
	api.Get("/composer/leaderboard", h.GetComposerLeaderboard)
	api.Get("/composer/evaluations/:strategy_id", h.GetComposerEvaluations)
	api.Get("/composer/primitives", h.GetComposerPrimitives)

	// Composer automation controls, lineage, attribution and health
	api.Get("/composer/controls", h.GetComposerControls)
	api.Post("/composer/controls/pause", adminMW, h.PostComposerPause)
	api.Post("/composer/controls/resume", adminMW, h.PostComposerResume)
	api.Post("/composer/controls/enable-auto-promote", adminMW, h.PostComposerEnableAutoPromote)
	api.Post("/composer/controls/disable-auto-promote", adminMW, h.PostComposerDisableAutoPromote)
	api.Get("/composer/strategies/:id/lineage", h.GetComposerLineage)
	api.Get("/composer/attribution", h.GetComposerAttribution)
	api.Get("/composer/hot-primitives", h.GetComposerHotPrimitives)
	api.Get("/composer/generations", h.GetComposerGenerations)
	api.Get("/composer/overfit-alerts", h.GetComposerOverfitAlerts)
	api.Get("/composer/health", h.GetComposerHealth)
	app.Get("/composer", h.GetComposerDashboard)

	// Historical backfill and history queries
	api.Get("/backfill/jobs", h.GetBackfillJobs)
	api.Get("/backfill/jobs/:id", h.GetBackfillJobByID)
	api.Post("/backfill/jobs", adminMW, h.PostBackfillJob)
	api.Post("/backfill/jobs/:id/retry", adminMW, h.PostBackfillJobRetry)
	api.Get("/historical/candles", h.GetHistoricalCandles)
	api.Get("/historical/options", h.GetHistoricalOptions)
	api.Get("/historical/vix", h.GetHistoricalVIX)
	api.Post("/backfill/lvtrade-import", adminMW, h.PostLVTradeImport)
	api.Get("/backfill/lvtrade-imports", h.GetLVTradeImports)

	// LVTrade bridge control, reports and exports
	api.Get("/bridge/status", h.GetBridgeStatus)
	api.Post("/bridge/enable", adminMW, h.PostBridgeEnable)
	api.Post("/bridge/disable", adminMW, h.PostBridgeDisable)
	api.Post("/bridge/live", adminMW, h.PostBridgeLive)
	api.Post("/bridge/dryrun", adminMW, h.PostBridgeDryRun)
	api.Get("/bridge/outbound", h.GetBridgeOutbound)
	api.Get("/bridge/callbacks", h.GetBridgeCallbacks)
	api.Get("/reports/daily", h.GetDailyReport)
	api.Get("/reports/weekly", h.GetWeeklyReports)
	api.Get("/export/trades", h.ExportTradesCSV)
	api.Get("/export/signals", h.ExportSignalsCSV)
	api.Get("/export/options", h.ExportOptionsCSV)
	api.Get("/events/stream", func(c *fiber.Ctx) error {
		if h.sseLimiter != nil {
			ip := ClientIP(c)
			if !h.sseLimiter.Acquire(ip) {
				return c.Status(fiber.StatusTooManyRequests).JSON(fiber.Map{"error": "only 1 concurrent SSE stream allowed per IP"})
			}
			defer h.sseLimiter.Release(ip)
		}
		return h.SSEHandler(c)
	})

	// Static dashboard
	if h.cfAccess != nil {
		app.Use("/ui", h.cfAccess.Middleware())
	}
	staticDir := "./internal/api/static"
	if _, err := os.Stat(staticDir); err != nil {
		staticDir = "./static"
	}
	app.Static("/ui", staticDir)
	app.Get("/", func(c *fiber.Ctx) error {
		return c.Redirect("/ui/", fiber.StatusFound)
	})

	return app
}

// Listen starts the Fiber server on the given port (default 8080).
func Listen(app *fiber.App, port int) error {
	if port <= 0 {
		port = 8080
	}
	return app.Listen(fmt.Sprintf(":%d", port))
}
