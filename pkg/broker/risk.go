package broker

// RiskFigures describe the account value over time, including open positions.
type RiskFigures struct {
	MaxDrawdown          float64 // largest loss from a peak, in money
	MaxDrawdownInPercent float64
	SharpeRatio          *float64 // nil if the period is too short or the value never changed
}
