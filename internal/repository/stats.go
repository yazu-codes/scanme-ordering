package repository

import (
	"context"
	"time"

	"github.com/yazu-codes/scanme-ordering.git/internal/dto"
	"github.com/yazu-codes/scanme-ordering.git/internal/model"
	"gorm.io/gorm"
)

// Period is [From, To), for one menu or, with MenuID 0, for all of them.
type Period struct {
	From, To time.Time
	MenuID   int64
	Zone     string // for days and hours
}

func (r *OrderRepository) in(ctx context.Context, p Period) *gorm.DB {
	q := r.DB.WithContext(ctx).Model(&model.Order{}).Where("orders.created_at >= ? AND orders.created_at < ?", p.From, p.To)
	if p.MenuID != 0 {
		q = q.Where("orders.menu_id = ?", p.MenuID)
	}
	return q
}

func (r *OrderRepository) Totals(ctx context.Context, p Period) (dto.StatsTotals, error) {
	var t dto.StatsTotals
	err := r.in(ctx, p).Select(`COUNT(*) AS orders,
		COUNT(*) FILTER (WHERE status = 'pending') AS pending,
		COUNT(*) FILTER (WHERE status IN @accepted) AS accepted,
		COUNT(*) FILTER (WHERE status = 'rejected') AS rejected,
		COUNT(*) FILTER (WHERE status = 'cancelled') AS cancelled,
		COALESCE(SUM(total_cents) FILTER (WHERE status IN @accepted), 0) AS revenue_cents,
		COALESCE(ROUND(AVG(total_cents) FILTER (WHERE status IN @accepted)), 0)::bigint AS average_cents,
		ROUND(PERCENTILE_CONT(0.5) WITHIN GROUP (ORDER BY EXTRACT(EPOCH FROM decided_at - created_at))
			FILTER (WHERE decided_at IS NOT NULL))::bigint AS answer_seconds,
		ROUND(PERCENTILE_CONT(0.5) WITHIN GROUP (ORDER BY EXTRACT(EPOCH FROM progress_at - decided_at))
			FILTER (WHERE status = 'delivered'))::bigint AS delivery_seconds`,
		map[string]any{"accepted": model.Accepted}).Scan(&t).Error
	return t, err
}

func (r *OrderRepository) StatsByDay(ctx context.Context, p Period) ([]dto.StatsDay, error) {
	rows := []dto.StatsDay{}
	err := r.in(ctx, p).Select(`to_char(created_at AT TIME ZONE @zone, 'YYYY-MM-DD') AS day, COUNT(*) AS orders,
		COALESCE(SUM(total_cents) FILTER (WHERE status IN @accepted), 0) AS revenue_cents`,
		map[string]any{"zone": p.Zone, "accepted": model.Accepted}).Group("day").Scan(&rows).Error
	return rows, err
}

func (r *OrderRepository) StatsByType(ctx context.Context, p Period) ([]dto.StatsType, error) {
	rows := []dto.StatsType{}
	err := r.in(ctx, p).Select(`type, COUNT(*) AS orders,
		COALESCE(SUM(total_cents) FILTER (WHERE status IN @accepted), 0) AS revenue_cents`,
		map[string]any{"accepted": model.Accepted}).Group("type").Order("orders DESC, type").Scan(&rows).Error
	return rows, err
}

// CountBy counts orders by a part of their local time: "hour" (0-23) or
// "isodow" (1 is Monday).
func (r *OrderRepository) CountBy(ctx context.Context, p Period, part string) (map[int]int64, error) {
	var rows []struct {
		Part  int
		Count int64
	}
	err := r.in(ctx, p).Select("date_part(?, created_at AT TIME ZONE ?)::int AS part, COUNT(*) AS count", part, p.Zone).
		Group("part").Scan(&rows).Error
	counts := make(map[int]int64, len(rows))
	for _, row := range rows {
		counts[row.Part] = row.Count
	}
	return counts, err
}

func (r *OrderRepository) TopDishes(ctx context.Context, p Period, limit int) ([]dto.StatsDish, error) {
	rows := []dto.StatsDish{}
	err := r.in(ctx, p).Joins("JOIN order_items i ON i.order_id = orders.id").
		Where("orders.status IN ?", model.Accepted).
		// The newest names, in case something was renamed.
		Select(`(array_agg(i.name ORDER BY i.id DESC))[1] AS name,
			(array_agg(orders.menu_name ORDER BY i.id DESC))[1] AS menu_name,
			SUM(i.quantity) AS quantity, SUM(i.quantity * i.unit_cents) AS revenue_cents`).
		Group("orders.menu_id, i.menu_item_id").Order("quantity DESC, revenue_cents DESC, name").Limit(limit).Scan(&rows).Error
	return rows, err
}
