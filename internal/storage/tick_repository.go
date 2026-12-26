package storage

import (
	"context"

	"github.com/sklinkert/at/internal/trader"
	"github.com/sklinkert/at/pkg/tick"
	"gorm.io/gorm"
)

var _ trader.TickRepository = (*TickRepository)(nil)

type TickRepository struct {
	db *gorm.DB
}

func NewTickRepository(db *gorm.DB) *TickRepository {
	return &TickRepository{db: db}
}

func (r *TickRepository) Create(ctx context.Context, t tick.Tick) error {
	return r.db.WithContext(ctx).Create(&t).Error
}
