package model

import (
	"slices"
	"time"

	"github.com/google/uuid"
)

type OrderType string

const (
	TypeTable    OrderType = "table"
	TypeRoom     OrderType = "room"
	TypeDelivery OrderType = "delivery"
)

type Status string

const (
	StatusPending   Status = "pending"
	StatusConfirmed Status = "confirmed"
	StatusRejected  Status = "rejected"
	// What happens to an order after it was confirmed.
	StatusPreparing Status = "preparing"
	StatusPickedUp  Status = "picked_up" // on its way to the guest
	StatusDelivered Status = "delivered"
	// StatusCancelled is only reachable from an accepted order. The API supports
	// it, the dashboard doesn't offer it yet.
	StatusCancelled Status = "cancelled"
)

// Accepted are the statuses of an order the place has agreed to. These orders
// make up the revenue, and can move freely between these statuses.
var Accepted = []Status{StatusConfirmed, StatusPreparing, StatusPickedUp, StatusDelivered}

func (s Status) Accepted() bool { return slices.Contains(Accepted, s) }

func (s Status) Valid() bool {
	return s.Accepted() || s == StatusPending || s == StatusRejected || s == StatusCancelled
}

// Order keeps its own copy of the place's name and of every dish's name and
// price, so later menu edits never change past orders. Money is in cents.
type Order struct {
	ID       int64     `json:"id" gorm:"primaryKey"`
	PublicID uuid.UUID `json:"public_id" gorm:"type:uuid;not null;uniqueIndex"`
	// RequestID is made up by the guest's browser, once per attempt. It turns a
	// double tap or a retry into the same order.
	RequestID uuid.UUID `json:"-" gorm:"type:uuid;not null;uniqueIndex:idx_orders_menu_request"`
	MenuID    int64     `json:"menu_id" gorm:"not null;uniqueIndex:idx_orders_menu_request;index:idx_orders_menu_status"`
	MenuName  string    `json:"menu_name" gorm:"not null"`
	// MenuURLName leads the guest back to the menu. Empty on older orders.
	MenuURLName string `json:"menu_url_name" gorm:"not null;default:''"`

	Type   OrderType `json:"type" gorm:"not null"`
	Status Status    `json:"status" gorm:"not null;index:idx_orders_menu_status"`

	CustomerName    string `json:"customer_name" gorm:"not null;default:''"`
	CustomerPhone   string `json:"customer_phone" gorm:"not null;default:''"`
	CustomerTable   string `json:"customer_table" gorm:"not null;default:''"`
	CustomerRoom    string `json:"customer_room" gorm:"not null;default:''"`
	CustomerAddress string `json:"customer_address" gorm:"not null;default:''"`
	CustomerNote    string `json:"customer_note" gorm:"not null;default:''"`
	// The point the guest chose on the map, for deliveries. Both or neither.
	CustomerLat *float64 `json:"customer_lat"`
	CustomerLng *float64 `json:"customer_lng"`

	Items      []OrderItem `json:"items" gorm:"constraint:OnDelete:CASCADE"`
	TotalCents int64       `json:"total_cents" gorm:"not null"`
	Currency   string      `json:"currency" gorm:"not null"`

	// OwnerNote is shown to the guest.
	OwnerNote   string     `json:"owner_note" gorm:"not null;default:''"`
	CreatedAt   time.Time  `json:"created_at" gorm:"not null;index"`
	DecidedAt   *time.Time `json:"decided_at"`
	DecidedBy   *uint      `json:"decided_by"`
	ProgressAt  *time.Time `json:"progress_at"` // last change between accepted statuses
	ProgressBy  *uint      `json:"progress_by"`
	CancelledAt *time.Time `json:"cancelled_at"`
	CancelledBy *uint      `json:"cancelled_by"`
}

type OrderItem struct {
	ID         int64  `json:"id" gorm:"primaryKey"`
	OrderID    int64  `json:"-" gorm:"not null;index"`
	MenuItemID int64  `json:"menu_item_id" gorm:"not null"`
	Name       string `json:"name" gorm:"not null"`
	UnitCents  int64  `json:"unit_cents" gorm:"not null"`
	Quantity   int    `json:"quantity" gorm:"not null"`
	Note       string `json:"note" gorm:"not null;default:''"`
}
