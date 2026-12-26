package plotly

import (
	"bytes"
	"github.com/shopspring/decimal"
	"github.com/sklinkert/at/internal/broker"
	"github.com/sklinkert/at/internal/chart"
	"github.com/sklinkert/at/pkg/assert"
	"github.com/sklinkert/at/pkg/ohlc"
	"testing"
	"time"
)

func getCandlesLong(amount int) (candles []*ohlc.OHLC) {
	now := time.Now()
	for i := 0; i < amount; i++ {
		o := ohlc.New("test", now, time.Minute, false)
		o.NewPrice(decimal.NewFromFloat(float64(1)), o.Start)
		o.NewPrice(decimal.NewFromFloat(float64(2)), o.Start)
		o.ForceClose()
		candles = append(candles, o)
		now = now.Add(time.Minute)
	}
	return candles
}

func TestChart_RenderChart(t *testing.T) {
	var c chart.Chart
	var candles = getCandlesLong(5)

	c = NewChart()
	for _, candle := range candles {
		c.OnCandle(*candle)
	}

	position := broker.Position{
		PerformanceRecordID: 0,
		Size:                1,
		BuyPrice:            decimal.NewFromFloat(1.0),
		CandleBuyTime:       candles[0].Start,
		CandleSellTime:      candles[1].Start,
	}
	c.OnPosition(position)

	buf := new(bytes.Buffer)
	err := c.RenderChart(buf)
	assert.NoError(t, err)

	html, err := c.RenderChartToHTML()
	assert.NoError(t, err)
	assert.True(t, html != "")
}
