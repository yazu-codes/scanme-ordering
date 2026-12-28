package repository

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/yazu-codes/scanme-ordering.git/internal/dto"
	"github.com/yazu-codes/scanme-ordering.git/internal/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var ErrNotFound = errors.New("order not found")

type OrderRepository struct {
	DB *gorm.DB
}

// Create stores the order. When the same menu already has an order with this
// request id, that one is returned instead and created is false.
func (r *OrderRepository) Create(ctx context.Context, order *model.Order) (saved *model.Order, created bool, err error) {
	err = r.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		result := tx.Omit("Items").Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "menu_id"}, {Name: "request_id"}},
			DoNothing: true,
		}).Create(order)
		if result.Error != nil || result.RowsAffected == 0 {
			return result.Error
		}
		created = true
		for i := range order.Items {
			order.Items[i].OrderID = order.ID
		}
		return tx.Create(&order.Items).Error
	})
	if err != nil {
		return nil, false, err
	}
	if created {
		return order, true, nil
	}
	saved, err = r.ByRequestID(ctx, order.MenuID, order.RequestID)
	return saved, false, err
}

func (r *OrderRepository) ByRequestID(ctx context.Context, menuID int64, requestID uuid.UUID) (*model.Order, error) {
	return r.first(ctx, "menu_id = ? AND request_id = ?", menuID, requestID)
}

func (r *OrderRepository) ByPublicID(ctx context.Context, id uuid.UUID) (*model.Order, error) {
	return r.first(ctx, "public_id = ?", id)
}

func (r *OrderRepository) ByID(ctx context.Context, id int64) (*model.Order, error) {
	return r.first(ctx, "id = ?", id)
}

func (r *OrderRepository) first(ctx context.Context, where string, args ...any) (*model.Order, error) {
	var order model.Order
	err := r.DB.WithContext(ctx).Preload("Items", byID).Where(where, args...).First(&order).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &order, nil
}

func byID(db *gorm.DB) *gorm.DB { return db.Order("id") }

type Filter struct {
	MenuIDs  []int64        // nil means every menu
	Statuses []model.Status // empty means every status
	BeforeID int64
	Limit    int
}

// List returns orders, newest first.
func (r *OrderRepository) List(ctx context.Context, f Filter) ([]model.Order, error) {
	q := inMenus(r.DB.WithContext(ctx), f.MenuIDs)
	if len(f.Statuses) > 0 {
		q = q.Where("status IN ?", f.Statuses)
	}
	if f.BeforeID > 0 {
		q = q.Where("id < ?", f.BeforeID)
	}
	orders := []model.Order{}
	err := q.Preload("Items", byID).Order("id DESC").Limit(f.Limit).Find(&orders).Error
	return orders, err
}

func (r *OrderRepository) CountPending(ctx context.Context, menuIDs []int64) (int64, error) {
	var count int64
	err := inMenus(r.DB.WithContext(ctx).Model(&model.Order{}), menuIDs).
		Where("status = ?", model.StatusPending).Count(&count).Error
	return count, err
}

func inMenus(q *gorm.DB, menuIDs []int64) *gorm.DB {
	if menuIDs == nil {
		return q
	}
	return q.Where("menu_id IN ?", menuIDs)
}

// Move changes the order's status, but only when it still has one of the
// statuses it is expected to have. It returns false when somebody else was first.
func (r *OrderRepository) Move(ctx context.Context, id int64, from []model.Status, changes map[string]any) (bool, error) {
	result := r.DB.WithContext(ctx).Model(&model.Order{}).
		Where("id = ? AND status IN ?", id, from).Updates(changes)
	return result.RowsAffected == 1, result.Error
}

// RevenueByMenu and RevenueByDay add up the accepted orders placed in
// [from, to). Cancelled orders have another status, so they are left out.
func (r *OrderRepository) RevenueByMenu(ctx context.Context, from, to time.Time, menuID int64) ([]dto.MenuRevenue, error) {
	rows := []dto.MenuRevenue{}
	q := r.accepted(ctx, from, to)
	if menuID != 0 {
		q = q.Where("menu_id = ?", menuID)
	}
	err := q.
		// The newest name, in case the place was renamed.
		Select("menu_id, (array_agg(menu_name ORDER BY id DESC))[1] AS menu_name, COUNT(*) AS orders, SUM(total_cents) AS total_cents").
		Group("menu_id").Order("total_cents DESC, menu_id").Scan(&rows).Error
	return rows, err
}

func (r *OrderRepository) RevenueByDay(ctx context.Context, from, to time.Time, zone string) ([]dto.DayRevenue, error) {
	rows := []dto.DayRevenue{}
	err := r.accepted(ctx, from, to).
		Select("to_char(created_at AT TIME ZONE ?, 'YYYY-MM-DD') AS day, COUNT(*) AS orders, SUM(total_cents) AS total_cents", zone).
		Group("day").Order("day").Scan(&rows).Error
	return rows, err
}

func (r *OrderRepository) accepted(ctx context.Context, from, to time.Time) *gorm.DB {
	return r.DB.WithContext(ctx).Model(&model.Order{}).
		Where("status IN ? AND created_at >= ? AND created_at < ?", model.Accepted, from, to)
}
