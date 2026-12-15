package composer

// IndicatorType classifies the data type of a market primitive.
type IndicatorType string

const (
	TypeFloat  IndicatorType = "float"
	TypeString IndicatorType = "string"
	TypeBool   IndicatorType = "bool"
)

// Primitive defines a curated market indicator available to StrategySpec rules.
type Primitive struct {
	Name        string        `json:"name"`
	Type        IndicatorType `json:"type"`
	Description string        `json:"description"`
	Range       [2]float64    `json:"range,omitempty"`
	Enum        []string      `json:"enum,omitempty"`
}

// Primitives is the curated registry of all indicators the Strategy Composer can reference.
var Primitives = []Primitive{
	// MTF
	{Name: "mtf_confluence", Type: TypeFloat, Description: "Multi-timeframe confluence score", Range: [2]float64{0.0, 1.0}},
	{Name: "mtf_direction", Type: TypeString, Description: "MTF consensus direction", Enum: []string{"bullish", "bearish", "neutral", "sideways"}},

	// Options
	{Name: "pcr_oi", Type: TypeFloat, Description: "Put-Call Ratio by OI", Range: [2]float64{0.3, 2.5}},
	{Name: "pcr_volume", Type: TypeFloat, Description: "Put-Call Ratio by volume", Range: [2]float64{0.3, 2.5}},
	{Name: "iv_percentile", Type: TypeFloat, Description: "IV percentile over 20d", Range: [2]float64{0.0, 100.0}},
	{Name: "options_oi_buildup", Type: TypeString, Description: "OI buildup classification", Enum: []string{"long_buildup", "short_buildup", "long_unwinding", "short_covering", "none"}},
	{Name: "max_pain_vs_spot", Type: TypeString, Description: "Max pain position relative to spot", Enum: []string{"above", "below", "near"}},

	// Trend
	{Name: "trend_direction", Type: TypeString, Description: "Market trend from Market Trend Agent", Enum: []string{"bullish", "bearish", "sideways"}},
	{Name: "vix_regime", Type: TypeString, Description: "VIX regime", Enum: []string{"calm", "normal", "elevated", "panic"}},
	{Name: "vix_value", Type: TypeFloat, Description: "Current India VIX level", Range: [2]float64{8.0, 50.0}},

	// Breadth / Analytics
	{Name: "market_breadth_ratio", Type: TypeFloat, Description: "Advances / declines ratio", Range: [2]float64{0.2, 5.0}},
	{Name: "breadth_thrust", Type: TypeBool, Description: "A>2x D and volume confirmation"},

	// Sentiment
	{Name: "sentiment_score", Type: TypeFloat, Description: "News sentiment -1 to 1", Range: [2]float64{-1.0, 1.0}},

	// Session
	{Name: "session", Type: TypeString, Description: "Current intraday session", Enum: []string{"opening", "morning", "midday", "afternoon", "closing"}},

	// Correlation
	{Name: "nifty_banknifty_corr", Type: TypeFloat, Description: "60d rolling correlation", Range: [2]float64{-1.0, 1.0}},
}

// GetPrimitive returns a Primitive by name.
func GetPrimitive(name string) (*Primitive, bool) {
	for i := range Primitives {
		if Primitives[i].Name == name {
			return &Primitives[i], true
		}
	}
	return nil, false
}
