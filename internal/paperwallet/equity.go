package paperwallet

import (
	"math"
	"time"

	"github.com/sklinkert/at/internal/broker"
)

const (
	daysPerYear      = 365
	minDaysForSharpe = 30
)

// equityCurve follows the account value. Every calendar day counts, days without prices
// have a return of zero.
type equityCurve struct {
	peak, last               float64
	drawdown, drawdownFactor float64

	day              time.Time
	dayStart         float64
	days             int
	sum, sumOfSquare float64
}

func newEquityCurve(initial float64) equityCurve {
	return equityCurve{peak: initial, last: initial, dayStart: initial}
}

func (c *equityCurve) add(now time.Time, equity float64) {
	day := now.UTC().Truncate(24 * time.Hour)
	if c.day.IsZero() {
		c.day = day
	}
	if day.After(c.day) {
		c.closeDay()
		c.days += int(day.Sub(c.day)/(24*time.Hour)) - 1
		c.day = day
	}

	c.last = equity
	c.peak = max(c.peak, equity)
	c.drawdown = max(c.drawdown, c.peak-equity)
	if c.peak > 0 {
		c.drawdownFactor = max(c.drawdownFactor, (c.peak-equity)/c.peak)
	}
}

func (c *equityCurve) closeDay() {
	c.days++
	if c.dayStart > 0 {
		dailyReturn := c.last/c.dayStart - 1
		c.sum += dailyReturn
		c.sumOfSquare += dailyReturn * dailyReturn
	}
	c.dayStart = c.last
}

// sharpeRatio is annualized and assumes a risk-free rate of zero.
func (c equityCurve) sharpeRatio() *float64 {
	c.closeDay()
	if c.days < minDaysForSharpe {
		return nil
	}
	days := float64(c.days)
	mean := c.sum / days
	variance := (c.sumOfSquare - days*mean*mean) / (days - 1)
	if variance <= 0 {
		return nil
	}
	ratio := mean / math.Sqrt(variance) * math.Sqrt(daysPerYear)
	return &ratio
}

func (pw *Paperwallet) trackEquity() {
	equity := pw.balance.InexactFloat64()
	for _, position := range pw.openPositions {
		equity += position.PerformanceAbsolute(pw.currentTick.Bid, pw.currentTick.Ask)
	}
	pw.equity.add(pw.currentTick.Datetime, equity)
}

func (pw *Paperwallet) RiskFigures() broker.RiskFigures {
	pw.RLock()
	defer pw.RUnlock()

	return broker.RiskFigures{
		MaxDrawdown:          pw.equity.drawdown,
		MaxDrawdownInPercent: pw.equity.drawdownFactor * 100,
		SharpeRatio:          pw.equity.sharpeRatio(),
	}
}
