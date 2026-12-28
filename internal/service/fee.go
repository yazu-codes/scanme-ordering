package service

import (
	"context"
	"math"
	"time"

	"github.com/yazu-codes/scanme-ordering.git/internal/dto"
	"github.com/yazu-codes/scanme-ordering.git/internal/model"
	"github.com/yazu-codes/scanme-ordering.git/internal/repository"
)

const monthLayout = "2006-01"

type FeeService struct {
	Fees     *repository.FeeRepository
	Orders   *repository.OrderRepository
	Currency string
	Location *time.Location
}

// SetRate starts a rate in the given month. Months that are over can't change.
func (s *FeeService) SetRate(ctx context.Context, user User, req dto.SetFeeRequest) error {
	if req.MenuID < 0 {
		return invalid("menu_id", "unknown menu")
	}
	from, err := time.ParseInLocation(monthLayout, req.From, s.Location)
	if err != nil {
		return invalid("from", "from must look like 2026-12")
	}
	if thisMonth := time.Now().In(s.Location).Format(monthLayout); req.From < thisMonth {
		return invalid("from", "the fee of a month that is over can't be changed")
	}
	if from.After(time.Now().AddDate(1, 0, 0)) {
		return invalid("from", "from can be at most a year ahead")
	}

	rate := model.FeeRate{MenuID: req.MenuID, FromMonth: req.From, SetBy: user.ID, SetAt: time.Now()}
	if req.Percent == nil {
		if req.MenuID == 0 {
			return invalid("percent", "the default needs a percentage")
		}
	} else {
		points := math.Round(*req.Percent * 100)
		if points < 0 || points > 10000 || math.Abs(points-*req.Percent*100) > 1e-6 {
			return invalid("percent", "percent must be between 0 and 100, with at most two decimals")
		}
		bp := int64(points)
		rate.BasisPoints = &bp
	}
	return s.Fees.Set(ctx, rate)
}

// Report works out every place's fee for a month: its revenue in that month
// times its rate in that month. Empty means this month.
func (s *FeeService) Report(ctx context.Context, month string) (*dto.FeeReport, error) {
	now := time.Now().In(s.Location)
	if month == "" {
		month = now.Format(monthLayout)
	}
	start, err := time.ParseInLocation(monthLayout, month, s.Location)
	if err != nil {
		return nil, invalid("month", "month must look like 2026-12")
	}
	end := start.AddDate(0, 1, 0)

	revenue, err := s.Orders.RevenueByMenu(ctx, start, end, 0)
	if err != nil {
		return nil, err
	}
	rates, err := s.Fees.InMonth(ctx, month)
	if err != nil {
		return nil, err
	}
	next, err := s.Fees.After(ctx, month)
	if err != nil {
		return nil, err
	}

	var standard int64
	if bp := rates[0].BasisPoints; bp != nil {
		standard = *bp
	}
	report := &dto.FeeReport{
		Month: month, Closed: !now.Before(end), Currency: s.Currency,
		DefaultPercent: percent(standard), DefaultNext: nextFee(next, 0), Menus: []dto.MenuFee{},
	}
	add := func(m dto.MenuRevenue) {
		points, own := standard, false
		if bp := rates[m.MenuID].BasisPoints; bp != nil {
			points, own = *bp, true
		}
		fee := dto.MenuFee{
			MenuID: m.MenuID, MenuName: m.MenuName, Orders: m.Orders, TotalCents: m.TotalCents,
			Percent: percent(points), Own: own, Next: nextFee(next, m.MenuID),
			// Once on the month's total, so there are no rounding differences
			// between the orders. Half a cent rounds up.
			FeeCents: (m.TotalCents*points + 5000) / 10000,
		}
		report.Menus = append(report.Menus, fee)
		report.Orders += fee.Orders
		report.TotalCents += fee.TotalCents
		report.FeeCents += fee.FeeCents
	}

	seen := map[int64]bool{0: true}
	for _, m := range revenue {
		seen[m.MenuID] = true
		add(m)
	}
	// Places with their own rate but no orders this month.
	for id, rate := range rates {
		if !seen[id] && rate.BasisPoints != nil {
			seen[id] = true
			add(dto.MenuRevenue{MenuID: id})
		}
	}
	for id := range next {
		if !seen[id] {
			add(dto.MenuRevenue{MenuID: id})
		}
	}
	return report, nil
}

func percent(basisPoints int64) float64 { return float64(basisPoints) / 100 }

func nextFee(rates map[int64]model.FeeRate, menuID int64) *dto.NextFee {
	rate, ok := rates[menuID]
	if !ok {
		return nil
	}
	next := &dto.NextFee{From: rate.FromMonth}
	if rate.BasisPoints != nil {
		p := percent(*rate.BasisPoints)
		next.Percent = &p
	}
	return next
}
