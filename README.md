# scanme-ordering

Orders for TapMyMenu. Guests send an order from the menu page, the owners of the
place confirm or reject it in the dashboard, and admins see the revenue.
There are no online payments: revenue is the value of confirmed orders.

## How it fits in

| Service | Used for |
|---|---|
| `scanme` | Dish names, prices, accepted order types and ordering hours, read over HTTP for every order |
| `scanme-auth` | Its tokens (same `jwt_secret`); `role` and `menus` decide who sees what |
| `scanme-frontend` | Sends orders and shows their status |
| `scanme-dashboard` | Lists and decides orders, shows revenue |

It has its own database and never reads the other services' tables.

## API

| Endpoint | Who | |
|---|---|---|
| `POST /orders` | anybody | Place an order |
| `GET /orders/:public_id` | anybody with the id | Status, owner's note, dishes and `tracking_url`, without the guest's details |
| `GET /geocode/config?menu=` | anybody | Which map the page shows, `osm` or `google` with its browser key, and whether there are suggestions |
| `POST /geocode/reverse` | anybody | `{"lat", "lng"}` to `{"place": {"address", "lat", "lng", "precision"}}`, or `null`. `precision` is `building`, `street` or `area` |
| `POST /geocode/search` | anybody | `{"query"}`, optionally with `lat` and `lng` to look nearby first, to `{"places": [...]}` |
| `POST /geocode/suggest` | anybody | While typing: `{"menu", "query"}` to `{"suggestions": [...]}`, places from the streets around the restaurant. With `"map": "google"` they only have an `id` and an `address` |
| `POST /geocode/place` | anybody | Google only: `{"id", "session"}` to a place |
| `GET /api/orders?menu_id=&status=&before_id=&limit=` | owner, admin | Orders, newest first, and how many are pending. `status` can be a list: `confirmed,preparing` |
| `POST /api/orders/:id/confirm` | owner, admin | Optional `{"note": "20 minutes"}`, shown to the guest |
| `POST /api/orders/:id/reject` | owner, admin | Same |
| `POST /api/orders/:id/status` | owner, admin | `{"status": "preparing"}`, `picked_up`, `delivered` or back to `confirmed` |
| `POST /api/orders/:id/cancel` | admin | Cancel an accepted order; not in the dashboard yet |
| `GET /api/revenue?from=2026-12-01&to=2026-12-31` | admin | Confirmed orders per menu and per day |
| `GET /api/stats?from=&to=&menu_id=` | admin | Numbers about the orders of a period, next to the period before it |
| `GET /api/fees?month=2026-12` | admin | What every place owes TapMyMenu for a month |
| `POST /api/fees/rates` | admin | `{"menu_id": 23, "percent": 7.5, "from": "2026-12"}`; without `menu_id` it sets the default, `"percent": null` puts a place back on it |
| `GET /health` | anybody | |

```json
{
  "request_id": "a new uuid for every order",
  "menu": "babuch",
  "type": "delivery",
  "customer": { "name": "Ivan", "phone": "+359888123456", "address": "ul. Primer 1", "note": "" },
  "items": [{ "item_id": 481, "quantity": 2, "note": "no onion" }],
  "expected_total_cents": 1780
}
```

`type` decides what is required: `table` needs `customer.table`, `room` needs
`customer.room`, `delivery` needs `name`, `phone` and `address`. A delivery can
also have the point the guest chose on the map, `customer.lat` and
`customer.lng`.

The answer has a `tracking_url`, for example `https://tapmy.menu/order/<id>`. It
is the only thing a guest needs to follow the order from any device, so treat it
like a secret between them and the place.

Errors look like `{"code": "price_changed", "error": "...", "details": {...}}`.
The codes a guest can run into are `invalid`, `menu_not_found`,
`order_type_unavailable`, `ordering_closed`, `items_unavailable`, `price_changed`,
`too_many_requests` and `menu_unavailable`.

## Rules

- Prices always come from `scanme`. If the total isn't what the guest saw, the
  order is refused with `price_changed`.
- Orders are only taken during the hours of their type, on the clock in
  `orders.timezone`. Outside them, and for a type without hours, the answer is
  `ordering_closed` with `details.opens_at` when there is a next opening.
- Orders keep their own copy of names and prices. Amounts are in cents.
- The same `request_id` never creates a second order.
- `pending` becomes `confirmed` or `rejected`, once.
- An accepted order is `confirmed`, `preparing`, `picked_up` or `delivered`, and
  can move between these in any order, so a wrong tap can be put right. All of
  them count as revenue.
- An accepted order can become `cancelled`, which takes it out of the revenue.
- An order belongs to the day it was placed, in `orders.timezone`.
- The fee of a month is the place's revenue in that month times its rate in that
  month. A rate starts at the beginning of a month, this one or a later one, so
  months that are over never change. Nothing is charged automatically.
- Address lookups are cached and sent to Nominatim at most once a second, and
  never while somebody is typing, as its
  [usage policy](https://operations.osmfoundation.org/policies/nominatim/) asks.
  They are not needed to order.
- For every restaurant with a delivery area, the streets, districts and building
  numbers around it are downloaded once from an Overpass API server, kept in
  `street_areas` and refreshed after six weeks. Suggestions, addresses under the
  pin and most searches come from there, so nobody is asked while guests type.
  After a refusal it waits six hours. Without them guests can still search.
- Requests to look something up say which `map` the page shows, because Google's
  addresses may only be used next to Google's map.
- Owners' access comes from their token, so somebody newly linked to a menu has
  to log in again.

## Google Maps

Without keys everything runs on OpenStreetMap, which is free but doesn't know
every street number. To switch to Google:

1. In a Google Cloud project with billing, enable *Maps JavaScript API*, *Places
   API (New)* and *Geocoding API*.
2. Create a key for the server and restrict it to the Places and Geocoding APIs.
   Create another one for the browser, restricted to the Maps JavaScript API and
   to the site's address (`https://tapmy.menu/*`). Everybody can see that one.
3. Set daily quotas for each API in the console. They are what protects the
   card if somebody abuses the site.
4. Put both keys in `geocoding` (`google_server_key`, `google_browser_key`) and
   restart the service. Take them out to go back.

If Google's map can't load on a guest's phone, the page falls back to
OpenStreetMap by itself.

## Running

```sh
createdb scanme_ordering
cp config.example.yaml config.yaml   # set jwt_secret
go run ./cmd/api
```

In production put the whole YAML in `CONFIG_YAML_ORDERING`. `PORT` overrides the
port. Tables are created at startup.

```sh
createdb ordering_test
TEST_DATABASE_DSN="host=localhost user=postgres dbname=ordering_test sslmode=disable" go test ./...
```
