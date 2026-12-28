package handlers

import (
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/yazu-codes/scanme-ordering.git/internal/dto"
	"github.com/yazu-codes/scanme-ordering.git/internal/middleware"
	"github.com/yazu-codes/scanme-ordering.git/internal/model"
	"github.com/yazu-codes/scanme-ordering.git/internal/repository"
	"github.com/yazu-codes/scanme-ordering.git/internal/service"
)

const maxBody = 64 << 10

type OrderHandler struct {
	Service *service.OrderService
	// TrackingPage is where guests follow their order, without the order's id.
	TrackingPage string
}

// Create is public: guests order without an account.
func (h *OrderHandler) Create(c *gin.Context) {
	var req dto.CreateOrderRequest
	if !bind(c, &req) {
		return
	}
	order, created, err := h.Service.Place(c.Request.Context(), req)
	if err != nil {
		fail(c, err)
		return
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	c.JSON(status, dto.ToPublicOrder(order, h.TrackingPage))
}

// Status is public too. The order's random id is what keeps it private.
func (h *OrderHandler) Status(c *gin.Context) {
	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		fail(c, service.ErrOrderNotFound)
		return
	}
	order, err := h.Service.Public(c.Request.Context(), id)
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(http.StatusOK, dto.ToPublicOrder(order, h.TrackingPage))
}

func (h *OrderHandler) List(c *gin.Context) {
	var numbers [3]int64
	for i, name := range []string{"menu_id", "before_id", "limit"} {
		value := c.Query(name)
		if value == "" {
			continue
		}
		n, err := strconv.ParseInt(value, 10, 64)
		if err != nil || n < 1 {
			c.JSON(http.StatusBadRequest, gin.H{"code": "invalid", "error": name + " must be a positive number"})
			return
		}
		numbers[i] = n
	}
	var statuses []model.Status
	if value := c.Query("status"); value != "" {
		for _, s := range strings.Split(value, ",") {
			statuses = append(statuses, model.Status(s))
		}
	}
	list, err := h.Service.List(c.Request.Context(), middleware.User(c), numbers[0], repository.Filter{
		Statuses: statuses,
		BeforeID: numbers[1],
		Limit:    int(numbers[2]),
	})
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(http.StatusOK, list)
}

func (h *OrderHandler) Confirm(c *gin.Context) { h.decide(c, model.StatusConfirmed) }
func (h *OrderHandler) Reject(c *gin.Context)  { h.decide(c, model.StatusRejected) }

func (h *OrderHandler) decide(c *gin.Context, decision model.Status) {
	id, note, ok := idAndNote(c)
	if !ok {
		return
	}
	order, err := h.Service.Decide(c.Request.Context(), middleware.User(c), id, decision, note)
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(http.StatusOK, order)
}

func (h *OrderHandler) Progress(c *gin.Context) {
	id, ok := orderID(c)
	if !ok {
		return
	}
	var req dto.StatusRequest
	if !bind(c, &req) {
		return
	}
	order, err := h.Service.Progress(c.Request.Context(), middleware.User(c), id, req.Status)
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(http.StatusOK, order)
}

func (h *OrderHandler) Cancel(c *gin.Context) {
	id, note, ok := idAndNote(c)
	if !ok {
		return
	}
	order, err := h.Service.Cancel(c.Request.Context(), middleware.User(c), id, note)
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(http.StatusOK, order)
}

func (h *OrderHandler) Revenue(c *gin.Context) {
	report, err := h.Service.Revenue(c.Request.Context(), c.Query("from"), c.Query("to"))
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(http.StatusOK, report)
}

func (h *OrderHandler) Stats(c *gin.Context) {
	var menuID int64
	if value := c.Query("menu_id"); value != "" {
		var err error
		if menuID, err = strconv.ParseInt(value, 10, 64); err != nil || menuID < 1 {
			c.JSON(http.StatusBadRequest, gin.H{"code": "invalid", "error": "menu_id must be a positive number"})
			return
		}
	}
	stats, err := h.Service.Stats(c.Request.Context(), c.Query("from"), c.Query("to"), menuID)
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(http.StatusOK, stats)
}

func idAndNote(c *gin.Context) (id int64, note string, ok bool) {
	if id, ok = orderID(c); !ok {
		return 0, "", false
	}
	var req dto.NoteRequest
	ok = bind(c, &req)
	return id, req.Note, ok
}

func orderID(c *gin.Context) (int64, bool) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		fail(c, service.ErrOrderNotFound)
		return 0, false
	}
	return id, true
}

// bind reads a JSON body. An empty body is fine: every required field is
// checked later, and a note is optional.
func bind(c *gin.Context, target any) bool {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxBody)
	err := c.ShouldBindJSON(target)
	if err == nil || errors.Is(err, io.EOF) {
		return true
	}
	var tooBig *http.MaxBytesError
	if errors.As(err, &tooBig) {
		c.JSON(http.StatusRequestEntityTooLarge, gin.H{"code": "invalid", "error": "the request is too large"})
		return false
	}
	c.JSON(http.StatusBadRequest, gin.H{"code": "invalid", "error": "invalid request body"})
	return false
}

func fail(c *gin.Context, err error) {
	var known *service.Error
	if errors.As(err, &known) {
		c.JSON(known.Status, known)
		return
	}
	slog.Error("request failed", "method", c.Request.Method, "path", c.FullPath(), "error", err)
	c.JSON(http.StatusInternalServerError, gin.H{"code": "internal", "error": "something went wrong"})
}
