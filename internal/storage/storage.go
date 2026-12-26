// Package storage implements the trader's repositories on top of GORM.
package storage

import (
	"github.com/sklinkert/at/internal/broker"
	"github.com/sklinkert/at/internal/trader"
	"github.com/sklinkert/at/pkg/ohlc"
	"github.com/sklinkert/at/pkg/tick"
	"gorm.io/gorm"
)

// Migrate creates or updates all tables used by the repositories.
func Migrate(db *gorm.DB) error {
	return db.AutoMigrate(&ohlc.OHLC{}, &trader.PerformanceRecord{}, &tick.Tick{}, &broker.Position{})
}
