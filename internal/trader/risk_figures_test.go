package trader

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/sklinkert/at/internal/broker"
	"github.com/sklinkert/at/pkg/assert"
)

type riskBroker struct {
	tradingBroker
	risk broker.RiskFigures
}

func (b *riskBroker) RiskFigures() broker.RiskFigures { return b.risk }

func TestProfitFactor(t *testing.T) {
	won, lost := closedPosition(long, 100, 130, 0, time.Hour), closedPosition(short, 100, 120, 0, time.Hour)
	assert.EqualFloat64(t, 1.5, *recordOf(t, won, lost).ProfitFactor)
	assert.EqualFloat64(t, 0, *recordOf(t, lost).ProfitFactor)
	assert.True(t, recordOf(t, won).ProfitFactor == nil)
}

func TestRiskFigures_UnknownForOtherBrokers(t *testing.T) {
	record := recordOf(t, closedPosition(long, 100, 130, 0, time.Hour))
	assert.True(t, record.MaxDrawdownInPercent == nil)
	assert.True(t, record.SharpeRatio == nil)
}

func TestSummary_ShowsRiskFigures(t *testing.T) {
	sharpe := 1.234
	for want, risk := range map[string]broker.RiskFigures{
		"Max drawdown: -12.50% -125.00|Sharpe ratio: 1.23|Profit factor: n/a": {MaxDrawdown: 125, MaxDrawdownInPercent: 12.5, SharpeRatio: &sharpe},
		"Sharpe ratio: n/a": {},
	} {
		b := &riskBroker{risk: risk}
		b.closedPositions = []broker.Position{closedPosition(long, 100, 130, 0, time.Hour)}
		tr := newTradingTrader(&b.tradingBroker, &tradingStrategy{duration: time.Minute})
		tr.broker = b

		var log bytes.Buffer
		previous := slog.Default()
		slog.SetDefault(slog.New(slog.NewTextHandler(&log, nil)))
		tr.Summary()
		slog.SetDefault(previous)
		for _, line := range strings.Split(want, "|") {
			if !strings.Contains(log.String(), line) {
				t.Errorf("%q is missing in:\n%s", line, log.String())
			}
		}
	}
}
