package model

import "time"

// FeeRate is the share of a place's revenue that TapMyMenu collects, from one
// month on until a newer rate starts. Months before it keep the rate they had,
// so a new rate never changes what was already owed.
type FeeRate struct {
	ID int64 `json:"-" gorm:"primaryKey"`
	// MenuID 0 is the default for every place without a rate of its own.
	MenuID int64 `json:"menu_id" gorm:"not null;uniqueIndex:idx_fee_rates_menu_month"`
	// FromMonth looks like "2026-12".
	FromMonth string `json:"from" gorm:"not null;uniqueIndex:idx_fee_rates_menu_month"`
	// BasisPoints are hundredths of a percent: 7.5% is 750. For a place, nil
	// means that it goes back to the default.
	BasisPoints *int64    `json:"basis_points"`
	SetBy       uint      `json:"set_by" gorm:"not null"`
	SetAt       time.Time `json:"set_at" gorm:"not null"`
}
