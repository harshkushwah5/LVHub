package api

import (
	"strconv"
	"strings"
	"time"

	"github.com/rs/zerolog/log"

	"github.com/gofiber/fiber/v2"
	"github.com/harshkushwah5/LVHub/internal/backfill"
	"github.com/rs/zerolog"
)

// GetBackfillJobs handles GET /api/backfill/jobs?status=all|pending|running|completed|failed.
func (h *Handlers) GetBackfillJobs(c *fiber.Ctx) error {
	status := strings.ToLower(strings.TrimSpace(c.Query("status", "all")))
	if h.store == nil {
		return c.JSON(fiber.Map{"status": status, "count": 0, "jobs": []any{}})
	}
	jobs, err := h.store.ListBackfillJobs(c.Context(), status)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{"status": status, "count": len(jobs), "jobs": jobs})
}

// GetBackfillJobByID handles GET /api/backfill/jobs/:id.
func (h *Handlers) GetBackfillJobByID(c *fiber.Ctx) error {
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil || id <= 0 {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid job id"})
	}
	if h.store == nil {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "job not found"})
	}
	j, err := h.store.GetBackfillJob(c.Context(), id)
	if err != nil {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{"job": j})
}

// PostBackfillJob handles POST /api/backfill/jobs (admin-only).
func (h *Handlers) PostBackfillJob(c *fiber.Ctx) error {
	var body struct {
		JobType   string `json:"job_type"`
		Symbol    string `json:"symbol"`
		Timeframe string `json:"timeframe"`
		From      string `json:"from"`
		To        string `json:"to"`
	}
	if err := c.BodyParser(&body); err != nil || body.JobType == "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "job_type is required"})
	}
	to := time.Now().UTC()
	if body.To != "" {
		if t, err := time.Parse("2006-01-02", body.To); err == nil {
			to = t
		}
	}
	from := to.AddDate(0, 0, -180)
	if body.From != "" {
		if t, err := time.Parse("2006-01-02", body.From); err == nil {
			from = t
		}
	}
	if h.store == nil {
		return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{"error": "storage unavailable"})
	}
	id, err := h.store.CreateBackfillJob(c.Context(), body.JobType, strings.ToUpper(body.Symbol), body.Timeframe, from, to)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	sched := backfill.NewScheduler(h.store, h.angel, nil, zerolog.Nop())
	go func() {
		if err := sched.RunPending(c.Context()); err != nil {
			log.Warn().Err(err).Msg("backfill run failed")
		}
	}()
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"id": id, "status": "pending"})
}

// PostBackfillJobRetry handles POST /api/backfill/jobs/:id/retry (admin-only).
func (h *Handlers) PostBackfillJobRetry(c *fiber.Ctx) error {
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil || id <= 0 {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid job id"})
	}
	if h.store == nil {
		return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{"error": "storage unavailable"})
	}
	if err := h.store.RetryBackfillJob(c.Context(), id); err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	sched := backfill.NewScheduler(h.store, h.angel, nil, zerolog.Nop())
	go func() {
		if err := sched.RunPending(c.Context()); err != nil {
			log.Warn().Err(err).Msg("backfill run failed")
		}
	}()
	return c.JSON(fiber.Map{"id": id, "status": "pending"})
}

// GetHistoricalCandles handles GET /api/historical/candles?symbol=NIFTY&tf=FIFTEEN_MINUTE&from=&to=.
func (h *Handlers) GetHistoricalCandles(c *fiber.Ctx) error {
	sym := strings.ToUpper(strings.TrimSpace(c.Query("symbol", "NIFTY")))
	tf := strings.ToUpper(strings.TrimSpace(c.Query("tf", "ONE_DAY")))
	from, to := parseDateRange(c)
	if from.IsZero() {
		from = time.Now().UTC().AddDate(0, 0, -180)
	}
	if to.IsZero() {
		to = time.Now().UTC()
	}
	if h.store == nil {
		return c.JSON(fiber.Map{"symbol": sym, "timeframe": tf, "count": 0, "candles": []any{}})
	}
	candles, err := h.store.GetHistoricalCandles(c.Context(), sym, tf, from, to)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{"symbol": sym, "timeframe": tf, "count": len(candles), "candles": candles})
}

// GetHistoricalOptions handles GET /api/historical/options?symbol=NIFTY&expiry=&date=.
func (h *Handlers) GetHistoricalOptions(c *fiber.Ctx) error {
	sym := strings.ToUpper(strings.TrimSpace(c.Query("symbol", "NIFTY")))
	var expPtr, datePtr *time.Time
	if s := strings.TrimSpace(c.Query("expiry", "")); s != "" {
		if t, err := time.Parse("2006-01-02", s); err == nil {
			expPtr = &t
		}
	}
	if s := strings.TrimSpace(c.Query("date", "")); s != "" {
		if t, err := time.Parse("2006-01-02", s); err == nil {
			datePtr = &t
		}
	}
	if h.store == nil {
		return c.JSON(fiber.Map{"symbol": sym, "count": 0, "options": []any{}})
	}
	rows, err := h.store.GetHistoricalOptionEOD(c.Context(), sym, expPtr, datePtr)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{"symbol": sym, "count": len(rows), "options": rows})
}

// GetHistoricalVIX handles GET /api/historical/vix?from=&to=.
func (h *Handlers) GetHistoricalVIX(c *fiber.Ctx) error {
	from, to := parseDateRange(c)
	if from.IsZero() {
		from = time.Now().UTC().AddDate(0, 0, -180)
	}
	if to.IsZero() {
		to = time.Now().UTC()
	}
	if h.store == nil {
		return c.JSON(fiber.Map{"count": 0, "vix": []any{}})
	}
	rows, err := h.store.GetHistoricalVIX(c.Context(), from, to)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{"count": len(rows), "vix": rows})
}

// PostLVTradeImport handles POST /api/backfill/lvtrade-import (admin-only).
func (h *Handlers) PostLVTradeImport(c *fiber.Ctx) error {
	var body struct {
		LVTradePath string `json:"lvtrade_path"`
	}
	_ = c.BodyParser(&body) // a missing or bad body leaves lvtrade_path empty, answered with 400 below
	if body.LVTradePath == "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "lvtrade_path is required"})
	}
	if h.store == nil {
		return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{"error": "storage unavailable"})
	}
	imp := backfill.NewLVTradeImporter(h.store, body.LVTradePath, zerolog.Nop())
	res, err := imp.ImportAll(c.Context())
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}
	email, _ := c.Locals("user_email").(string)
	if h.audit != nil {
		h.audit.Record(c.Context(), "lvtrade_import", "api:"+email, body.LVTradePath, map[string]any{
			"history_inserted": res.HistoryCandles.RowsInserted,
			"shadow_inserted":  res.ShadowCandles.RowsInserted,
		}, "ok")
	}
	return c.JSON(res)
}

// GetLVTradeImports handles GET /api/backfill/lvtrade-imports?limit=20.
func (h *Handlers) GetLVTradeImports(c *fiber.Ctx) error {
	limit := c.QueryInt("limit", 20)
	if h.store == nil {
		return c.JSON(fiber.Map{"count": 0, "imports": []any{}})
	}
	rows, err := h.store.GetRecentLVTradeImports(c.Context(), limit)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{"count": len(rows), "imports": rows})
}
