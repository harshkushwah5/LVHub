package api

import (
	"strconv"
	"strings"
	"time"

	"github.com/rs/zerolog/log"

	"github.com/gofiber/fiber/v2"
)

// GetPaperPositions handles GET /api/paper/positions?status=open|all.
func (h *Handlers) GetPaperPositions(c *fiber.Ctx) error {
	status := strings.ToLower(strings.TrimSpace(c.Query("status", "open")))
	days := c.QueryInt("days", 30)
	if days <= 0 {
		days = 30
	}
	if status == "open" {
		if h.paperTrader != nil {
			pos := h.paperTrader.GetOpenPositions()
			return c.JSON(fiber.Map{"status": status, "count": len(pos), "positions": pos})
		}
		if h.store != nil {
			pos, err := h.store.GetOpenPaperPositions(c.Context())
			if err != nil {
				return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
			}
			return c.JSON(fiber.Map{"status": status, "count": len(pos), "positions": pos})
		}
		return c.JSON(fiber.Map{"status": status, "count": 0, "positions": []any{}})
	}
	if h.store == nil {
		return c.JSON(fiber.Map{"status": status, "count": 0, "positions": []any{}})
	}
	since := time.Now().UTC().AddDate(0, 0, -days)
	pos, err := h.store.GetPaperPositionsSince(c.Context(), since)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{"status": status, "count": len(pos), "positions": pos})
}

// GetPaperPositionByID handles GET /api/paper/positions/:id with full tick history.
func (h *Handlers) GetPaperPositionByID(c *fiber.Ctx) error {
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil || id <= 0 {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid position id"})
	}
	if h.store == nil {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "position not found"})
	}
	pos, err := h.store.GetPaperPosition(c.Context(), id)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	if pos == nil {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "position not found"})
	}
	ticks, ticksErr := h.store.GetPaperPositionTicks(c.Context(), id, 500)
	if ticksErr != nil {
		log.Warn().Err(ticksErr).Msg("get paper position ticks failed")
	}
	return c.JSON(fiber.Map{"position": pos, "ticks": ticks})
}

// GetPaperPnL handles GET /api/paper/pnl?period=today|week|month.
func (h *Handlers) GetPaperPnL(c *fiber.Ctx) error {
	period := strings.ToLower(strings.TrimSpace(c.Query("period", "today")))
	now := time.Now().UTC()
	var since time.Time
	switch period {
	case "week":
		since = now.AddDate(0, 0, -7)
	case "month":
		since = now.AddDate(0, 0, -30)
	default:
		period = "today"
		since = time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	}
	if h.store == nil {
		return c.JSON(fiber.Map{"period": period, "realized_pnl": 0, "unrealized_pnl": 0, "net_pnl": 0, "open_count": 0, "closed_count": 0})
	}
	positions, err := h.store.GetPaperPositionsSince(c.Context(), since)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	var realized, unrealized float64
	var openCount, closedCount int
	for _, p := range positions {
		if p.Status == "open" {
			openCount++
			unrealized += p.UnrealizedPnL
		} else {
			closedCount++
			realized += p.RealizedPnL
		}
	}
	return c.JSON(fiber.Map{
		"period":         period,
		"realized_pnl":   realized,
		"unrealized_pnl": unrealized,
		"net_pnl":        realized + unrealized,
		"open_count":     openCount,
		"closed_count":   closedCount,
	})
}

// PostPaperPositionClose handles POST /api/paper/positions/:id/close (admin-only).
func (h *Handlers) PostPaperPositionClose(c *fiber.Ctx) error {
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil || id <= 0 {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid position id"})
	}
	var body struct {
		ExitPremium float64 `json:"exit_premium"`
	}
	_ = c.BodyParser(&body) // the body is optional: a missing or bad one leaves the defaults
	if h.paperTrader == nil {
		return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{"error": "paper trader unavailable"})
	}
	if err := h.paperTrader.ManualClose(c.Context(), id, body.ExitPremium); err != nil {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": err.Error()})
	}
	email, _ := c.Locals("user_email").(string)
	if h.audit != nil {
		h.audit.Record(c.Context(), "paper_position_close", "api:"+email, strconv.Itoa(id), map[string]any{"exit_premium": body.ExitPremium}, "ok")
	}
	return c.JSON(fiber.Map{"status": "closed", "position_id": id})
}

// GetPaperDashboard serves a lightweight HTML page at GET /paper.
func (h *Handlers) GetPaperDashboard(c *fiber.Ctx) error {
	c.Set("Content-Type", "text/html; charset=utf-8")
	return c.SendString(`<!DOCTYPE html>
<html lang="en">
<head>
  <meta charset="utf-8" />
  <title>LVHub Paper Trading</title>
  <style>
    body { font-family: system-ui, sans-serif; margin: 24px; background: #0f172a; color: #e2e8f0; }
    h1, h2 { color: #38bdf8; }
    .card { background: #1e293b; padding: 16px; border-radius: 8px; margin-bottom: 16px; }
    table { width: 100%; border-collapse: collapse; margin-top: 8px; }
    th, td { padding: 8px 10px; border-bottom: 1px solid #334155; text-align: left; }
    .pos { color: #4ade80; } .neg { color: #f87171; }
  </style>
</head>
<body>
  <h1>LVHub Paper Trading Loop</h1>
  <div id="summary" class="card">Loading today's P&amp;L...</div>
  <div class="card">
    <h2>Open Positions</h2>
    <table id="open-tbl"><thead><tr><th>ID</th><th>Symbol</th><th>Type</th><th>Strike</th><th>Entry</th><th>Current</th><th>SL</th><th>Target</th><th>Unrealized P&amp;L</th></tr></thead><tbody></tbody></table>
  </div>
  <div class="card">
    <h2>Closed Positions</h2>
    <table id="closed-tbl"><thead><tr><th>ID</th><th>Symbol</th><th>Type</th><th>Strike</th><th>Entry</th><th>Exit</th><th>Status</th><th>Reason</th><th>Realized P&amp;L</th></tr></thead><tbody></tbody></table>
  </div>
  <script>
    async function refresh() {
      try {
        const [pnlR, openR, allR] = await Promise.all([
          fetch('/api/paper/pnl?period=today').then(r => r.json()),
          fetch('/api/paper/positions?status=open').then(r => r.json()),
          fetch('/api/paper/positions?status=all&days=7').then(r => r.json())
        ]);
        document.getElementById('summary').innerHTML =
          '<strong>Today:</strong> Realized ₹' + (pnlR.realized_pnl || 0).toFixed(2) +
          ' | Unrealized ₹' + (pnlR.unrealized_pnl || 0).toFixed(2) +
          ' | Net ₹' + (pnlR.net_pnl || 0).toFixed(2);
        const openBody = document.querySelector('#open-tbl tbody');
        openBody.innerHTML = (openR.positions || []).map(p =>
          '<tr><td>' + p.id + '</td><td>' + p.symbol + '</td><td>' + p.option_type + '</td><td>' + p.strike +
          '</td><td>' + p.entry_premium.toFixed(2) + '</td><td>' + p.current_premium.toFixed(2) +
          '</td><td>' + p.stop_loss.toFixed(2) + '</td><td>' + p.target.toFixed(2) +
          '</td><td class="' + (p.unrealized_pnl >= 0 ? 'pos' : 'neg') + '">₹' + p.unrealized_pnl.toFixed(2) + '</td></tr>'
        ).join('') || '<tr><td colspan="9">No open positions</td></tr>';
        const closed = (allR.positions || []).filter(p => p.status !== 'open');
        const closedBody = document.querySelector('#closed-tbl tbody');
        closedBody.innerHTML = closed.map(p =>
          '<tr><td>' + p.id + '</td><td>' + p.symbol + '</td><td>' + p.option_type + '</td><td>' + p.strike +
          '</td><td>' + p.entry_premium.toFixed(2) + '</td><td>' + (p.exit_premium || 0).toFixed(2) +
          '</td><td>' + p.status + '</td><td>' + (p.close_reason || '') +
          '</td><td class="' + (p.realized_pnl >= 0 ? 'pos' : 'neg') + '">₹' + p.realized_pnl.toFixed(2) + '</td></tr>'
        ).join('') || '<tr><td colspan="9">No closed positions</td></tr>';
      } catch (e) {}
    }
    refresh();
    setInterval(refresh, 10000);
  </script>
</body>
</html>`)
}
