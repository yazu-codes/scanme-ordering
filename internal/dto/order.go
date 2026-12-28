package dto

import (
	"time"

	"github.com/google/uuid"
	"github.com/yazu-codes/scanme-ordering.git/internal/model"
)

// CreateOrderRequest is what the guest's browser sends.
type CreateOrderRequest struct {
	RequestID uuid.UUID       `json:"request_id"`
	Menu      string          `json:"menu"` // the menu's url name
	Type      model.OrderType `json:"type"`
	Customer  Customer        `json:"customer"`
	Items     []RequestItem   `json:"items"`
	// ExpectedTotalCents is the total the guest saw. The order is refused when
	// the real total is different.
	ExpectedTotalCents *int64 `json:"expected_total_cents"`
}

type Customer struct {
	Name    string `json:"name"`
	Phone   string `json:"phone"`
	Table   string `json:"table"`
	Room    string `json:"room"`
	Address string `json:"address"`
	Note    string `json:"note"`
	// The point on the map, optional and only kept for deliveries.
	Lat *float64 `json:"lat"`
	Lng *float64 `json:"lng"`
}

type RequestItem struct {
	ItemID   int64  `json:"item_id"`
	Quantity int    `json:"quantity"`
	Note     string `json:"note"`
}

type StatusRequest struct {
	Status model.Status `json:"status"`
}

type NoteRequest struct {
	Note string `json:"note"`
}

// PublicOrder is what anybody with the order's link can see, so it leaves out
// the guest's name, phone and address.
type PublicOrder struct {
	ID uuid.UUID `json:"id"`
	// TrackingURL is the page where the guest can follow this order from any
	// device.
	TrackingURL string       `json:"tracking_url"`
	Menu        string       `json:"menu"` // the menu's url name
	MenuName    string       `json:"menu_name"`
	Type        string       `json:"type"`
	Status      model.Status `json:"status"`
	OwnerNote   string       `json:"owner_note"`
	Items       []PublicItem `json:"items"`
	TotalCents  int64        `json:"total_cents"`
	Currency    string       `json:"currency"`
	CreatedAt   time.Time    `json:"created_at"`
}

type PublicItem struct {
	Name      string `json:"name"`
	UnitCents int64  `json:"unit_cents"`
	Quantity  int    `json:"quantity"`
	Note      string `json:"note"`
}

// ToPublicOrder needs the address of the tracking page, without the order's id.
func ToPublicOrder(o *model.Order, trackingPage string) PublicOrder {
	items := make([]PublicItem, 0, len(o.Items))
	for _, it := range o.Items {
		items = append(items, PublicItem{Name: it.Name, UnitCents: it.UnitCents, Quantity: it.Quantity, Note: it.Note})
	}
	return PublicOrder{
		ID:          o.PublicID,
		TrackingURL: trackingPage + "/" + o.PublicID.String(),
		Menu:        o.MenuURLName,
		MenuName:    o.MenuName,
		Type:        string(o.Type),
		Status:      o.Status,
		OwnerNote:   o.OwnerNote,
		Items:       items,
		TotalCents:  o.TotalCents,
		Currency:    o.Currency,
		CreatedAt:   o.CreatedAt,
	}
}

type OrderList struct {
	Orders []model.Order `json:"orders"`
	// PendingCount covers every menu in the request, not only this page.
	PendingCount int64 `json:"pending_count"`
}

type Revenue struct {
	From       string        `json:"from"`
	To         string        `json:"to"`
	Currency   string        `json:"currency"`
	Orders     int64         `json:"orders"`
	TotalCents int64         `json:"total_cents"`
	ByMenu     []MenuRevenue `json:"by_menu"`
	ByDay      []DayRevenue  `json:"by_day"`
}

type MenuRevenue struct {
	MenuID     int64  `json:"menu_id"`
	MenuName   string `json:"menu_name"`
	Orders     int64  `json:"orders"`
	TotalCents int64  `json:"total_cents"`
}

type DayRevenue struct {
	Day        string `json:"day"`
	Orders     int64  `json:"orders"`
	TotalCents int64  `json:"total_cents"`
}
