package composer

import (
	"context"
	"encoding/json"
	"math/rand"
	"time"

	"github.com/rs/zerolog"

	"github.com/harshkushwah5/LVHub/internal/storage"
)

// AutoStorer extends Storer with the persistence the composer automation needs.
type AutoStorer interface {
	Storer
	GetControls(ctx context.Context) (*storage.ComposerControls, error)
	UpdateControls(ctx context.Context, autoGen, autoPromote bool, pausedReason, updatedBy string) error
	LogGeneration(ctx context.Context, gen storage.ComposerGeneration) error
	GetRecentGenerations(ctx context.Context, limit int) ([]storage.ComposerGeneration, error)
	CountGenerationsInRange(ctx context.Context, start, end time.Time) (int, error)
	CountChildrenFromParentInRange(ctx context.Context, parentID int, start, end time.Time) (int, error)
	GetStrategiesByStatus(ctx context.Context, status string) ([]storage.GeneratedStrategy, error)
	GetPaperPositionsClosedOn(ctx context.Context, date time.Time) ([]storage.PaperPosition, error)
	GetEvaluationsFiredOn(ctx context.Context, date time.Time) ([]storage.StrategyEvaluation, error)
	UpsertAttribution(ctx context.Context, attr storage.StrategyAttribution) error
	GetAttributionRange(ctx context.Context, from, to time.Time) ([]storage.StrategyAttribution, error)
	GetTradesByStrategy(ctx context.Context, strategyID int, limit int) ([]storage.StrategyTradeOutcome, error)
	LogOverfitAlert(ctx context.Context, strategyID int, trainWR, recentWR, divergence float64, action string) error
	GetOverfitAlerts(ctx context.Context, limit int) ([]storage.OverfitAlert, error)
}

// ControlsReader reads automation pause/enable state.
type ControlsReader interface {
	GetControls(ctx context.Context) (*storage.ComposerControls, error)
}

// AutoScheduler runs daily and weekly genetic generation cycles.
type AutoScheduler struct {
	genetic  *GeneticEngine
	composer *Composer
	promoter *Promoter
	store    AutoStorer
	controls ControlsReader
	log      zerolog.Logger
}

// NewAutoScheduler constructs an AutoScheduler.
func NewAutoScheduler(g *GeneticEngine, c *Composer, p *Promoter, store AutoStorer, controls ControlsReader, log zerolog.Logger) *AutoScheduler {
	return &AutoScheduler{genetic: g, composer: c, promoter: p, store: store, controls: controls, log: log}
}

// DailyRun runs at 16:10 IST weekdays to generate 2-3 children from top performers.
func (s *AutoScheduler) DailyRun(ctx context.Context) error {
	ctrls, err := s.controls.GetControls(ctx)
	if err != nil || !ctrls.AutoGenerationEnabled {
		s.log.Info().Msg("auto generation paused by operator")
		return nil
	}

	wStart, wEnd := weekBounds(time.Now().UTC())
	weekCount, weekCountErr := s.store.CountGenerationsInRange(ctx, wStart, wEnd)
	if weekCountErr != nil {
		s.log.Warn().Err(weekCountErr).Msg("count generations in range failed")
	}
	if weekCount >= s.genetic.maxPerWeek {
		s.log.Info().Int("count", weekCount).Msg("weekly generation budget reached")
		return nil
	}

	leaderboard, leaderboardErr := s.store.GetStrategyLeaderboard(ctx, time.Now().UTC().AddDate(0, 0, -30), 20)
	if leaderboardErr != nil {
		s.log.Warn().Err(leaderboardErr).Msg("get strategy leaderboard failed")
	}
	if len(leaderboard) < 2 {
		return nil
	}

	gen := storage.ComposerGeneration{Trigger: "daily"}
	toCreate := 2 + rand.Intn(2)
	for i := 0; i < toCreate && weekCount+gen.ChildrenCreated < s.genetic.maxPerWeek; i++ {
		s.createOneChild(ctx, leaderboard, &gen)
	}
	return s.store.LogGeneration(ctx, gen)
}

// WeeklyRun runs Sunday 17:00 IST to retire long-term losers and generate 5-10 new children.
func (s *AutoScheduler) WeeklyRun(ctx context.Context) error {
	ctrls, err := s.controls.GetControls(ctx)
	if err != nil || !ctrls.AutoGenerationEnabled {
		return nil
	}

	retired, retiredErr := s.retireLongTermLosers(ctx)
	if retiredErr != nil {
		s.log.Warn().Err(retiredErr).Msg("retire long term losers failed")
	}
	s.log.Info().Int("retired", retired).Msg("weekly cleanup done")

	leaderboard, leaderboardErr := s.store.GetStrategyLeaderboard(ctx, time.Now().UTC().AddDate(0, 0, -30), 20)
	if leaderboardErr != nil {
		s.log.Warn().Err(leaderboardErr).Msg("get strategy leaderboard failed")
	}
	if len(leaderboard) < 2 {
		return nil
	}

	wStart, wEnd := weekBounds(time.Now().UTC())
	weekCount, weekCountErr := s.store.CountGenerationsInRange(ctx, wStart, wEnd)
	if weekCountErr != nil {
		s.log.Warn().Err(weekCountErr).Msg("count generations in range failed")
	}

	gen := storage.ComposerGeneration{Trigger: "weekly"}
	target := 5 + rand.Intn(6)
	for i := 0; i < target && weekCount+gen.ChildrenCreated < s.genetic.maxPerWeek; i++ {
		s.createOneChild(ctx, leaderboard, &gen)
	}
	return s.store.LogGeneration(ctx, gen)
}

func (s *AutoScheduler) retireLongTermLosers(ctx context.Context) (int, error) {
	actives, err := s.store.GetActiveStrategies(ctx)
	if err != nil {
		return 0, err
	}
	end := time.Now().UTC()
	start := end.AddDate(0, 0, -30)
	retired := 0
	for _, st := range actives {
		perf, err := s.store.ComputeAndStorePerformance(ctx, st.ID, start, end)
		if err != nil || perf == nil {
			continue
		}
		if perf.PaperTrades >= 60 && perf.BaselineDelta < -0.08 {
			if err := s.store.UpdateStrategyStatus(ctx, st.ID, "retired", "weekly cleanup: >=60 trades with edge < -8%"); err == nil {
				retired++
				if s.promoter != nil {
					s.promoter.record(ctx, "composer_retired", st.ID, "weekly cleanup: >=60 trades with edge < -8%")
				}
			}
		}
	}
	return retired, nil
}

func (s *AutoScheduler) createOneChild(ctx context.Context, leaderboard []storage.StrategyPerformance, gen *storage.ComposerGeneration) *storage.GeneratedStrategy {
	gen.ParentsConsidered++
	useCrossover := len(leaderboard) >= 2 && rand.Float64() < s.genetic.crossoverProb

	var child StrategySpec
	var parentID int
	var err error

	if useCrossover {
		pA := weightedPick(leaderboard)
		pB := weightedPick(leaderboard)
		for tries := 0; tries < 5 && pB.StrategyID == pA.StrategyID; tries++ {
			pB = weightedPick(leaderboard)
		}
		specA, errA := s.loadSpec(ctx, pA.StrategyID)
		specB, errB := s.loadSpec(ctx, pB.StrategyID)
		if errA != nil || errB != nil {
			gen.ChildrenRejectedInvalid++
			return nil
		}
		child, err = s.genetic.Crossover(specA, specB, fitness(&pA), fitness(&pB))
		parentID = pA.StrategyID
	} else {
		p := weightedPick(leaderboard)
		pSpec, errP := s.loadSpec(ctx, p.StrategyID)
		if errP != nil {
			gen.ChildrenRejectedInvalid++
			return nil
		}
		child, err = s.genetic.Mutate(pSpec, fitness(&p))
		parentID = p.StrategyID
	}

	if err != nil {
		gen.ChildrenRejectedInvalid++
		return nil
	}

	if s.genetic.similarity != nil {
		isDup, matchID, sim, isDupErr := s.genetic.similarity.CheckDuplicate(ctx, child)
		if isDupErr != nil {
			s.log.Warn().Err(isDupErr).Msg("check duplicate failed")
		}
		if isDup {
			s.log.Info().Int("matches", matchID).Float64("similarity", sim).Str("name", child.Name).Msg("child rejected as duplicate")
			gen.ChildrenRejectedDup++
			return nil
		}
	}

	perParent, perParentErr := s.store.CountChildrenFromParentInRange(ctx, parentID, time.Now().UTC().AddDate(0, 0, -7), time.Now().UTC())
	if perParentErr != nil {
		s.log.Warn().Err(perParentErr).Msg("count children from parent in range failed")
	}
	if perParent >= s.genetic.maxPerParent {
		return nil
	}

	id, err := s.composer.Register(ctx, child, "composer", &parentID)
	if err != nil {
		gen.ChildrenRejectedInvalid++
		return nil
	}
	gen.ChildrenCreated++
	res, resErr := s.store.GetStrategyByID(ctx, id)
	if resErr != nil {
		s.log.Warn().Err(resErr).Msg("get strategy by id failed")
	}
	return res
}

func (s *AutoScheduler) loadSpec(ctx context.Context, strategyID int) (StrategySpec, error) {
	st, err := s.store.GetStrategyByID(ctx, strategyID)
	if err != nil || st == nil {
		return StrategySpec{}, err
	}
	var spec StrategySpec
	err = json.Unmarshal(st.Spec, &spec)
	return spec, err
}

func weightedPick(board []storage.StrategyPerformance) storage.StrategyPerformance {
	var total float64
	for i := range board {
		f := fitness(&board[i])
		if f <= 0 {
			f = 1.0
		}
		total += f
	}
	pick := rand.Float64() * total
	var acc float64
	for i := range board {
		f := fitness(&board[i])
		if f <= 0 {
			f = 1.0
		}
		acc += f
		if acc >= pick {
			return board[i]
		}
	}
	return board[0]
}

func weekBounds(t time.Time) (time.Time, time.Time) {
	wd := int(t.Weekday())
	if wd == 0 {
		wd = 7
	}
	start := time.Date(t.Year(), t.Month(), t.Day()-(wd-1), 0, 0, 0, 0, time.UTC)
	return start, start.AddDate(0, 0, 7)
}
