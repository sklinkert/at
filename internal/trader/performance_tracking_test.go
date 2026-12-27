package trader

import (
	"github.com/shopspring/decimal"
	"github.com/sklinkert/at/internal/broker"
	"github.com/sklinkert/at/pkg/assert"
	"testing"
)

var lossPosition = broker.Position{
	BuyPrice:     decimal.NewFromFloat(2),
	SellPrice:    decimal.NewFromFloat(1),
	BuyDirection: broker.BuyDirectionLong,
}

var winPosition = broker.Position{
	BuyPrice:     decimal.NewFromFloat(1),
	SellPrice:    decimal.NewFromFloat(2),
	BuyDirection: broker.BuyDirectionLong,
}

func TestTrader_getMaxConsecutiveLossTrades(t *testing.T) {
	var tr = Trader{}
	var closedPositions = []broker.Position{
		winPosition,
		lossPosition,
		lossPosition,
		winPosition,
		winPosition,
		lossPosition,
	}
	assert.EqualInt(t, 2, int(tr.getMaxConsecutiveLossTrades(closedPositions)))
}

func TestTrader_getMaxConsecutiveLossTrades_ResetsAfterEveryWin(t *testing.T) {
	var tr = Trader{}
	var closedPositions = []broker.Position{
		lossPosition, lossPosition, winPosition,
		lossPosition, winPosition,
		lossPosition, lossPosition, winPosition,
	}
	assert.EqualInt(t, 2, int(tr.getMaxConsecutiveLossTrades(closedPositions)))
}
