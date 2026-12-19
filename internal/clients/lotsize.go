package clients

import (
	"context"
	"strings"
	"sync/atomic"

	"github.com/rs/zerolog/log"
)

// FallbackLotSize is the single place that knows contract lot sizes without the scrip master:
// NIFTY 65 and BANKNIFTY 30 (the NSE lot sizes in force in December 2026). Anything else is
// treated as NIFTY. Prefer ResolveLotSize, which asks the scrip master first.
func FallbackLotSize(symbol string) int {
	if strings.EqualFold(strings.TrimSpace(symbol), "BANKNIFTY") {
		return 30
	}
	return 65
}

var lotSizeMaster atomic.Pointer[NFOMaster]

// SetLotSizeMaster registers the scrip master ResolveLotSize consults first.
func SetLotSizeMaster(m *NFOMaster) {
	lotSizeMaster.Store(m)
}

// ResolveLotSize fills a missing lot size: the scrip master's value when it has one, else
// FallbackLotSize. Either way it logs a warning, because a missing lot size upstream is a bug.
func ResolveLotSize(ctx context.Context, symbol, where string) int {
	if m := lotSizeMaster.Load(); m != nil {
		if lot := m.LotSize(ctx, symbol); lot > 0 {
			log.Warn().Str("symbol", symbol).Str("where", where).Int("lot_size", lot).
				Msg("lot size missing; taken from the scrip master")
			return lot
		}
	}
	lot := FallbackLotSize(symbol)
	log.Warn().Str("symbol", symbol).Str("where", where).Int("lot_size", lot).
		Msg("lot size missing and scrip master has none; using the fallback lot size")
	return lot
}
