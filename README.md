# scanme-ordering

Orders for TapMyMenu. Guests send an order from the menu page, the owners of the
place confirm or reject it in the dashboard, and admins see the revenue.
There are no online payments: revenue is the value of confirmed orders.

## How it fits in

| Service | Used for |
|---|---|
| `scanme` | Dish names, prices and accepted order types, read over HTTP for every order |
| `scanme-auth` | Its tokens (same `jwt_secret`); `role` and `menus` decide who sees what |
| `scanme-frontend` | Sends orders and shows their status |
| `scanme-dashboard` | Lists and decides orders, shows revenue |

It has its own database and never reads the other services' tables.

## API

| Endpoint | Who | |
|---|---|---|
| `POST /orders` | anybody | Place an order |
| `GET /orders/:public_id` | anybody with the id | Status, owner's note and dishes, without the guest's details |
| `GET /api/orders?menu_id=&status=&before_id=&limit=` | owner, admin | Orders, newest first, and how many are pending |
| `POST /api/orders/:id/confirm` | owner, admin | Optional `{"note": "20 minutes"}`, shown to the guest |
| `POST /api/orders/:id/reject` | owner, admin | Same |
| `POST /api/orders/:id/cancel` | admin | Cancel a confirmed order; not in the dashboard yet |
| `GET /api/revenue?from=2026-12-01&to=2026-12-31` | admin | Confirmed orders per menu and per day |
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
`customer.room`, `delivery` needs `name`, `phone` and `address`.

Errors look like `{"code": "price_changed", "error": "...", "details": {...}}`.
The codes a guest can run into are `invalid`, `menu_not_found`,
`order_type_unavailable`, `items_unavailable`, `price_changed`,
`too_many_requests` and `menu_unavailable`.

## Rules

- Prices always come from `scanme`. If the total isn't what the guest saw, the
  order is refused with `price_changed`.
- Orders keep their own copy of names and prices. Amounts are in cents.
- The same `request_id` never creates a second order.
- `pending` becomes `confirmed` or `rejected`, once. `confirmed` can become
  `cancelled`, which takes it out of the revenue.
- An order belongs to the day it was placed, in `orders.timezone`.
- Owners' access comes from their token, so somebody newly linked to a menu has
  to log in again.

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
