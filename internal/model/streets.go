package model

import "time"

// StreetArea is the list of streets around a restaurant, see package streets.
type StreetArea struct {
	Area     string `gorm:"primaryKey"` // where and how far around
	Data     []byte `gorm:"not null"`   // compressed
	LoadedAt time.Time
}
