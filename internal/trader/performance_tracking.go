package trader

import (
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/shopspring/decimal"
	"github.com/sklinkert/at/internal/broker"
	"github.com/sklinkert/at/internal/helper"
)

type PerformanceRecord struct {
	ID                        uint
	CreatedAt                 time.Time
	UpdatedAt                 time.Time
	BacktestingID             string
	StrategyName              string
	Strategy                  string
	Instrument                string
	CandleDuration            time.Duration
	TargetInPips              float64
	StopLossInPips            float64
	PerformanceTrigger        float64
	TotalPerformanceInPips    float64
	AVGPerformanceInPips      float64
	MaxDrawdown               float64
	MaxDrawdownInPercent      *float64 // nil if the broker does not report it
	SharpeRatio               *float64
	ProfitFactor              *float64 // nil without losses
	MaxLossInPips             float64
	MaxLossInPercent          float64
	MaxWinInPercent           float64
	MaxWinInPips              float64
	TradesWinRationInPercent  float64
	Trades                    int
	TradesWin                 int
	TradesLoss                int
	TradesLossLong            int
	TradesLossShort           int
	TradesLong                int
	TradesShort               int
	MaxConsecutiveTradesLoss  uint
	MaxConcurrentPositions    int
	GitRev                    string
	Duration                  string
	FirstTrade                time.Time
	LastTrade                 time.Time
	AVGTradeDurationInSeconds float64
	TotalExposureInPercent    float64
	ChartHTML                 string
	BacktestingConfigJSON     string
	ClosedPositions           []broker.Position `gorm:"-"`
	TotalTimeInMarket         time.Duration
	AVGTimeInMarket           time.Duration
}

const pipsFactor = 10000.0

// timeInMarket returns how long at least one position was open, and its share of
// the time between the first purchase and the last sale.
func timeInMarket(closedPositions []broker.Position) (inMarket time.Duration, percent float64) {
	positions := slices.SortedFunc(slices.Values(closedPositions), func(a, b broker.Position) int {
		return a.BuyTime.Compare(b.BuyTime)
	})
	if len(positions) == 0 {
		return 0, 0
	}
	start := positions[0].BuyTime
	end := start
	for _, position := range positions {
		if !position.SellTime.After(end) {
			continue
		}
		if position.BuyTime.After(end) {
			inMarket += position.Duration()
		} else {
			inMarket += position.SellTime.Sub(end)
		}
		end = position.SellTime
	}
	if inMarket == 0 {
		return 0, 0
	}
	return inMarket, float64(inMarket) * 100 / float64(end.Sub(start))
}

func avgHoldingTime(closedPositions []broker.Position) time.Duration {
	var total time.Duration
	for _, position := range closedPositions {
		total += position.Duration()
	}
	return total / time.Duration(len(closedPositions))
}

type riskReporter interface {
	RiskFigures() broker.RiskFigures
}

// profitFactor is the sum of all profits divided by the sum of all losses.
func profitFactor(closedPositions []broker.Position) *float64 {
	var profits, losses float64
	for _, position := range closedPositions {
		if perf := position.PerformanceAbsolute(decimal.Zero, decimal.Zero); perf > 0 {
			profits += perf
		} else {
			losses -= perf
		}
	}
	if losses == 0 {
		return nil
	}
	factor := profits / losses
	return &factor
}

func formatFigure(value *float64) string {
	if value == nil {
		return "n/a"
	}
	return fmt.Sprintf("%.2f", *value)
}

func (tr *Trader) candleDuration() (duration time.Duration) {
	if len(tr.closedCandles) > 0 {
		return tr.closedCandles[0].Duration
	}
	return
}

func (tr *Trader) tradesCounter(closedPositions []broker.Position, direction broker.BuyDirection) int {
	var trades int
	for _, position := range closedPositions {
		if position.BuyDirection == direction {
			trades++
		}
	}
	return trades
}

func (tr *Trader) maxWinInPips(closedPositions []broker.Position) float64 {
	var maxWin float64
	for _, position := range closedPositions {
		perf := position.PerformanceAbsolute(decimal.Decimal{}, decimal.Decimal{})
		if perf > maxWin {
			maxWin = perf
		}
	}
	return maxWin * pipsFactor
}

func (tr *Trader) maxWinInPercent(closedPositions []broker.Position) float64 {
	var maxWin float64
	for _, position := range closedPositions {
		perf := position.PerformanceInPercentage(decimal.Decimal{}, decimal.Decimal{})
		if perf > maxWin {
			maxWin = perf
		}
	}
	return maxWin
}

func (tr *Trader) maxLossInPips(closedPositions []broker.Position) float64 {
	var maxLoss float64
	for _, position := range closedPositions {
		perf := position.PerformanceAbsolute(decimal.Decimal{}, decimal.Decimal{})
		if perf < maxLoss {
			maxLoss = perf
		}
	}
	return maxLoss * pipsFactor
}

func (tr *Trader) maxLossInPercent(closedPositions []broker.Position) float64 {
	var maxLoss float64
	for _, position := range closedPositions {
		perf := position.PerformanceInPercentage(decimal.Decimal{}, decimal.Decimal{})
		if perf < maxLoss {
			maxLoss = perf
		}
	}
	return maxLoss
}

func (tr *Trader) tradesLossCounter(closedPositions []broker.Position, direction broker.BuyDirection) int {
	var trades int
	for _, position := range closedPositions {
		if position.BuyDirection == direction {
			perf := position.PerformanceInPercentage(decimal.Decimal{}, decimal.Decimal{})
			if perf < 0 {
				trades++
			}
		}
	}
	return trades
}

func (tr *Trader) tradesWinCounter(closedPositions []broker.Position, direction broker.BuyDirection) int {
	var trades int
	for _, position := range closedPositions {
		if position.BuyDirection == direction {
			perf := position.PerformanceInPercentage(decimal.Decimal{}, decimal.Decimal{})
			if perf >= 0 {
				trades++
			}
		}
	}
	return trades
}

func (tr *Trader) getMaxConsecutiveLossTrades(closedPositions []broker.Position) uint {
	var maxConsecutiveTradesLoss, currentTradesLoss uint
	for _, position := range closedPositions {
		perf := position.PerformanceInPercentage(decimal.Decimal{}, decimal.Decimal{})
		if perf < 0 {
			currentTradesLoss++
			maxConsecutiveTradesLoss = max(maxConsecutiveTradesLoss, currentTradesLoss)
		} else {
			currentTradesLoss = 0
		}
	}
	return maxConsecutiveTradesLoss
}

func (tr *Trader) totalPerfInPips(closedPositions []broker.Position) decimal.Decimal {
	var totalPerfInPips decimal.Decimal
	for _, position := range closedPositions {
		perf := helper.Cent2Pips(decimal.NewFromFloat(position.PerformanceAbsolute(decimal.Decimal{}, decimal.Decimal{})))
		totalPerfInPips = totalPerfInPips.Add(perf)
	}
	return totalPerfInPips
}

func (tr *Trader) GetPerformanceRecord(chartHTML string) (*PerformanceRecord, error) {
	closedPositions, err := tr.GetClosedPositions()
	if err != nil {
		return nil, fmt.Errorf("unable to get closed positions: %w", err)
	}

	if len(closedPositions) == 0 {
		return nil, errors.New("no positions")
	}

	var totalPerfInPips = tr.totalPerfInPips(closedPositions)
	avgPerfInPips := totalPerfInPips.Div(decimal.NewFromFloat(float64(len(closedPositions))))
	avgPerfInPipsFloat, _ := avgPerfInPips.Float64()
	totalPerfInPipsFloat, _ := totalPerfInPips.Float64()

	perf := &PerformanceRecord{
		BacktestingID:             tr.ID(),
		Instrument:                tr.Instrument,
		StrategyName:              tr.strategy.Name(),
		Strategy:                  tr.strategy.String(),
		CandleDuration:            tr.candleDuration(),
		ChartHTML:                 chartHTML,
		TotalPerformanceInPips:    totalPerfInPipsFloat,
		AVGPerformanceInPips:      avgPerfInPipsFloat,
		Trades:                    len(closedPositions),
		TradesWin:                 tr.tradesWinCounter(closedPositions, broker.BuyDirectionLong) + tr.tradesWinCounter(closedPositions, broker.BuyDirectionShort),
		TradesLoss:                tr.tradesLossCounter(closedPositions, broker.BuyDirectionLong) + tr.tradesLossCounter(closedPositions, broker.BuyDirectionShort),
		TradesLong:                tr.tradesCounter(closedPositions, broker.BuyDirectionLong),
		TradesShort:               tr.tradesCounter(closedPositions, broker.BuyDirectionShort),
		TradesLossLong:            tr.tradesLossCounter(closedPositions, broker.BuyDirectionLong),
		TradesLossShort:           tr.tradesLossCounter(closedPositions, broker.BuyDirectionShort),
		MaxLossInPips:             tr.maxLossInPips(closedPositions),
		MaxLossInPercent:          tr.maxLossInPercent(closedPositions),
		MaxWinInPercent:           tr.maxWinInPercent(closedPositions),
		MaxWinInPips:              tr.maxWinInPips(closedPositions),
		ProfitFactor:              profitFactor(closedPositions),
		MaxConcurrentPositions:    tr.maxConcurrentPositions,
		GitRev:                    tr.gitRev,
		FirstTrade:                closedPositions[0].BuyTime,
		LastTrade:                 closedPositions[len(closedPositions)-1].BuyTime,
		Duration:                  time.Since(tr.StartTime).String(),
		MaxConsecutiveTradesLoss:  tr.getMaxConsecutiveLossTrades(closedPositions),
		ClosedPositions:           closedPositions,
		AVGTimeInMarket:           avgHoldingTime(closedPositions),
		AVGTradeDurationInSeconds: avgHoldingTime(closedPositions).Seconds(),
	}
	perf.TradesWinRationInPercent = float64(perf.TradesWin) * 100 / float64(perf.Trades)
	perf.TotalTimeInMarket, perf.TotalExposureInPercent = timeInMarket(closedPositions)
	if reporter, ok := tr.broker.(riskReporter); ok {
		risk := reporter.RiskFigures()
		perf.MaxDrawdown, perf.MaxDrawdownInPercent, perf.SharpeRatio = risk.MaxDrawdown, &risk.MaxDrawdownInPercent, risk.SharpeRatio
	}

	if (perf.TradesWin + perf.TradesLoss) != perf.Trades {
		return nil, fmt.Errorf("TradesWin(%d) + TradesLoss(%d) != Trades(%d)", perf.TradesWin, perf.TradesLoss, perf.Trades)
	}
	if (perf.TradesLong + perf.TradesShort) != perf.Trades {
		return nil, fmt.Errorf("TradesLong(%d) + TradesShort(%d) != Trades(%d)", perf.TradesLong, perf.TradesShort, perf.Trades)
	}

	return perf, nil
}

func (tr *Trader) Summary() {
	pr, err := tr.GetPerformanceRecord("")
	if err != nil {
		slog.Error("Cannot get performance record", "error", err)
		return
	}

	slog.Info(fmt.Sprintf("%25s: %s", "Instrument", pr.Instrument))
	slog.Info(fmt.Sprintf("%25s: %s", "Strategy", pr.Strategy))
	slog.Info(fmt.Sprintf("%25s: %s", "Candle duration", pr.CandleDuration))
	slog.Info(fmt.Sprintf("%25s: %s -> %s", "Period", pr.FirstTrade.Format("02.01.2006"), pr.LastTrade.Format("02.01.2006")))
	slog.Info(fmt.Sprintf("%25s: %d (%d long, %d short)", "Total positions", pr.Trades, pr.TradesLong, pr.TradesShort))
	slog.Info(fmt.Sprintf("%25s: %s (%.2f%%)", "Total time in market", pr.TotalTimeInMarket, pr.TotalExposureInPercent))
	slog.Info(fmt.Sprintf("%25s: %s", "AVG time in market", pr.AVGTimeInMarket))
	slog.Info(fmt.Sprintf("%25s: %d (%.2f%%)", "Profit positions", pr.TradesWin, pr.TradesWinRationInPercent))
	slog.Info(fmt.Sprintf("%25s: %d", "Loss positions", pr.TradesLoss))
	slog.Info(fmt.Sprintf("%25s: %d", "Loss positions long", pr.TradesLossLong))
	slog.Info(fmt.Sprintf("%25s: %d", "Loss positions short", pr.TradesLossShort))
	slog.Info(fmt.Sprintf("%25s: %.2f%% %.2f (%.2f pips)", "Max win", pr.MaxWinInPercent, pr.MaxWinInPips/pipsFactor, pr.MaxWinInPips))
	slog.Info(fmt.Sprintf("%25s: %.2f%% %.2f (%.2f pips)", "Max loss", pr.MaxLossInPercent, pr.MaxLossInPips/pipsFactor, pr.MaxLossInPips))
	slog.Info(fmt.Sprintf("%25s: %.2f (%.2f pips)", "Total performance", pr.TotalPerformanceInPips/pipsFactor, pr.TotalPerformanceInPips))
	slog.Info(fmt.Sprintf("%25s: %.2f (%.2f pips)", "AVG Performance", pr.AVGPerformanceInPips/pipsFactor, pr.AVGPerformanceInPips))
	if pr.MaxDrawdownInPercent != nil {
		slog.Info(fmt.Sprintf("%25s: %.2f%% %.2f", "Max drawdown", -*pr.MaxDrawdownInPercent, -pr.MaxDrawdown))
		slog.Info(fmt.Sprintf("%25s: %s", "Sharpe ratio", formatFigure(pr.SharpeRatio)))
	}
	slog.Info(fmt.Sprintf("%25s: %s", "Profit factor", formatFigure(pr.ProfitFactor)))
}

func (tr *Trader) SavePerformanceRecord(chartHTML string) error {
	if tr.performanceRepository == nil {
		return errors.New("no performance repository configured")
	}

	performanceRecord, err := tr.GetPerformanceRecord(chartHTML)
	if err != nil {
		return err
	}

	return tr.performanceRepository.Create(tr.ctx, performanceRecord)
}
