package amcharts

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"github.com/sklinkert/at/internal/broker"
	"github.com/sklinkert/at/pkg/assert"
	"github.com/sklinkert/at/pkg/ohlc"
)

var noon = time.Date(2024, 1, 2, 12, 0, 0, 0, time.UTC)

func TestRenderChart_CountsThePositionsOpenedInACandle(t *testing.T) {
	c := NewChart("TEST")
	candle := ohlc.New("TEST", noon, time.Hour, false)
	candle.NewPrice(decimal.NewFromInt(100), noon)
	candle.NewPrice(decimal.NewFromInt(105), noon.Add(59*time.Minute))
	c.OnCandle(*candle) // still open, must not be shown
	candle.ForceClose()
	c.OnCandle(*candle)

	for _, minutes := range []int{-1, 0, 30, 59, 60} { // the candle ends with its last price after 59 minutes
		c.OnPosition(broker.Position{BuyPrice: decimal.NewFromInt(100), SellPrice: decimal.NewFromInt(100), BuyTime: noon.Add(time.Duration(minutes) * time.Minute)})
	}

	html, err := c.RenderChartToHTML()
	assert.NoError(t.Fatalf, err)
	assert.EqualInt(t, 1, strings.Count(html, `volume\":`))
	assert.True(t, strings.Contains(html, `volume\":2`))
	assert.True(t, strings.Contains(html, "2024-01-02 13:00")) // Berlin time
	assert.True(t, strings.Contains(html, "105.00000"))
}

func TestRenderEquityCurve_AddsUpTheResults(t *testing.T) {
	c := NewChart("TEST")
	for i, sellPrice := range []int64{110, 95, 120} {
		c.OnPosition(broker.Position{
			BuyPrice: decimal.NewFromInt(100), SellPrice: decimal.NewFromInt(sellPrice), BuyTime: noon.Add(time.Duration(i) * time.Hour), Size: 1,
		})
	}

	var html bytes.Buffer
	assert.NoError(t.Fatalf, c.RenderEquityCurve(&html))
	for _, balance := range []string{"10", "5", "25"} {
		assert.True(t, strings.Contains(html.String(), `TotalBalance\":`+balance+"}"))
	}
}
