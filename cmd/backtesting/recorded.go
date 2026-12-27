package main

import (
	"context"
	"fmt"
	"iter"
	"strings"
	"time"

	"github.com/sklinkert/at/internal/storage"
	"github.com/sklinkert/at/pkg/tick"
	"gorm.io/driver/postgres"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

// recordedPrices returns the ticks of the period, and the candles that the live bot
// already knew when the recording started.
func recordedPrices(ctx context.Context, database, instrument string, from, to time.Time) (iter.Seq2[tick.Tick, error], *storage.CandleRepository, error) {
	dialector := sqlite.Open(database)
	if strings.HasPrefix(database, "postgres://") {
		dialector = postgres.Open(database)
	}
	db, err := gorm.Open(dialector, &gorm.Config{})
	if err != nil {
		return nil, nil, err
	}

	ticks := storage.NewTickRepository(db).Find(ctx, instrument, from, to)
	for first, err := range ticks {
		if err != nil {
			return nil, nil, err
		}
		return ticks, storage.NewCandleRepository(db).Before(first.Datetime), nil
	}
	return nil, nil, fmt.Errorf("no prices of %s between %s and %s", instrument, from, to)
}
