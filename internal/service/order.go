package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/yazu-codes/scanme-ordering.git/internal/dto"
	"github.com/yazu-codes/scanme-ordering.git/internal/menus"
	"github.com/yazu-codes/scanme-ordering.git/internal/model"
	"github.com/yazu-codes/scanme-ordering.git/internal/repository"
)

const (
	maxLines    = 50
	maxQuantity = 50
	maxNote     = 500
	maxPageSize = 200
	maxDays     = 366
)

// User is the logged in person, from their token.
type User struct {
	ID      uint
	Admin   bool
	MenuIDs []int64
}

func (u User) canAccess(menuID int64) bool {
	return u.Admin || slices.Contains(u.MenuIDs, menuID)
}

type OrderService struct {
	Orders   *repository.OrderRepository
	Menus    *menus.Client
	Currency string
	Location *time.Location
	Now      func() time.Time // the clock for ordering hours; nil is the real one
}

// Place creates an order. created is false when this request was already
// handled and the earlier order is returned.
func (s *OrderService) Place(ctx context.Context, req dto.CreateOrderRequest) (order *model.Order, created bool, err error) {
	trim(&req)
	if err := validate(req); err != nil {
		return nil, false, err
	}

	menu, err := s.Menus.Get(ctx, req.Menu)
	if errors.Is(err, menus.ErrNotFound) {
		return nil, false, ErrMenuNotFound
	}
	if err != nil {
		slog.Error("loading menu failed", "menu", req.Menu, "error", err)
		return nil, false, ErrMenuService
	}

	// A retry of an order that went through is still that order, even if the
	// menu has changed since.
	earlier, err := s.Orders.ByRequestID(ctx, menu.ID, req.RequestID)
	if err == nil {
		return earlier, false, nil
	}
	if !errors.Is(err, repository.ErrNotFound) {
		return nil, false, err
	}

	if !slices.Contains(menu.OrderTypes, string(req.Type)) {
		return nil, false, &Error{
			Status: http.StatusConflict, Code: "order_type_unavailable",
			Message: "this place doesn't accept this kind of order",
			Details: map[string]any{"order_types": append([]string{}, menu.OrderTypes...)},
		}
	}

	if err := s.checkHours(menu.OrderHours[string(req.Type)]); err != nil {
		return nil, false, err
	}

	items, total, err := price(menu, req.Items)
	if err != nil {
		return nil, false, err
	}
	if total != *req.ExpectedTotalCents {
		return nil, false, &Error{
			Status: http.StatusConflict, Code: "price_changed",
			Message: "prices have changed, please check the new total",
			Details: map[string]any{"total_cents": total},
		}
	}

	order = &model.Order{
		PublicID:        uuid.New(),
		RequestID:       req.RequestID,
		MenuID:          menu.ID,
		MenuName:        menu.Name,
		MenuURLName:     req.Menu,
		Type:            req.Type,
		Status:          model.StatusPending,
		CustomerName:    req.Customer.Name,
		CustomerPhone:   req.Customer.Phone,
		CustomerTable:   req.Customer.Table,
		CustomerRoom:    req.Customer.Room,
		CustomerAddress: req.Customer.Address,
		CustomerNote:    req.Customer.Note,
		CustomerLat:     req.Customer.Lat,
		CustomerLng:     req.Customer.Lng,
		Items:           items,
		TotalCents:      total,
		Currency:        s.Currency,
	}
	return s.Orders.Create(ctx, order)
}

// checkHours refuses orders outside the place's hours. The menu page hides
// ordering then, but only this counts: a page can be old or a clock wrong.
func (s *OrderService) checkHours(hours menus.Hours) error {
	now := time.Now
	if s.Now != nil {
		now = s.Now
	}
	at := now().In(s.Location)
	if hours.OpenAt(at) {
		return nil
	}
	details := map[string]any{}
	if next, ok := hours.NextOpening(at); ok {
		details["opens_at"] = next.Format(time.RFC3339)
	}
	return &Error{
		Status: http.StatusConflict, Code: "ordering_closed",
		Message: "this place doesn't take this kind of order at this time",
		Details: details,
	}
}

// price looks every item up on the menu. The browser's prices are never used.
func price(menu *menus.Menu, lines []dto.RequestItem) ([]model.OrderItem, int64, error) {
	items := make([]model.OrderItem, 0, len(lines))
	missing := []int64{}
	var total int64
	for _, line := range lines {
		dish, ok := menu.Items[line.ItemID]
		// Dishes without a price (or "ask the staff") can't be ordered online.
		if !ok || dish.Cents <= 0 {
			missing = append(missing, line.ItemID)
			continue
		}
		total += dish.Cents * int64(line.Quantity)
		items = append(items, model.OrderItem{
			MenuItemID: line.ItemID, Name: dish.Name, UnitCents: dish.Cents, Quantity: line.Quantity, Note: line.Note,
		})
	}
	if len(missing) > 0 {
		return nil, 0, &Error{
			Status: http.StatusConflict, Code: "items_unavailable",
			Message: "some dishes can't be ordered any more",
			Details: map[string]any{"item_ids": missing},
		}
	}
	return items, total, nil
}

func trim(req *dto.CreateOrderRequest) {
	c := &req.Customer
	for _, s := range []*string{&req.Menu, &c.Name, &c.Phone, &c.Table, &c.Room, &c.Address, &c.Note} {
		*s = strings.TrimSpace(*s)
	}
	for i := range req.Items {
		req.Items[i].Note = strings.TrimSpace(req.Items[i].Note)
	}
	// Keep only the place that belongs to this kind of order.
	if req.Type != model.TypeTable {
		c.Table = ""
	}
	if req.Type != model.TypeRoom {
		c.Room = ""
	}
	if req.Type != model.TypeDelivery {
		c.Address = ""
		c.Lat, c.Lng = nil, nil
	}
}

// ValidPoint accepts a point on the map, or none at all.
func ValidPoint(lat, lng *float64) bool {
	if lat == nil || lng == nil {
		return lat == nil && lng == nil
	}
	return *lat >= -90 && *lat <= 90 && *lng >= -180 && *lng <= 180
}

func validate(req dto.CreateOrderRequest) error {
	c := req.Customer
	if req.RequestID == uuid.Nil {
		return invalid("request_id", "request_id must be a new uuid for every order")
	}
	if req.Menu == "" {
		return invalid("menu", "menu is required")
	}

	type field struct {
		name, value string
		max         int
		required    bool
	}
	delivery := req.Type == model.TypeDelivery
	switch req.Type {
	case model.TypeTable, model.TypeRoom, model.TypeDelivery:
	default:
		return invalid("type", "type must be table, room or delivery")
	}
	for _, f := range []field{
		{"customer.name", c.Name, 100, delivery},
		{"customer.phone", c.Phone, 30, delivery},
		{"customer.table", c.Table, 30, req.Type == model.TypeTable},
		{"customer.room", c.Room, 30, req.Type == model.TypeRoom},
		{"customer.address", c.Address, 300, delivery},
		{"customer.note", c.Note, maxNote, false},
	} {
		if f.required && f.value == "" {
			return invalid(f.name, f.name+" is required")
		}
		if err := checkText(f.name, f.value, f.max); err != nil {
			return err
		}
	}
	if delivery && countDigits(c.Phone) < 6 {
		return invalid("customer.phone", "customer.phone doesn't look like a phone number")
	}

	if !ValidPoint(c.Lat, c.Lng) {
		return invalid("customer.lat", "customer.lat and customer.lng must be a point on the map")
	}

	if len(req.Items) == 0 {
		return invalid("items", "the order is empty")
	}
	if len(req.Items) > maxLines {
		return invalid("items", fmt.Sprintf("an order can have at most %d lines", maxLines))
	}
	for i, it := range req.Items {
		name := fmt.Sprintf("items[%d]", i)
		if it.Quantity < 1 || it.Quantity > maxQuantity {
			return invalid(name+".quantity", fmt.Sprintf("quantity must be between 1 and %d", maxQuantity))
		}
		if err := checkText(name+".note", it.Note, 200); err != nil {
			return err
		}
	}
	if req.ExpectedTotalCents == nil {
		return invalid("expected_total_cents", "expected_total_cents is required")
	}
	return nil
}

func checkText(name, value string, max int) error {
	if utf8.RuneCountInString(value) > max {
		return invalid(name, fmt.Sprintf("%s can have at most %d characters", name, max))
	}
	// Postgres can't store NUL characters.
	if strings.ContainsRune(value, 0) {
		return invalid(name, name+" contains invalid characters")
	}
	return nil
}

func countDigits(s string) (n int) {
	for _, r := range s {
		if r >= '0' && r <= '9' {
			n++
		}
	}
	return n
}

func (s *OrderService) Public(ctx context.Context, id uuid.UUID) (*model.Order, error) {
	order, err := s.Orders.ByPublicID(ctx, id)
	if errors.Is(err, repository.ErrNotFound) {
		return nil, ErrOrderNotFound
	}
	return order, err
}

// List returns the orders of one menu, or of every menu the user has when
// menuID is 0.
func (s *OrderService) List(ctx context.Context, user User, menuID int64, f repository.Filter) (*dto.OrderList, error) {
	switch {
	case menuID != 0:
		if !user.canAccess(menuID) {
			return nil, ErrNoMenuAccess
		}
		f.MenuIDs = []int64{menuID}
	case !user.Admin:
		// Never nil: that would mean every menu.
		f.MenuIDs = append([]int64{}, user.MenuIDs...)
	}
	for _, status := range f.Statuses {
		if !status.Valid() {
			return nil, invalid("status", "unknown status")
		}
	}
	if f.Limit < 1 || f.Limit > maxPageSize {
		f.Limit = 50
	}

	orders, err := s.Orders.List(ctx, f)
	if err != nil {
		return nil, err
	}
	pending, err := s.Orders.CountPending(ctx, f.MenuIDs)
	if err != nil {
		return nil, err
	}
	return &dto.OrderList{Orders: orders, PendingCount: pending}, nil
}

// Decide confirms or rejects a pending order. The note is shown to the guest.
func (s *OrderService) Decide(ctx context.Context, user User, id int64, decision model.Status, note string) (*model.Order, error) {
	return s.move(ctx, user, id, []model.Status{model.StatusPending}, note, map[string]any{
		"status": decision, "decided_at": time.Now(), "decided_by": user.ID,
	})
}

// Progress sets how far an accepted order is. Any step can be chosen, also an
// earlier one, so a wrong tap can be put right.
func (s *OrderService) Progress(ctx context.Context, user User, id int64, status model.Status) (*model.Order, error) {
	if !status.Accepted() {
		return nil, invalid("status", "status must be confirmed, preparing, picked_up or delivered")
	}
	return s.move(ctx, user, id, model.Accepted, "", map[string]any{
		"status": status, "progress_at": time.Now(), "progress_by": user.ID,
	})
}

// Cancel takes back an accepted order, which also takes it out of the revenue.
func (s *OrderService) Cancel(ctx context.Context, user User, id int64, note string) (*model.Order, error) {
	return s.move(ctx, user, id, model.Accepted, note, map[string]any{
		"status": model.StatusCancelled, "cancelled_at": time.Now(), "cancelled_by": user.ID,
	})
}

func (s *OrderService) move(ctx context.Context, user User, id int64, from []model.Status, note string, changes map[string]any) (*model.Order, error) {
	note = strings.TrimSpace(note)
	if err := checkText("note", note, maxNote); err != nil {
		return nil, err
	}
	order, err := s.Orders.ByID(ctx, id)
	// An order of somebody else's menu looks the same as one that doesn't exist.
	if errors.Is(err, repository.ErrNotFound) || (err == nil && !user.canAccess(order.MenuID)) {
		return nil, ErrOrderNotFound
	}
	if err != nil {
		return nil, err
	}

	if note != "" {
		changes["owner_note"] = note
	}
	moved, err := s.Orders.Move(ctx, id, from, changes)
	if err != nil {
		return nil, err
	}
	order, err = s.Orders.ByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if !moved {
		return nil, &Error{
			Status: http.StatusConflict, Code: "wrong_status",
			Message: fmt.Sprintf("this order is already %s", order.Status),
			Details: map[string]any{"status": order.Status},
		}
	}
	return order, nil
}

// period reads two days, both included. Empty dates mean this month so far.
func (s *OrderService) period(from, to string) (start, end time.Time, err error) {
	now := time.Now().In(s.Location)
	start = time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, s.Location)
	end = time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, s.Location)
	for _, d := range []struct {
		name, value string
		target      *time.Time
	}{{"from", from, &start}, {"to", to, &end}} {
		if d.value == "" {
			continue
		}
		day, err := time.ParseInLocation(time.DateOnly, d.value, s.Location)
		if err != nil {
			return start, end, invalid(d.name, d.name+" must look like 2026-12-31")
		}
		*d.target = day
	}
	if end.Before(start) {
		return start, end, invalid("to", "to can't be before from")
	}
	if end.After(start.AddDate(0, 0, maxDays)) {
		return start, end, invalid("to", "the period can be at most a year")
	}
	return start, end, nil
}

// Revenue adds up the accepted orders placed from one day to another, both
// included. Empty dates mean this month so far.
func (s *OrderService) Revenue(ctx context.Context, from, to string) (*dto.Revenue, error) {
	start, end, err := s.period(from, to)
	if err != nil {
		return nil, err
	}

	until := end.AddDate(0, 0, 1)
	byMenu, err := s.Orders.RevenueByMenu(ctx, start, until, 0)
	if err != nil {
		return nil, err
	}
	byDay, err := s.Orders.RevenueByDay(ctx, start, until, s.Location.String())
	if err != nil {
		return nil, err
	}
	report := &dto.Revenue{
		From: start.Format(time.DateOnly), To: end.Format(time.DateOnly),
		Currency: s.Currency, ByMenu: byMenu, ByDay: byDay,
	}
	for _, m := range byMenu {
		report.Orders += m.Orders
		report.TotalCents += m.TotalCents
	}
	return report, nil
}

// Stats describes the orders of a period, of one menu or, with menuID 0, of all.
func (s *OrderService) Stats(ctx context.Context, from, to string, menuID int64) (*dto.Stats, error) {
	start, end, err := s.period(from, to)
	if err != nil {
		return nil, err
	}
	days := 0
	for d := start; !d.After(end); d = d.AddDate(0, 0, 1) {
		days++
	}
	now := repository.Period{From: start, To: end.AddDate(0, 0, 1), MenuID: menuID, Zone: s.Location.String()}
	before := now
	before.From, before.To = start.AddDate(0, 0, -days), start

	st := &dto.Stats{
		From: start.Format(time.DateOnly), To: end.Format(time.DateOnly), Currency: s.Currency,
		ByHour: make([]int64, 24), ByWeekday: make([]int64, 7),
	}
	if st.Totals, err = s.Orders.Totals(ctx, now); err != nil {
		return nil, err
	}
	if st.Previous, err = s.Orders.Totals(ctx, before); err != nil {
		return nil, err
	}
	if st.ByType, err = s.Orders.StatsByType(ctx, now); err != nil {
		return nil, err
	}
	if st.TopDishes, err = s.Orders.TopDishes(ctx, now, 10); err != nil {
		return nil, err
	}
	if st.ByMenu, err = s.Orders.RevenueByMenu(ctx, now.From, now.To, menuID); err != nil {
		return nil, err
	}

	hours, err := s.Orders.CountBy(ctx, now, "hour")
	if err != nil {
		return nil, err
	}
	weekdays, err := s.Orders.CountBy(ctx, now, "isodow")
	if err != nil {
		return nil, err
	}
	for i := range st.ByHour {
		st.ByHour[i] = hours[i]
	}
	for i := range st.ByWeekday {
		st.ByWeekday[i] = weekdays[i+1]
	}

	// Days without orders too, so that a chart shows them as zero.
	rows, err := s.Orders.StatsByDay(ctx, now)
	if err != nil {
		return nil, err
	}
	byDay := make(map[string]dto.StatsDay, len(rows))
	for _, row := range rows {
		byDay[row.Day] = row
	}
	for i := range days {
		day := start.AddDate(0, 0, i).Format(time.DateOnly)
		row := byDay[day]
		row.Day = day
		st.ByDay = append(st.ByDay, row)
	}
	return st, nil
}
