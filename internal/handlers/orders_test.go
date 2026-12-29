package handlers

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/yazu-codes/scanme-ordering.git/internal/config"
	"github.com/yazu-codes/scanme-ordering.git/internal/database"
	"github.com/yazu-codes/scanme-ordering.git/internal/menus"
	"github.com/yazu-codes/scanme-ordering.git/internal/model"
	"github.com/yazu-codes/scanme-ordering.git/internal/repository"
	"github.com/yazu-codes/scanme-ordering.git/internal/service"
)

// These tests drive the real API against a throwaway Postgres database and a
// fake menu service, for example:
//
//	TEST_DATABASE_DSN="host=localhost user=postgres dbname=ordering_test sslmode=disable" go test ./...
//
// Every test uses its own menu id, so they never read each other's orders.

const secret = "test-secret"

type api struct {
	t      *testing.T
	router http.Handler
	orders *service.OrderService
	menuID int64
	menu   map[string]any // what the fake menu service returns; nil = not found
}

func newAPI(t *testing.T) *api {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_DSN")
	if dsn == "" {
		t.Skip("TEST_DATABASE_DSN is not set")
	}
	db, err := database.Connect(dsn)
	if err != nil {
		t.Fatal(err)
	}
	conn, _ := db.DB()
	t.Cleanup(func() { conn.Close() })

	a := &api{t: t, menuID: time.Now().UnixNano()}
	a.menu = map[string]any{
		"id":          a.menuID,
		"order_types": []string{"table", "delivery"},
		"order_hours": M{"table": always(), "delivery": always()},
		"menu_owner":  map[string]any{"menu_owner_name": "Babuch"},
		"menu_items": []map[string]any{
			{"id": 1, "name": "Супа", "price": 4.35, "enabled": true},
			{"id": 2, "name": "Салата", "price": 8.1, "enabled": true},
			{"id": 3, "name": "По договаряне", "price": 0, "enabled": true},
		},
	}
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/babuch" {
			w.Write([]byte(`{"menu":null}`))
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"menu": a.menu})
	}))
	t.Cleanup(fake.Close)

	sofia, err := time.LoadLocation("Europe/Sofia")
	if err != nil {
		t.Fatal(err)
	}
	gin.SetMode(gin.TestMode)
	a.orders = &service.OrderService{
		Orders: &repository.OrderRepository{DB: db}, Menus: menus.NewClient(fake.URL), Currency: "EUR", Location: sofia,
	}
	a.router = NewRouter(&config.Config{JWTSecret: secret, PerMinute: 600, Burst: 100, TrackingPage: "https://example.com/order"}, a.orders)
	return a
}

func (a *api) call(method, path, token string, body any) (int, map[string]any) {
	a.t.Helper()
	var payload []byte
	if body != nil {
		payload, _ = json.Marshal(body)
	}
	req := httptest.NewRequest(method, path, bytes.NewReader(payload))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	a.router.ServeHTTP(w, req)
	var got map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		a.t.Fatalf("%s %s: not JSON: %q", method, path, w.Body.String())
	}
	return w.Code, got
}

func (a *api) want(status int, code string, method, path, token string, body any) map[string]any {
	a.t.Helper()
	gotStatus, got := a.call(method, path, token, body)
	gotCode, _ := got["code"].(string)
	if gotStatus != status || gotCode != code {
		a.t.Fatalf("%s %s: got %d %q, want %d %q (%v)", method, path, gotStatus, gotCode, status, code, got)
	}
	return got
}

func sign(t *testing.T, key, role, menuIDs string, expires time.Time) string {
	t.Helper()
	token, err := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{
		"user_id": 5, "role": role, "menus": menuIDs, "exp": expires.Unix(),
	}).SignedString([]byte(key))
	if err != nil {
		t.Fatal(err)
	}
	return token
}

func (a *api) admin() string { return sign(a.t, secret, "admin", "", time.Now().Add(time.Hour)) }
func (a *api) owner() string {
	return sign(a.t, secret, "user", "3, "+itoa(a.menuID), time.Now().Add(time.Hour))
}
func (a *api) stranger() string { return sign(a.t, secret, "user", "3", time.Now().Add(time.Hour)) }

func itoa(n int64) string { b, _ := json.Marshal(n); return string(b) }

type M = map[string]any

// always are ordering hours that never close.
func always() M {
	week := M{}
	for _, day := range []string{"mon", "tue", "wed", "thu", "fri", "sat", "sun"} {
		week[day] = []M{{"open": "00:00", "close": "00:00"}}
	}
	return week
}

func tableOrder() M {
	return M{
		"request_id": uuid.NewString(), "menu": "babuch", "type": "table",
		"customer":             M{"table": "12", "note": "без лук"},
		"items":                []M{{"item_id": 1, "quantity": 2, "note": "hot"}, {"item_id": 2, "quantity": 1}},
		"expected_total_cents": 1680,
	}
}

// place puts in an order and returns its public id and its id in the dashboard.
func (a *api) place() (public string, path string) {
	a.t.Helper()
	got := a.want(201, "", "POST", "/orders", "", tableOrder())
	list := a.want(200, "", "GET", "/api/orders?limit=1&menu_id="+itoa(a.menuID), a.owner(), nil)
	id := int64(list["orders"].([]any)[0].(M)["id"].(float64))
	return got["id"].(string), "/api/orders/" + itoa(id)
}

func TestOrderFromTableToConfirmed(t *testing.T) {
	a := newAPI(t)
	public, path := a.place()

	got := a.want(200, "", "GET", "/orders/"+public, "", nil)
	if got["status"] != "pending" || got["total_cents"] != 1680.0 {
		t.Fatalf("unexpected order: %v", got)
	}

	list := a.want(200, "", "GET", "/api/orders?status=pending", a.owner(), nil)
	order := list["orders"].([]any)[0].(M)
	if list["pending_count"] != 1.0 || order["customer_table"] != "12" || order["customer_note"] != "без лук" {
		t.Fatalf("unexpected list: %v", list)
	}
	if item := order["items"].([]any)[0].(M); item["name"] != "Супа" || item["unit_cents"] != 435.0 || item["note"] != "hot" {
		t.Fatalf("unexpected item: %v", item)
	}

	a.want(200, "", "POST", path+"/confirm", a.owner(), M{"note": "20 минути"})
	got = a.want(200, "", "GET", "/orders/"+public, "", nil)
	if got["status"] != "confirmed" || got["owner_note"] != "20 минути" {
		t.Fatalf("the guest doesn't see the decision: %v", got)
	}

	// A decision is final.
	a.want(409, "wrong_status", "POST", path+"/reject", a.owner(), nil)
	a.want(409, "wrong_status", "POST", path+"/confirm", a.owner(), nil)
}

func TestRejectWithoutNote(t *testing.T) {
	a := newAPI(t)
	public, path := a.place()
	a.want(200, "", "POST", path+"/reject", a.owner(), nil)
	if got := a.want(200, "", "GET", "/orders/"+public, "", nil); got["status"] != "rejected" {
		t.Fatalf("got %v", got)
	}
}

func TestDelivery(t *testing.T) {
	a := newAPI(t)
	order := tableOrder()
	order["type"] = "delivery"
	for _, c := range []struct {
		customer M
		field    string
	}{
		{M{"phone": "+359888123456", "address": "Main 1"}, "customer.name"},
		{M{"name": "Ivan", "address": "Main 1"}, "customer.phone"},
		{M{"name": "Ivan", "phone": "call me", "address": "Main 1"}, "customer.phone"},
		{M{"name": "Ivan", "phone": "+359888123456", "address": "  "}, "customer.address"},
	} {
		order["customer"] = c.customer
		got := a.want(400, "invalid", "POST", "/orders", "", order)
		if field := got["details"].(M)["field"]; field != c.field {
			t.Fatalf("got field %v, want %s", field, c.field)
		}
	}

	order["customer"] = M{"name": "Ivan", "phone": "+359888123456", "address": "Main 1", "table": "9"}
	public := a.want(201, "", "POST", "/orders", "", order)
	list := a.want(200, "", "GET", "/api/orders", a.owner(), nil)
	saved := list["orders"].([]any)[0].(M)
	if saved["customer_address"] != "Main 1" || saved["customer_table"] != "" {
		t.Fatalf("unexpected order: %v", saved)
	}

	// The guest's link must not reveal who they are or where they live.
	raw, _ := json.Marshal(a.want(200, "", "GET", "/orders/"+public["id"].(string), "", nil))
	for _, private := range []string{"Ivan", "359888123456", "Main 1", "lat"} {
		if bytes.Contains(raw, []byte(private)) {
			t.Fatalf("the public order contains %q: %s", private, raw)
		}
	}
}

func TestDeliveryPoint(t *testing.T) {
	a := newAPI(t)
	order := tableOrder()
	order["type"] = "delivery"
	place := func(customer M) M {
		order["request_id"] = uuid.NewString()
		order["customer"] = customer
		a.want(201, "", "POST", "/orders", "", order)
		return a.want(200, "", "GET", "/api/orders?limit=1", a.owner(), nil)["orders"].([]any)[0].(M)
	}
	who := func(extra M) M {
		c := M{"name": "Ivan", "phone": "+359888123456", "address": "Main 1", "table": "4"}
		for k, v := range extra {
			c[k] = v
		}
		return c
	}

	if got := place(who(M{"lat": 42.0209, "lng": 23.0943})); got["customer_lat"] != 42.0209 || got["customer_lng"] != 23.0943 {
		t.Fatalf("point not saved: %v", got)
	}
	if got := place(who(nil)); got["customer_lat"] != nil {
		t.Fatalf("a point appeared: %v", got)
	}
	for _, bad := range []M{{"lat": 42.0}, {"lng": 23.0}, {"lat": 91, "lng": 0}, {"lat": 0, "lng": -181}} {
		order["request_id"] = uuid.NewString()
		order["customer"] = who(bad)
		a.want(400, "invalid", "POST", "/orders", "", order)
	}

	// Somebody at a table doesn't share where they are.
	order["type"] = "table"
	if got := place(who(M{"lat": 42.0209, "lng": 23.0943})); got["customer_lat"] != nil {
		t.Fatalf("a table order kept the point: %v", got)
	}
}

func TestTrackingLink(t *testing.T) {
	a := newAPI(t)
	placed := a.want(201, "", "POST", "/orders", "", tableOrder())
	id := placed["id"].(string)
	if placed["tracking_url"] != "https://example.com/order/"+id || placed["menu"] != "babuch" {
		t.Fatalf("got %v", placed)
	}
	if later := a.want(200, "", "GET", "/orders/"+id, "", nil); later["tracking_url"] != placed["tracking_url"] {
		t.Fatalf("the link changed: %v", later)
	}
}

func TestGeocodeRequests(t *testing.T) {
	a := newAPI(t)
	a.want(400, "invalid", "POST", "/geocode/reverse", "", M{})
	a.want(400, "invalid", "POST", "/geocode/reverse", "", M{"lat": 100, "lng": 0})
	a.want(400, "invalid", "POST", "/geocode/search", "", M{"query": "ab"})
	// Not configured in these tests.
	a.want(503, "geocoding_unavailable", "POST", "/geocode/reverse", "", M{"lat": 42, "lng": 23})
	a.want(503, "geocoding_unavailable", "POST", "/geocode/search", "", M{"query": "ул. Пирин 5"})
}

func TestRefusedOrders(t *testing.T) {
	a := newAPI(t)
	for name, c := range map[string]struct {
		change func(M)
		status int
		code   string
	}{
		"no request id":     {func(o M) { delete(o, "request_id") }, 400, "invalid"},
		"no table":          {func(o M) { o["customer"] = M{} }, 400, "invalid"},
		"unknown type":      {func(o M) { o["type"] = "pickup" }, 400, "invalid"},
		"type not offered":  {func(o M) { o["type"] = "room"; o["customer"] = M{"room": "4"} }, 409, "order_type_unavailable"},
		"no items":          {func(o M) { o["items"] = []M{} }, 400, "invalid"},
		"negative quantity": {func(o M) { o["items"] = []M{{"item_id": 1, "quantity": -1}} }, 400, "invalid"},
		"huge quantity":     {func(o M) { o["items"] = []M{{"item_id": 1, "quantity": 1000000}} }, 400, "invalid"},
		"unknown dish":      {func(o M) { o["items"] = []M{{"item_id": 99, "quantity": 1}} }, 409, "items_unavailable"},
		"dish with no price": {func(o M) {
			o["items"] = []M{{"item_id": 3, "quantity": 1}}
			o["expected_total_cents"] = 0
		}, 409, "items_unavailable"},
		"no expected total": {func(o M) { delete(o, "expected_total_cents") }, 400, "invalid"},
		"other total":       {func(o M) { o["expected_total_cents"] = 1 }, 409, "price_changed"},
		"unknown menu":      {func(o M) { o["menu"] = "nope" }, 404, "menu_not_found"},
		"long note":         {func(o M) { o["customer"] = M{"table": "1", "note": string(bytes.Repeat([]byte("a"), 501))} }, 400, "invalid"},
		"NUL character":     {func(o M) { o["customer"] = M{"table": "1\x002"} }, 400, "invalid"},
		"too large":         {func(o M) { o["menu"] = string(bytes.Repeat([]byte("a"), maxBody)) }, 413, "invalid"},
		"wrong field type":  {func(o M) { o["items"] = "soup" }, 400, "invalid"},
	} {
		t.Run(name, func(t *testing.T) {
			order := tableOrder()
			c.change(order)
			a.want(c.status, c.code, "POST", "/orders", "", order)
		})
	}
	if list := a.want(200, "", "GET", "/api/orders?menu_id="+itoa(a.menuID), a.owner(), nil); len(list["orders"].([]any)) != 0 {
		t.Fatal("a refused order was saved")
	}
}

func TestSameRequestIsOneOrder(t *testing.T) {
	a := newAPI(t)
	order := tableOrder()

	var wg sync.WaitGroup
	ids := make([]any, 8)
	statuses := make([]int, 8)
	for i := range ids {
		wg.Go(func() {
			status, got := a.call("POST", "/orders", "", order)
			statuses[i], ids[i] = status, got["id"]
		})
	}
	wg.Wait()
	created := 0
	for i := range ids {
		if statuses[i] == 201 {
			created++
		}
		if ids[i] == nil || ids[i] != ids[0] {
			t.Fatalf("different orders: %v %v", statuses, ids)
		}
	}
	if created != 1 {
		t.Fatalf("created %d times: %v", created, statuses)
	}

	// Still the same order after ordering is switched off.
	a.menu["order_types"] = nil
	if got := a.want(200, "", "POST", "/orders", "", order); got["id"] != ids[0] {
		t.Fatalf("got another order: %v", got)
	}
	a.want(409, "order_type_unavailable", "POST", "/orders", "", tableOrder())
}

func TestOnlyOneDecisionWins(t *testing.T) {
	a := newAPI(t)
	_, path := a.place()
	var wg sync.WaitGroup
	statuses := make([]int, 10)
	owner := a.owner()
	for i := range statuses {
		wg.Go(func() {
			statuses[i], _ = a.call("POST", path+[]string{"/confirm", "/reject"}[i%2], owner, nil)
		})
	}
	wg.Wait()
	won := 0
	for _, s := range statuses {
		if s == 200 {
			won++
		}
	}
	if won != 1 {
		t.Fatalf("%d decisions went through: %v", won, statuses)
	}
}

func TestAccess(t *testing.T) {
	a := newAPI(t)
	_, path := a.place()
	mine := "/api/orders?menu_id=" + itoa(a.menuID)

	for name, token := range map[string]string{
		"none":         "",
		"garbage":      "abc",
		"wrong secret": sign(t, "other", "admin", "", time.Now().Add(time.Hour)),
		"expired":      sign(t, secret, "admin", "", time.Now().Add(-time.Hour)),
	} {
		if status, _ := a.call("GET", mine, token, nil); status != 401 {
			t.Fatalf("%s token: got %d", name, status)
		}
	}
	unsigned, _ := jwt.NewWithClaims(jwt.SigningMethodNone, jwt.MapClaims{"role": "admin", "exp": time.Now().Add(time.Hour).Unix()}).
		SignedString(jwt.UnsafeAllowNoneSignatureType)
	a.want(401, "unauthorized", "GET", mine, unsigned, nil)

	a.want(403, "no_menu_access", "GET", mine, a.stranger(), nil)
	a.want(404, "order_not_found", "POST", path+"/confirm", a.stranger(), nil)
	a.want(403, "forbidden", "GET", "/api/revenue", a.owner(), nil)
	a.want(403, "forbidden", "POST", path+"/cancel", a.owner(), nil)

	for name, token := range map[string]string{
		"another menu": a.stranger(),
		"no menus":     sign(t, secret, "user", "", time.Now().Add(time.Hour)),
	} {
		list := a.want(200, "", "GET", "/api/orders?limit=200", token, nil)
		for _, o := range list["orders"].([]any) {
			if o.(M)["menu_id"] == float64(a.menuID) {
				t.Fatalf("a user with %s sees this menu's orders", name)
			}
		}
	}
}

func TestRevenueCountsOnlyConfirmed(t *testing.T) {
	a := newAPI(t)
	db := a.orders.Orders.DB
	// A year nobody else uses. Midnight in Sofia is 22:00 UTC in winter.
	at := func(path, utc string) {
		when, err := time.Parse(time.RFC3339, utc)
		if err != nil {
			t.Fatal(err)
		}
		if err := db.Model(&model.Order{}).Where("menu_id = ? AND id = ?", a.menuID, path[len("/api/orders/"):]).
			Update("created_at", when).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Where("created_at < ?", "2002-01-01").Delete(&model.Order{}).Error; err != nil {
		t.Fatal(err)
	}

	_, lateOnThe9th := a.place()
	at(lateOnThe9th, "2001-01-09T21:59:00Z")
	_, earlyOnThe10th := a.place()
	at(earlyOnThe10th, "2001-01-09T22:01:00Z")
	_, noon := a.place()
	at(noon, "2001-01-10T10:00:00Z")
	_, rejected := a.place()
	at(rejected, "2001-01-10T10:00:00Z")
	_, pending := a.place()
	at(pending, "2001-01-10T10:00:00Z")
	for _, p := range []string{lateOnThe9th, earlyOnThe10th, noon} {
		a.want(200, "", "POST", p+"/confirm", a.owner(), nil)
	}
	a.want(200, "", "POST", rejected+"/reject", a.owner(), nil)

	const day = "/api/revenue?from=2001-01-10&to=2001-01-10"
	got := a.want(200, "", "GET", day, a.admin(), nil)
	if got["orders"] != 2.0 || got["total_cents"] != 3360.0 {
		t.Fatalf("the 10th: %v", got)
	}
	got = a.want(200, "", "GET", "/api/revenue?from=2001-01-09&to=2001-01-10", a.admin(), nil)
	days := got["by_day"].([]any)
	if len(days) != 2 || days[0].(M)["day"] != "2001-01-09" || days[0].(M)["orders"] != 1.0 {
		t.Fatalf("by day: %v", days)
	}
	if m := got["by_menu"].([]any)[0].(M); m["menu_name"] != "Babuch" || m["total_cents"] != 5040.0 {
		t.Fatalf("by menu: %v", m)
	}

	// Cancelling takes the order back out.
	a.want(200, "", "POST", noon+"/cancel", a.admin(), M{"note": "no-show"})
	a.want(409, "wrong_status", "POST", pending+"/cancel", a.admin(), nil)
	if got := a.want(200, "", "GET", day, a.admin(), nil); got["total_cents"] != 1680.0 {
		t.Fatalf("after cancelling: %v", got)
	}

	a.want(400, "invalid", "GET", "/api/revenue?from=10.01.2001", a.admin(), nil)
	a.want(400, "invalid", "GET", "/api/revenue?from=2001-01-10&to=2001-01-09", a.admin(), nil)
	a.want(200, "", "GET", "/api/revenue", a.admin(), nil)
}

func TestProgress(t *testing.T) {
	a := newAPI(t)
	public, path := a.place()
	set := func(status string) M { return M{"status": status} }

	// Not before it was confirmed, and never as a way around that.
	a.want(409, "wrong_status", "POST", path+"/status", a.owner(), set("preparing"))
	a.want(409, "wrong_status", "POST", path+"/status", a.owner(), set("confirmed"))
	a.want(200, "", "POST", path+"/confirm", a.owner(), M{"note": "20 минути"})
	for _, wrong := range []string{"", "pending", "rejected", "cancelled", "eaten"} {
		a.want(400, "invalid", "POST", path+"/status", a.owner(), set(wrong))
	}
	a.want(404, "order_not_found", "POST", path+"/status", a.stranger(), set("delivered"))
	a.want(401, "unauthorized", "POST", path+"/status", "", set("delivered"))

	revenue := func() any {
		for _, m := range a.want(200, "", "GET", "/api/revenue", a.admin(), nil)["by_menu"].([]any) {
			if m.(M)["menu_id"] == float64(a.menuID) {
				return m.(M)["total_cents"]
			}
		}
		return nil
	}
	// Steps can be skipped and taken back, by owners and admins.
	for i, status := range []string{"preparing", "picked_up", "delivered", "preparing", "delivered", "confirmed"} {
		got := a.want(200, "", "POST", path+"/status", []string{a.owner(), a.admin()}[i%2], set(status))
		if got["status"] != status || got["progress_at"] == nil || got["owner_note"] != "20 минути" {
			t.Fatalf("%s: got %v", status, got)
		}
		if seen := a.want(200, "", "GET", "/orders/"+public, "", nil); seen["status"] != status {
			t.Fatalf("the guest sees %v, not %s", seen["status"], status)
		}
		if got := revenue(); got != 1680.0 {
			t.Fatalf("%s: revenue is %v", status, got)
		}
		a.want(409, "wrong_status", "POST", path+"/confirm", a.owner(), nil)
		a.want(409, "wrong_status", "POST", path+"/reject", a.owner(), nil)
	}

	list := func(status string) int {
		got := a.want(200, "", "GET", "/api/orders?menu_id="+itoa(a.menuID)+"&status="+status, a.owner(), nil)
		return len(got["orders"].([]any))
	}
	if list("confirmed,preparing,picked_up") != 1 || list("pending,delivered") != 0 {
		t.Fatal("the status list doesn't filter")
	}

	a.want(200, "", "POST", path+"/status", a.owner(), set("delivered"))
	a.want(200, "", "POST", path+"/cancel", a.admin(), nil)
	a.want(409, "wrong_status", "POST", path+"/status", a.owner(), set("delivered"))
	if got := revenue(); got != nil {
		t.Fatalf("a cancelled order still counts: %v", got)
	}
}

func TestPaging(t *testing.T) {
	a := newAPI(t)
	for range 3 {
		a.place()
	}
	base := "/api/orders?limit=2&menu_id=" + itoa(a.menuID)
	first := a.want(200, "", "GET", base, a.owner(), nil)["orders"].([]any)
	last := int64(first[1].(M)["id"].(float64))
	second := a.want(200, "", "GET", base+"&before_id="+itoa(last), a.owner(), nil)["orders"].([]any)
	if len(first) != 2 || len(second) != 1 {
		t.Fatalf("pages of %d and %d", len(first), len(second))
	}
	a.want(400, "invalid", "GET", base+"&before_id=x", a.owner(), nil)
	a.want(400, "invalid", "GET", base+"&status=eaten", a.owner(), nil)
	a.want(400, "invalid", "GET", base+"&status=pending,eaten", a.owner(), nil)
}

func TestRateLimitPerGuest(t *testing.T) {
	a := newAPI(t)
	a.router = NewRouter(&config.Config{JWTSecret: secret, PerMinute: 1, Burst: 2, ClientIPHeader: "X-Real-IP"}, a.orders)
	send := func(realIP, forwarded string) int {
		body, _ := json.Marshal(tableOrder())
		req := httptest.NewRequest("POST", "/orders", bytes.NewReader(body))
		req.Header.Set("X-Real-IP", realIP)
		req.Header.Set("X-Forwarded-For", forwarded)
		w := httptest.NewRecorder()
		a.router.ServeHTTP(w, req)
		return w.Code
	}
	got := []int{send("1.1.1.1", "9.9.9.1"), send("1.1.1.1", "9.9.9.2"), send("1.1.1.1", "9.9.9.3"), send("2.2.2.2", "9.9.9.3")}
	if got[0] != 201 || got[1] != 201 || got[2] != 429 || got[3] != 201 {
		t.Fatalf("got %v", got)
	}
}

func TestOrderingHours(t *testing.T) {
	a := newAPI(t)
	// Tables on Monday evening, deliveries all the time.
	a.menu["order_hours"] = M{"table": M{"mon": []M{{"open": "18:00", "close": "22:00"}}}, "delivery": always()}
	at := func(utc string) {
		now, err := time.Parse("2006-01-02 15:04:05", utc)
		if err != nil {
			t.Fatal(err)
		}
		a.orders.Now = func() time.Time { return now }
	}
	opens := func(got M) any { d, _ := got["details"].(M); return d["opens_at"] }

	// Monday 28 December: 22:00 in Sofia is 20:00 UTC.
	at("2026-12-28 15:59:59")
	if got := opens(a.want(409, "ordering_closed", "POST", "/orders", "", tableOrder())); got != "2026-12-28T18:00:00+02:00" {
		t.Fatalf("opens_at: got %v", got)
	}
	at("2026-12-28 16:00:00")
	a.want(201, "", "POST", "/orders", "", tableOrder())
	at("2026-12-28 19:59:59")
	last := tableOrder()
	sent := a.want(201, "", "POST", "/orders", "", last)
	at("2026-12-28 20:00:00")
	if got := opens(a.want(409, "ordering_closed", "POST", "/orders", "", tableOrder())); got != "2027-01-04T18:00:00+02:00" {
		t.Fatalf("opens_at: got %v", got)
	}
	// The answer to the last order got lost: asking again still finds it.
	if again := a.want(200, "", "POST", "/orders", "", last); again["id"] != sent["id"] {
		t.Fatalf("got another order: %v", again)
	}

	// Every type has its own hours.
	delivery := tableOrder()
	delivery["type"] = "delivery"
	delivery["customer"] = M{"name": "Ivan", "phone": "+359888123456", "address": "Main 1"}
	a.want(201, "", "POST", "/orders", "", delivery)

	// Without hours there are no orders, also from a menu service without them.
	delete(a.menu, "order_hours")
	if got := opens(a.want(409, "ordering_closed", "POST", "/orders", "", tableOrder())); got != nil {
		t.Fatalf("opens_at without hours: got %v", got)
	}

	// An owner can still answer after closing time.
	list := a.want(200, "", "GET", "/api/orders?status=pending&limit=1", a.owner(), nil)
	id := int64(list["orders"].([]any)[0].(M)["id"].(float64))
	a.want(200, "", "POST", "/api/orders/"+itoa(id)+"/confirm", a.owner(), nil)
}
