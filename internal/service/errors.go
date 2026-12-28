package service

import "net/http"

// Error is a problem the caller can do something about. Code is stable, so the
// UIs can translate it; Message is for people reading the API.
type Error struct {
	Status  int            `json:"-"`
	Code    string         `json:"code"`
	Message string         `json:"error"`
	Details map[string]any `json:"details,omitempty"`
}

func (e *Error) Error() string { return e.Message }

func invalid(field, message string) *Error {
	return &Error{Status: http.StatusBadRequest, Code: "invalid", Message: message, Details: map[string]any{"field": field}}
}

var (
	ErrOrderNotFound = &Error{Status: http.StatusNotFound, Code: "order_not_found", Message: "order not found"}
	ErrMenuNotFound  = &Error{Status: http.StatusNotFound, Code: "menu_not_found", Message: "menu not found"}
	ErrNoMenuAccess  = &Error{Status: http.StatusForbidden, Code: "no_menu_access", Message: "you have no access to this menu"}
	ErrMenuService   = &Error{Status: http.StatusBadGateway, Code: "menu_unavailable", Message: "the menu can't be loaded right now, please try again"}
)
