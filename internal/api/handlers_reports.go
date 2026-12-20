package api

import (
	"bytes"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/harshkushwah5/LVHub/internal/reports"
)

// GetDailyReport handles GET /api/reports/daily?date=YYYY-MM-DD.
func (h *Handlers) GetDailyReport(c *fiber.Ctx) error {
	dStr := c.Query("date", time.Now().UTC().Format("2006-01-02"))
	d, err := time.Parse("2006-01-02", dStr)
	if err != nil {
		d = time.Now().UTC()
	}
	if h.store == nil {
		return c.JSON(fiber.Map{"date": d.Format("2006-01-02"), "report": nil})
	}
	rep, err := h.store.GetDailyReport(c.Context(), d)
	if err != nil {
		return c.JSON(fiber.Map{"date": d.Format("2006-01-02"), "report": nil})
	}
	return c.JSON(rep)
}

// GetWeeklyReports handles GET /api/reports/weekly?limit=4.
func (h *Handlers) GetWeeklyReports(c *fiber.Ctx) error {
	limit := c.QueryInt("limit", 4)
	if h.store == nil {
		return c.JSON(fiber.Map{"reports": []any{}})
	}
	reps, err := h.store.GetWeeklyReports(c.Context(), limit)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{"reports": reps})
}

// ExportTradesCSV handles GET /api/export/trades?from=...&to=...
func (h *Handlers) ExportTradesCSV(c *fiber.Ctx) error {
	from, to := parseDateRange(c)
	var buf bytes.Buffer
	if err := reports.ExportTrades(c.Context(), h.store, from, to, &buf); err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	c.Set("Content-Type", "text/csv")
	return c.SendString(buf.String())
}

// ExportSignalsCSV handles GET /api/export/signals?from=...&to=...
func (h *Handlers) ExportSignalsCSV(c *fiber.Ctx) error {
	from, to := parseDateRange(c)
	var buf bytes.Buffer
	if err := reports.ExportSignals(c.Context(), h.store, from, to, &buf); err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	c.Set("Content-Type", "text/csv")
	return c.SendString(buf.String())
}

// ExportOptionsCSV handles GET /api/export/options?symbol=NIFTY[&from=YYYY-MM-DD&to=YYYY-MM-DD].
// Without a range it returns the latest cycle.
func (h *Handlers) ExportOptionsCSV(c *fiber.Ctx) error {
	sym := strings.ToUpper(c.Query("symbol", "NIFTY"))
	from, to := parseDateRange(c)
	var buf bytes.Buffer
	if _, err := reports.ExportOptionsSnapshots(c.Context(), h.store, sym, from, to, &buf); err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	c.Set("Content-Type", "text/csv")
	return c.SendString(buf.String())
}

func parseDateRange(c *fiber.Ctx) (time.Time, time.Time) {
	var from, to time.Time
	if f := c.Query("from"); f != "" {
		from, _ = time.Parse("2006-01-02", f) // a malformed date means no lower bound
	}
	if tStr := c.Query("to"); tStr != "" {
		if t, err := time.Parse("2006-01-02", tStr); err == nil {
			to = t.Add(24*time.Hour - time.Second)
		}
	}
	return from, to
}
