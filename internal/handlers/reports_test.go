package handlers

import (
	"fmt"
	"testing"
	"time"

	"github.com/yazu-codes/scanme-ordering.git/internal/model"
)

// update changes an order's row directly, to put it in the past.
func (a *api) update(path string, changes M) {
	a.t.Helper()
	if err := a.orders.Orders.DB.Model(&model.Order{}).Where("id = ?", path[len("/api/orders/"):]).
		Updates(map[string]any(changes)).Error; err != nil {
		a.t.Fatal(err)
	}
}

func (a *api) fee(month string) M {
	a.t.Helper()
	for _, m := range a.want(200, "", "GET", "/api/fees?month="+month, a.admin(), nil)["menus"].([]any) {
		if m.(M)["menu_id"] == float64(a.menuID) {
			return m.(M)
		}
	}
	return nil
}

func TestFees(t *testing.T) {
	a := newAPI(t)
	// Rates are shared by all menus, so start clean and leave nothing behind.
	clean := func() { a.orders.Orders.DB.Where("1 = 1").Delete(&model.FeeRate{}) }
	clean()
	defer clean()

	first := time.Now().In(a.orders.Location)
	first = time.Date(first.Year(), first.Month(), 1, 12, 0, 0, 0, first.Location())
	last, this, next := first.AddDate(0, -1, 0).Format("2006-01"), first.Format("2006-01"), first.AddDate(0, 1, 0).Format("2006-01")
	set := func(body M) { a.t.Helper(); a.want(200, "", "POST", "/api/fees/rates", a.admin(), body) }

	_, confirmed := a.place()
	a.want(200, "", "POST", confirmed+"/confirm", a.owner(), nil)
	_, delivered := a.place()
	a.want(200, "", "POST", delivered+"/confirm", a.owner(), nil)
	a.want(200, "", "POST", delivered+"/status", a.owner(), M{"status": "delivered"})
	a.place() // pending: no fee
	_, old := a.place()
	a.want(200, "", "POST", old+"/confirm", a.owner(), nil)
	a.update(old, M{"created_at": first.AddDate(0, -1, 0)})

	if got := a.fee(this); got["percent"] != 0.0 || got["fee_cents"] != 0.0 || got["total_cents"] != 3360.0 {
		t.Fatalf("without a rate: %v", got)
	}

	// 33.60 at 7.25% is 2.436.
	set(M{"percent": 7.25, "from": this})
	if got := a.fee(this); got["fee_cents"] != 244.0 || got["own"] != false {
		t.Fatalf("default rate: %v", got)
	}
	if got := a.fee(last); got["fee_cents"] != 0.0 || got["total_cents"] != 1680.0 {
		t.Fatalf("a new rate changed last month: %v", got)
	}

	// Its own rate, now and from next month on.
	set(M{"menu_id": a.menuID, "percent": 5, "from": this})
	set(M{"menu_id": a.menuID, "percent": 10, "from": this}) // corrected
	set(M{"menu_id": a.menuID, "percent": nil, "from": next})
	got := a.fee(this)
	if got["fee_cents"] != 336.0 || got["own"] != true || got["next"].(M)["from"] != next || got["next"].(M)["percent"] != nil {
		t.Fatalf("own rate: %v", got)
	}
	// Next month nobody has ordered yet, and the place is back on the default.
	if got := a.fee(next); got != nil {
		t.Fatalf("next month: %v", got)
	}

	// The report's total is the sum of its rows.
	report := a.want(200, "", "GET", "/api/fees", a.admin(), nil)
	sum := 0.0
	for _, m := range report["menus"].([]any) {
		sum += m.(M)["fee_cents"].(float64)
	}
	if report["month"] != this || report["closed"] != false || report["fee_cents"] != sum || report["default_percent"] != 7.25 {
		t.Fatalf("report: %v", report)
	}

	for _, bad := range []M{
		{"percent": 5, "from": last}, {"percent": 5, "from": "soon"}, {"percent": 5, "from": "2199-01"}, {"percent": 5},
		{"percent": -1, "from": this}, {"percent": 100.01, "from": this}, {"percent": 7.255, "from": this}, {"percent": nil, "from": this},
	} {
		a.want(400, "invalid", "POST", "/api/fees/rates", a.admin(), bad)
	}
	a.want(400, "invalid", "GET", "/api/fees?month=12.2026", a.admin(), nil)
	a.want(403, "forbidden", "GET", "/api/fees", a.owner(), nil)
	a.want(403, "forbidden", "POST", "/api/fees/rates", a.owner(), M{"percent": 0, "from": this})
}

func TestStats(t *testing.T) {
	a := newAPI(t)
	at := func(s string) time.Time {
		when, err := time.ParseInLocation("2006-01-02 15:04", s, a.orders.Location)
		if err != nil {
			t.Fatal(err)
		}
		return when
	}
	make := func(created, status string, answer, delivery time.Duration) {
		_, path := a.place()
		changes := M{"created_at": at(created), "status": status}
		if answer > 0 {
			changes["decided_at"] = at(created).Add(answer)
		}
		if delivery > 0 {
			changes["progress_at"] = at(created).Add(answer + delivery)
		}
		a.update(path, changes)
	}
	// Monday 6 July 2026 to Wednesday the 8th; the three days before are 3 to 5.
	make("2026-07-05 23:59", "confirmed", time.Minute, 0)
	make("2026-07-06 00:01", "delivered", 2*time.Minute, 40*time.Minute)
	make("2026-07-06 12:30", "preparing", 4*time.Minute, 0)
	make("2026-07-08 12:59", "rejected", 9*time.Minute, 0)
	make("2026-07-08 23:59", "pending", 0, 0)
	make("2026-07-08 13:00", "cancelled", 5*time.Minute, 0)
	make("2026-07-09 00:00", "confirmed", time.Minute, 0)

	got := a.want(200, "", "GET", "/api/stats?from=2026-07-06&to=2026-07-08&menu_id="+itoa(a.menuID), a.admin(), nil)
	totals := got["totals"].(M)
	want := M{
		"orders": 5.0, "pending": 1.0, "accepted": 2.0, "rejected": 1.0, "cancelled": 1.0,
		"revenue_cents": 3360.0, "average_cents": 1680.0, "answer_seconds": 270.0, "delivery_seconds": 2400.0,
	}
	if fmt.Sprint(totals) != fmt.Sprint(want) {
		t.Fatalf("totals:\n got %v\nwant %v", totals, want)
	}
	if p := got["previous"].(M); p["orders"] != 1.0 || p["revenue_cents"] != 1680.0 || p["delivery_seconds"] != nil {
		t.Fatalf("previous: %v", p)
	}
	days := got["by_day"].([]any)
	if len(days) != 3 || days[0].(M)["orders"] != 2.0 || days[1].(M)["orders"] != 0.0 || days[1].(M)["day"] != "2026-07-07" || days[2].(M)["revenue_cents"] != 0.0 {
		t.Fatalf("by day: %v", days)
	}
	hours, weekdays := got["by_hour"].([]any), got["by_weekday"].([]any)
	if len(hours) != 24 || hours[0] != 1.0 || hours[12] != 2.0 || hours[13] != 1.0 || hours[23] != 1.0 {
		t.Fatalf("by hour: %v", hours)
	}
	if len(weekdays) != 7 || weekdays[0] != 2.0 || weekdays[2] != 3.0 {
		t.Fatalf("by weekday: %v", weekdays)
	}
	dishes := got["top_dishes"].([]any)
	if top := dishes[0].(M); len(dishes) != 2 || top["name"] != "Супа" || top["quantity"] != 4.0 || top["revenue_cents"] != 1740.0 {
		t.Fatalf("dishes: %v", dishes)
	}
	if types := got["by_type"].([]any); len(types) != 1 || types[0].(M)["type"] != "table" || types[0].(M)["orders"] != 5.0 {
		t.Fatalf("by type: %v", types)
	}
	if menus := got["by_menu"].([]any); len(menus) != 1 || menus[0].(M)["total_cents"] != 3360.0 {
		t.Fatalf("by menu: %v", menus)
	}

	// A period with nothing in it still has all its parts.
	empty := a.want(200, "", "GET", "/api/stats?from=2001-06-01&to=2001-06-02&menu_id="+itoa(a.menuID), a.admin(), nil)
	if len(empty["by_day"].([]any)) != 2 || empty["top_dishes"] == nil || empty["totals"].(M)["answer_seconds"] != nil {
		t.Fatalf("empty: %v", empty)
	}
	a.want(200, "", "GET", "/api/stats", a.admin(), nil)
	a.want(400, "invalid", "GET", "/api/stats?menu_id=x", a.admin(), nil)
	a.want(400, "invalid", "GET", "/api/stats?from=2026-07-08&to=2026-07-06", a.admin(), nil)
	a.want(403, "forbidden", "GET", "/api/stats", a.owner(), nil)
}
