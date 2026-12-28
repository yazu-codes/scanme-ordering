package dto

// Stats describes the orders placed in a period. Revenue and dishes only count
// accepted orders; the counts by hour, weekday and type count every order.
type Stats struct {
	From     string `json:"from"`
	To       string `json:"to"`
	Currency string `json:"currency"`

	Totals StatsTotals `json:"totals"`
	// Previous is the period of the same length right before this one.
	Previous StatsTotals `json:"previous"`

	ByDay     []StatsDay    `json:"by_day"`     // every day of the period
	ByHour    []int64       `json:"by_hour"`    // 24 numbers, from midnight
	ByWeekday []int64       `json:"by_weekday"` // 7 numbers, from Monday
	ByType    []StatsType   `json:"by_type"`
	TopDishes []StatsDish   `json:"top_dishes"`
	ByMenu    []MenuRevenue `json:"by_menu"`
}

type StatsTotals struct {
	Orders       int64 `json:"orders"`
	Pending      int64 `json:"pending"`
	Accepted     int64 `json:"accepted"`
	Rejected     int64 `json:"rejected"`
	Cancelled    int64 `json:"cancelled"`
	RevenueCents int64 `json:"revenue_cents"`
	// AverageCents is per accepted order.
	AverageCents int64 `json:"average_cents"`
	// Typical (median) times in seconds, null without any such order.
	AnswerSeconds   *int64 `json:"answer_seconds"`   // placed to confirmed or rejected
	DeliverySeconds *int64 `json:"delivery_seconds"` // confirmed to delivered
}

type StatsDay struct {
	Day          string `json:"day"`
	Orders       int64  `json:"orders"`
	RevenueCents int64  `json:"revenue_cents"`
}

type StatsType struct {
	Type         string `json:"type"`
	Orders       int64  `json:"orders"`
	RevenueCents int64  `json:"revenue_cents"`
}

type StatsDish struct {
	Name         string `json:"name"`
	MenuName     string `json:"menu_name"`
	Quantity     int64  `json:"quantity"`
	RevenueCents int64  `json:"revenue_cents"`
}
