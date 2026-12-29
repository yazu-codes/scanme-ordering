// Package menus reads menus from the scanme service.
package menus

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"time"
)

// ErrNotFound means the menu doesn't exist or is suspended.
var ErrNotFound = errors.New("menu not found")

type Menu struct {
	ID         int64
	Name       string
	OrderTypes []string
	OrderHours map[string]Hours // by order type
	Items      map[int64]Item   // enabled items only
	Area       *DeliveryArea    // nil when nobody has set it
}

// DeliveryArea is where the place is and how far it delivers, 0 for no limit.
type DeliveryArea struct {
	Lat      float64 `json:"lat"`
	Lng      float64 `json:"lng"`
	RadiusKm float64 `json:"radius_km"`
}

type Item struct {
	Name  string
	Cents int64
}

type Client struct {
	baseURL string
	http    *http.Client
}

func NewClient(baseURL string) *Client {
	return &Client{baseURL: baseURL, http: &http.Client{Timeout: 5 * time.Second}}
}

// Get loads a menu by its url name, in its original language.
func (c *Client) Get(ctx context.Context, urlName string) (*Menu, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/"+url.PathEscape(urlName), nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("menu service: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("menu service returned status %d", resp.StatusCode)
	}

	var body struct {
		Menu *struct {
			ID         int64            `json:"id"`
			OrderTypes []string         `json:"order_types"`
			OrderHours map[string]Hours `json:"order_hours"`
			Area       *DeliveryArea    `json:"delivery_area"`
			Owner      struct {
				Name string `json:"menu_owner_name"`
			} `json:"menu_owner"`
			Items []struct {
				ID      int64   `json:"id"`
				Name    string  `json:"name"`
				Price   float64 `json:"price"`
				Enabled bool    `json:"enabled"`
			} `json:"menu_items"`
		} `json:"menu"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 10<<20)).Decode(&body); err != nil {
		return nil, fmt.Errorf("menu service sent an unreadable menu: %w", err)
	}
	if body.Menu == nil {
		return nil, ErrNotFound
	}
	if body.Menu.ID == 0 {
		return nil, errors.New("menu service sent no menu id; it needs the version with ordering support")
	}

	menu := &Menu{
		ID:         body.Menu.ID,
		Name:       body.Menu.Owner.Name,
		OrderTypes: body.Menu.OrderTypes,
		OrderHours: body.Menu.OrderHours,
		Area:       body.Menu.Area,
		Items:      make(map[int64]Item, len(body.Menu.Items)),
	}
	for _, it := range body.Menu.Items {
		if it.Enabled && it.ID != 0 {
			menu.Items[it.ID] = Item{Name: it.Name, Cents: int64(math.Round(it.Price * 100))}
		}
	}
	return menu, nil
}
