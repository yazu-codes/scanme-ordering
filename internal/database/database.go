package database

import (
	"github.com/yazu-codes/scanme-ordering.git/internal/model"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func Connect(dsn string) (*gorm.DB, error) {
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{
		// Failed queries are logged without their values: they hold guests' names,
		// phones and addresses.
		Logger: logger.New(logWriter{}, logger.Config{
			LogLevel:                  logger.Error,
			IgnoreRecordNotFoundError: true,
			ParameterizedQueries:      true,
		}),
	})
	if err != nil {
		return nil, err
	}
	return db, db.AutoMigrate(&model.Order{}, &model.OrderItem{}, &model.FeeRate{}, &model.StreetArea{})
}
