package handlers

import (
	"net/http"
	"time"

	"github.com/gin-contrib/cors"
	"github.com/gin-gonic/gin"
	"github.com/yazu-codes/scanme-ordering.git/internal/config"
	"github.com/yazu-codes/scanme-ordering.git/internal/middleware"
	"github.com/yazu-codes/scanme-ordering.git/internal/repository"
	"github.com/yazu-codes/scanme-ordering.git/internal/service"
)

func NewRouter(cfg *config.Config, orders *service.OrderService) *gin.Engine {
	router := gin.New()
	router.Use(gin.Logger(), gin.Recovery())

	// Only trust the one configured header for the client's address, never
	// X-Forwarded-For, which anybody can send.
	router.SetTrustedProxies(nil)
	router.TrustedPlatform = cfg.ClientIPHeader

	// Tokens travel in a header, not in cookies, so any origin is fine.
	router.Use(cors.New(cors.Config{
		AllowAllOrigins: true,
		AllowMethods:    []string{"GET", "POST", "OPTIONS"},
		AllowHeaders:    []string{"Origin", "Content-Type", "Accept", "Authorization"},
		MaxAge:          12 * time.Hour,
	}))

	h := &OrderHandler{Service: orders, TrackingPage: cfg.TrackingPage}
	f := &FeeHandler{Service: &service.FeeService{
		Fees: &repository.FeeRepository{DB: orders.Orders.DB}, Orders: orders.Orders,
		Currency: orders.Currency, Location: orders.Location,
	}}
	g := newGeocodeHandler(cfg.Geocoding, orders.Menus, orders.Orders.DB)

	router.GET("/health", func(c *gin.Context) { c.JSON(http.StatusOK, gin.H{"status": "ok"}) })
	router.POST("/orders", middleware.RateLimit(cfg.PerMinute, cfg.Burst), h.Create)
	router.GET("/orders/:id", h.Status)

	router.GET("/geocode/config", g.Config)
	lookups := router.Group("/geocode", middleware.RateLimit(30, 30))
	lookups.POST("/reverse", g.Reverse)
	lookups.POST("/search", g.Search)
	lookups.POST("/place", g.Place)
	// One for every few letters.
	router.POST("/geocode/suggest", middleware.RateLimit(120, 80), g.Suggest)

	api := router.Group("/api", middleware.Auth(cfg.JWTSecret))
	api.GET("/orders", h.List)
	api.POST("/orders/:id/confirm", h.Confirm)
	api.POST("/orders/:id/reject", h.Reject)
	api.POST("/orders/:id/status", h.Progress)

	admin := api.Group("", middleware.AdminOnly)
	admin.GET("/revenue", h.Revenue)
	admin.GET("/stats", h.Stats)
	admin.GET("/fees", f.Report)
	admin.POST("/fees/rates", f.SetRate)
	// Not offered in the dashboard yet.
	admin.POST("/orders/:id/cancel", h.Cancel)

	return router
}
