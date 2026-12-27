package trader

import (
	"context"
	"time"

	"github.com/sklinkert/at/pkg/ohlc"
	"github.com/sklinkert/at/pkg/tick"
)

type CandleRepository interface {
	Create(ctx context.Context, candle ohlc.OHLC) error

	// FindLatest returns up to limit of the most recent candles, oldest first.
	FindLatest(ctx context.Context, instrument string, duration time.Duration, limit int) ([]ohlc.OHLC, error)
}

type TickRepository interface {
	Create(ctx context.Context, ticks []tick.Tick) error
}

type PerformanceRepository interface {
	// Create stores the record together with its closed positions and sets the record's ID.
	Create(ctx context.Context, record *PerformanceRecord) error
}
