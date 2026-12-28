package repository

import (
	"context"

	"github.com/yazu-codes/scanme-ordering.git/internal/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type FeeRepository struct {
	DB *gorm.DB
}

// Set stores a rate, replacing the one the menu already has from that month.
func (r *FeeRepository) Set(ctx context.Context, rate model.FeeRate) error {
	return r.DB.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "menu_id"}, {Name: "from_month"}},
		DoUpdates: clause.AssignmentColumns([]string{"basis_points", "set_by", "set_at"}),
	}).Create(&rate).Error
}

// InMonth returns the newest rate of every menu that has started by the month.
func (r *FeeRepository) InMonth(ctx context.Context, month string) (map[int64]model.FeeRate, error) {
	return r.byMenu(r.DB.WithContext(ctx).
		Select("DISTINCT ON (menu_id) *").Where("from_month <= ?", month).Order("menu_id, from_month DESC"))
}

// After returns the first rate of every menu that starts after the month.
func (r *FeeRepository) After(ctx context.Context, month string) (map[int64]model.FeeRate, error) {
	return r.byMenu(r.DB.WithContext(ctx).
		Select("DISTINCT ON (menu_id) *").Where("from_month > ?", month).Order("menu_id, from_month"))
}

func (r *FeeRepository) byMenu(q *gorm.DB) (map[int64]model.FeeRate, error) {
	var rates []model.FeeRate
	if err := q.Find(&rates).Error; err != nil {
		return nil, err
	}
	byMenu := make(map[int64]model.FeeRate, len(rates))
	for _, rate := range rates {
		byMenu[rate.MenuID] = rate
	}
	return byMenu, nil
}
