package api

import (
	"strconv"
	"strings"
	"time"

	"github.com/rs/zerolog/log"

	"github.com/gofiber/fiber/v2"
	"github.com/harshkushwah5/LVHub/internal/composer"
	"github.com/harshkushwah5/LVHub/internal/storage"
)

// GetComposerStrategies handles GET /api/composer/strategies?status=all|paper|live|retired|recommend_live.
func (h *Handlers) GetComposerStrategies(c *fiber.Ctx) error {
	status := strings.ToLower(strings.TrimSpace(c.Query("status", "all")))
	if h.store == nil {
		return c.JSON(fiber.Map{"status": status, "count": 0, "strategies": []any{}})
	}
	list, err := h.store.ListStrategies(c.Context(), status)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{"status": status, "count": len(list), "strategies": list})
}

// GetComposerStrategyByID handles GET /api/composer/strategies/:id.
func (h *Handlers) GetComposerStrategyByID(c *fiber.Ctx) error {
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil || id <= 0 {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid strategy id"})
	}
	if h.store == nil {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "strategy not found"})
	}
	strat, err := h.store.GetStrategyByID(c.Context(), id)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	if strat == nil {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "strategy not found"})
	}
	evals, evalsErr := h.store.GetRecentEvaluations(c.Context(), id, 20)
	if evalsErr != nil {
		log.Warn().Err(evalsErr).Msg("get recent evaluations failed")
	}
	return c.JSON(fiber.Map{"strategy": strat, "recent_evaluations": evals})
}

// PostComposerStrategy handles POST /api/composer/strategies (admin-only).
func (h *Handlers) PostComposerStrategy(c *fiber.Ctx) error {
	var spec composer.StrategySpec
	if err := c.BodyParser(&spec); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid spec JSON"})
	}
	if h.composer == nil {
		return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{"error": "composer unavailable"})
	}
	id, err := h.composer.Register(c.Context(), spec, "operator", nil)
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}
	email, _ := c.Locals("user_email").(string)
	if h.audit != nil {
		h.audit.Record(c.Context(), "composer_register", "api:"+email, spec.Name, map[string]any{"strategy_id": id}, "ok")
	}
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"id": id, "name": spec.Name, "status": "paper"})
}

// PostComposerMutate handles POST /api/composer/strategies/:id/mutate (admin-only).
func (h *Handlers) PostComposerMutate(c *fiber.Ctx) error {
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil || id <= 0 {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid strategy id"})
	}
	if h.composer == nil {
		return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{"error": "composer unavailable"})
	}
	newID, err := h.composer.MutateFromParent(c.Context(), id)
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}
	email, _ := c.Locals("user_email").(string)
	if h.audit != nil {
		h.audit.Record(c.Context(), "composer_mutate", "api:"+email, strconv.Itoa(newID), map[string]any{"parent_id": id}, "ok")
	}
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"id": newID, "parent_id": id, "status": "paper"})
}

// PostComposerPromote handles POST /api/composer/strategies/:id/promote (admin-only).
func (h *Handlers) PostComposerPromote(c *fiber.Ctx) error {
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil || id <= 0 {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid strategy id"})
	}
	if h.promoter == nil {
		return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{"error": "promoter unavailable"})
	}
	if err := h.promoter.PromoteToLive(c.Context(), id); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}
	email, _ := c.Locals("user_email").(string)
	if h.audit != nil {
		h.audit.Record(c.Context(), "composer_promote", "api:"+email, strconv.Itoa(id), nil, "ok")
	}
	return c.JSON(fiber.Map{"id": id, "status": "live"})
}

// PostComposerRetire handles POST /api/composer/strategies/:id/retire (admin-only).
func (h *Handlers) PostComposerRetire(c *fiber.Ctx) error {
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil || id <= 0 {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid strategy id"})
	}
	var body struct {
		Reason string `json:"reason"`
	}
	_ = c.BodyParser(&body) // the body is optional: a missing or bad one leaves the defaults
	if body.Reason == "" {
		body.Reason = "manual retire"
	}
	if h.store == nil {
		return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{"error": "storage unavailable"})
	}
	if err := h.store.UpdateStrategyStatus(c.Context(), id, "retired", body.Reason); err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	email, _ := c.Locals("user_email").(string)
	if h.audit != nil {
		h.audit.Record(c.Context(), "composer_retire", "api:"+email, strconv.Itoa(id), map[string]any{"reason": body.Reason}, "ok")
	}
	return c.JSON(fiber.Map{"id": id, "status": "retired", "reason": body.Reason})
}

// GetComposerLeaderboard handles GET /api/composer/leaderboard?days=30&min_trades=20.
func (h *Handlers) GetComposerLeaderboard(c *fiber.Ctx) error {
	days := c.QueryInt("days", 30)
	if days <= 0 {
		days = 30
	}
	minTrades := c.QueryInt("min_trades", 20)
	if h.store == nil {
		return c.JSON(fiber.Map{"days": days, "min_trades": minTrades, "leaderboard": []any{}})
	}
	since := time.Now().UTC().AddDate(0, 0, -days)
	board, err := h.store.GetStrategyLeaderboard(c.Context(), since, minTrades)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{"days": days, "min_trades": minTrades, "leaderboard": board})
}

// GetComposerEvaluations handles GET /api/composer/evaluations/:strategy_id?limit=50.
func (h *Handlers) GetComposerEvaluations(c *fiber.Ctx) error {
	id, err := strconv.Atoi(c.Params("strategy_id"))
	if err != nil || id <= 0 {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid strategy_id"})
	}
	limit := c.QueryInt("limit", 50)
	if h.store == nil {
		return c.JSON(fiber.Map{"strategy_id": id, "count": 0, "evaluations": []any{}})
	}
	evals, err := h.store.GetRecentEvaluations(c.Context(), id, limit)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{"strategy_id": id, "count": len(evals), "evaluations": evals})
}

// GetComposerPrimitives handles GET /api/composer/primitives.
func (h *Handlers) GetComposerPrimitives(c *fiber.Ctx) error {
	return c.JSON(fiber.Map{"count": len(composer.Primitives), "primitives": composer.Primitives})
}

// GetComposerControls handles GET /api/composer/controls.
func (h *Handlers) GetComposerControls(c *fiber.Ctx) error {
	if h.store == nil {
		return c.JSON(fiber.Map{"auto_generation_enabled": true, "auto_promotion_enabled": false})
	}
	ctrls, err := h.store.GetControls(c.Context())
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(ctrls)
}

// PostComposerPause handles POST /api/composer/controls/pause (admin-only).
func (h *Handlers) PostComposerPause(c *fiber.Ctx) error {
	var body struct {
		Reason string `json:"reason"`
	}
	_ = c.BodyParser(&body) // the body is optional: a missing or bad one leaves the defaults
	if body.Reason == "" {
		body.Reason = "paused by operator"
	}
	email, _ := c.Locals("user_email").(string)
	if h.store != nil {
		ctrls, ctrlsErr := h.store.GetControls(c.Context())
		if ctrlsErr != nil {
			log.Warn().Err(ctrlsErr).Msg("get controls failed")
		}
		autoProm := false
		if ctrls != nil {
			autoProm = ctrls.AutoPromotionEnabled
		}
		if err := h.store.UpdateControls(c.Context(), false, autoProm, body.Reason, email); err != nil {
			return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
		}
	}
	if h.audit != nil {
		h.audit.Record(c.Context(), "composer_pause", "api:"+email, "composer_controls", map[string]any{"reason": body.Reason}, "ok")
	}
	return c.JSON(fiber.Map{"auto_generation_enabled": false, "reason": body.Reason})
}

// PostComposerResume handles POST /api/composer/controls/resume (admin-only).
func (h *Handlers) PostComposerResume(c *fiber.Ctx) error {
	email, _ := c.Locals("user_email").(string)
	if h.store != nil {
		ctrls, ctrlsErr := h.store.GetControls(c.Context())
		if ctrlsErr != nil {
			log.Warn().Err(ctrlsErr).Msg("get controls failed")
		}
		autoProm := false
		if ctrls != nil {
			autoProm = ctrls.AutoPromotionEnabled
		}
		if err := h.store.UpdateControls(c.Context(), true, autoProm, "", email); err != nil {
			return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
		}
	}
	if h.audit != nil {
		h.audit.Record(c.Context(), "composer_resume", "api:"+email, "composer_controls", nil, "ok")
	}
	return c.JSON(fiber.Map{"auto_generation_enabled": true})
}

// PostComposerEnableAutoPromote handles POST /api/composer/controls/enable-auto-promote (admin-only).
func (h *Handlers) PostComposerEnableAutoPromote(c *fiber.Ctx) error {
	email, _ := c.Locals("user_email").(string)
	if h.store != nil {
		ctrls, ctrlsErr := h.store.GetControls(c.Context())
		if ctrlsErr != nil {
			log.Warn().Err(ctrlsErr).Msg("get controls failed")
		}
		autoGen := true
		if ctrls != nil {
			autoGen = ctrls.AutoGenerationEnabled
		}
		if err := h.store.UpdateControls(c.Context(), autoGen, true, "", email); err != nil {
			return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
		}
	}
	if h.audit != nil {
		h.audit.Record(c.Context(), "composer_enable_auto_promote", "api:"+email, "composer_controls", nil, "ok")
	}
	return c.JSON(fiber.Map{"auto_promotion_enabled": true})
}

// PostComposerDisableAutoPromote handles POST /api/composer/controls/disable-auto-promote (admin-only).
func (h *Handlers) PostComposerDisableAutoPromote(c *fiber.Ctx) error {
	email, _ := c.Locals("user_email").(string)
	if h.store != nil {
		ctrls, ctrlsErr := h.store.GetControls(c.Context())
		if ctrlsErr != nil {
			log.Warn().Err(ctrlsErr).Msg("get controls failed")
		}
		autoGen := true
		if ctrls != nil {
			autoGen = ctrls.AutoGenerationEnabled
		}
		if err := h.store.UpdateControls(c.Context(), autoGen, false, "", email); err != nil {
			return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
		}
	}
	if h.audit != nil {
		h.audit.Record(c.Context(), "composer_disable_auto_promote", "api:"+email, "composer_controls", nil, "ok")
	}
	return c.JSON(fiber.Map{"auto_promotion_enabled": false})
}

// GetComposerLineage handles GET /api/composer/strategies/:id/lineage.
func (h *Handlers) GetComposerLineage(c *fiber.Ctx) error {
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil || id <= 0 {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid strategy id"})
	}
	if h.store == nil {
		return c.JSON(fiber.Map{"strategy_id": id, "ancestors": []any{}, "descendants": []any{}})
	}
	all, err := h.store.ListStrategies(c.Context(), "all")
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	byID := make(map[int]storage.GeneratedStrategy, len(all))
	for _, s := range all {
		byID[s.ID] = s
	}
	var ancestors []storage.GeneratedStrategy
	curr, ok := byID[id]
	for ok && curr.ParentID != nil {
		p, exists := byID[*curr.ParentID]
		if !exists {
			break
		}
		ancestors = append(ancestors, p)
		curr = p
	}
	var descendants []storage.GeneratedStrategy
	for _, s := range all {
		if s.ParentID != nil && *s.ParentID == id {
			descendants = append(descendants, s)
		}
	}
	return c.JSON(fiber.Map{"strategy_id": id, "ancestors": ancestors, "descendants": descendants})
}

// GetComposerAttribution handles GET /api/composer/attribution?from=&to=.
func (h *Handlers) GetComposerAttribution(c *fiber.Ctx) error {
	from, to := parseDateRange(c)
	if from.IsZero() {
		from = time.Now().UTC().AddDate(0, 0, -30)
	}
	if to.IsZero() {
		to = time.Now().UTC()
	}
	if h.store == nil {
		return c.JSON(fiber.Map{"attribution": []any{}})
	}
	rows, err := h.store.GetAttributionRange(c.Context(), from, to)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{"from": from.Format("2006-01-02"), "to": to.Format("2006-01-02"), "attribution": rows})
}

// GetComposerHotPrimitives handles GET /api/composer/hot-primitives?days=30.
func (h *Handlers) GetComposerHotPrimitives(c *fiber.Ctx) error {
	days := c.QueryInt("days", 30)
	if days <= 0 {
		days = 30
	}
	if h.store == nil {
		return c.JSON(fiber.Map{"days": days, "primitives": []any{}})
	}
	board, err := h.store.GetStrategyLeaderboard(c.Context(), time.Now().UTC().AddDate(0, 0, -days), 1)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	counts := make(map[string]int)
	for _, p := range board {
		if p.WinRate < 0.50 {
			continue
		}
		st, err := h.store.GetStrategyByID(c.Context(), p.StrategyID)
		if err != nil || st == nil {
			continue
		}
		for _, prim := range composer.Primitives {
			if strings.Contains(string(st.Spec), prim.Name) {
				counts[prim.Name]++
			}
		}
	}
	return c.JSON(fiber.Map{"days": days, "hot_primitives": counts})
}

// GetComposerGenerations handles GET /api/composer/generations?limit=20.
func (h *Handlers) GetComposerGenerations(c *fiber.Ctx) error {
	limit := c.QueryInt("limit", 20)
	if h.store == nil {
		return c.JSON(fiber.Map{"count": 0, "generations": []any{}})
	}
	gens, err := h.store.GetRecentGenerations(c.Context(), limit)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{"count": len(gens), "generations": gens})
}

// GetComposerOverfitAlerts handles GET /api/composer/overfit-alerts?limit=20.
func (h *Handlers) GetComposerOverfitAlerts(c *fiber.Ctx) error {
	limit := c.QueryInt("limit", 20)
	if h.store == nil {
		return c.JSON(fiber.Map{"count": 0, "alerts": []any{}})
	}
	alerts, err := h.store.GetOverfitAlerts(c.Context(), limit)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{"count": len(alerts), "alerts": alerts})
}

// GetComposerHealth handles GET /api/composer/health.
func (h *Handlers) GetComposerHealth(c *fiber.Ctx) error {
	throttled := false
	if h.costGuard != nil {
		throttled = h.costGuard.IsThrottled()
	}
	budget := h.weeklyBudget
	if budget <= 0 {
		budget = 20
	}
	var weekCreated, weekDupRejected int
	if h.store != nil {
		now := time.Now().UTC()
		weekStart := now.AddDate(0, 0, -7)
		var weekCreatedErr error
		weekCreated, weekCreatedErr = h.store.CountGenerationsInRange(c.Context(), weekStart, now)
		if weekCreatedErr != nil {
			log.Warn().Err(weekCreatedErr).Msg("count generations in range failed")
		}
		if gens, err := h.store.GetRecentGenerations(c.Context(), 20); err == nil {
			for _, g := range gens {
				weekDupRejected += g.ChildrenRejectedDup
			}
		}
	}
	return c.JSON(fiber.Map{
		"throttled":         throttled,
		"weekly_budget":     budget,
		"weekly_created":    weekCreated,
		"dup_rejected_last": weekDupRejected,
	})
}

// GetComposerDashboard serves a lightweight HTML + inline SVG page at GET /composer.
func (h *Handlers) GetComposerDashboard(c *fiber.Ctx) error {
	c.Set("Content-Type", "text/html; charset=utf-8")
	return c.SendString(`<!DOCTYPE html>
<html lang="en">
<head>
  <meta charset="utf-8" />
  <title>LVHub Strategy Composer</title>
  <style>
    body { font-family: system-ui, sans-serif; margin: 24px; background: #0f172a; color: #e2e8f0; }
    h1, h2 { color: #38bdf8; }
    .card { background: #1e293b; padding: 16px; border-radius: 8px; margin-bottom: 16px; }
    table { width: 100%; border-collapse: collapse; margin-top: 8px; }
    th, td { padding: 8px 10px; border-bottom: 1px solid #334155; text-align: left; }
  </style>
</head>
<body>
  <h1>LVHub Strategy Composer</h1>
  <div id="health" class="card">Loading composer health...</div>
  <div class="card">
    <h2>Family Tree &amp; Leaderboard</h2>
    <svg width="100%" height="80" id="tree-svg"><text x="12" y="40" fill="#94a3b8">Strategy lineage graph</text></svg>
    <table id="lb-tbl"><thead><tr><th>ID</th><th>Name</th><th>Status</th><th>Trades</th><th>Win Rate</th><th>Edge</th><th>PnL</th></tr></thead><tbody></tbody></table>
  </div>
  <script>
    async function load() {
      try {
        const [hl, lb] = await Promise.all([
          fetch('/api/composer/health').then(r => r.json()),
          fetch('/api/composer/leaderboard?days=30&min_trades=1').then(r => r.json())
        ]);
        document.getElementById('health').innerHTML =
          'Throttled: <strong>' + hl.throttled + '</strong> | Weekly Budget: ' + hl.weekly_created + '/' + hl.weekly_budget;
        const tb = document.querySelector('#lb-tbl tbody');
        tb.innerHTML = (lb.leaderboard || []).map(r =>
          '<tr><td>' + r.strategy_id + '</td><td>' + r.strategy_name + '</td><td>' + r.status + '</td><td>' + r.paper_trades +
          '</td><td>' + (r.win_rate * 100).toFixed(1) + '%</td><td>' + (r.baseline_delta * 100).toFixed(1) + '%</td><td>₹' + r.total_pnl.toFixed(2) + '</td></tr>'
        ).join('') || '<tr><td colspan="7">No leaderboard data yet</td></tr>';
      } catch (e) {}
    }
    load();
  </script>
</body>
</html>`)
}
