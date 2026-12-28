package dto

// SetFeeRequest sets a rate from a month on.
type SetFeeRequest struct {
	// MenuID 0 or left out sets the default.
	MenuID int64 `json:"menu_id"`
	// Percent has at most two decimals. Null makes a menu follow the default.
	Percent *float64 `json:"percent"`
	// From is "2026-12", this month or a later one.
	From string `json:"from"`
}

// FeeReport is what every place owes for one month.
type FeeReport struct {
	Month string `json:"month"`
	// Closed is false while the month is still going on.
	Closed         bool      `json:"closed"`
	Currency       string    `json:"currency"`
	DefaultPercent float64   `json:"default_percent"`
	DefaultNext    *NextFee  `json:"default_next"`
	Menus          []MenuFee `json:"menus"`
	Orders         int64     `json:"orders"`
	TotalCents     int64     `json:"total_cents"`
	FeeCents       int64     `json:"fee_cents"`
}

type MenuFee struct {
	MenuID     int64   `json:"menu_id"`
	MenuName   string  `json:"menu_name"` // empty when it had no orders this month
	Orders     int64   `json:"orders"`
	TotalCents int64   `json:"total_cents"`
	Percent    float64 `json:"percent"`
	// Own is true when the place has its own rate instead of the default.
	Own      bool     `json:"own"`
	FeeCents int64    `json:"fee_cents"`
	Next     *NextFee `json:"next"`
}

// NextFee is a rate that starts after the month of the report.
type NextFee struct {
	From    string   `json:"from"`
	Percent *float64 `json:"percent"` // null: back to the default
}
