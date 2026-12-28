package database

import (
	"fmt"
	"log/slog"
)

type logWriter struct{}

func (logWriter) Printf(format string, args ...any) {
	slog.Error("database", "detail", fmt.Sprintf(format, args...))
}
