package amcharts

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/shopspring/decimal"
	"github.com/sklinkert/at/internal/broker"
	"github.com/sklinkert/at/pkg/assert"
)

func TestHandler(t *testing.T) {
	c := NewChart("TEST")
	c.OnPosition(broker.Position{BuyPrice: decimal.NewFromInt(100), SellPrice: decimal.NewFromInt(107), BuyTime: noon, Size: 1})
	for path, want := range map[string]string{"/chart": "chart.data", "/equity": `TotalBalance\":7}`} {
		response := httptest.NewRecorder()
		c.handler().ServeHTTP(response, httptest.NewRequest("GET", path, nil))
		assert.EqualInt(t, 200, response.Code)
		assert.EqualStrings(t, "text/html", response.Header().Get("Content-Type"))
		assert.True(t, strings.Contains(response.Body.String(), want))
	}
}

func TestRenderChart_SortsThePositionsOfACandle(t *testing.T) {
	position := func(boughtAt, soldAt int) broker.Position {
		return broker.Position{BuyTime: noon.AddDate(0, 0, boughtAt), SellTime: noon.AddDate(0, 0, soldAt)}
	}
	positions := positionList{position(1, 3), position(1, 2), position(0, 9)}
	assert.True(t, positions.Less(2, 0))
	assert.False(t, positions.Less(0, 2))
	assert.True(t, positions.Less(1, 0)) // same start, sold earlier
	positions.Swap(0, 2)
	assert.EqualTime(t, noon, positions[0].BuyTime)
	assert.EqualInt(t, 3, positions.Len())
}

func TestStart_FailsWithoutAFreePort(t *testing.T) {
	for range 2 { // a second chart must not panic
		assert.ErrorIncludesMessage(t, "invalid port", NewChart("TEST", WithPort(-1)).Start())
	}
}
