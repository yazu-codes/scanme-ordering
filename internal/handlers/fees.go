package handlers

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/yazu-codes/scanme-ordering.git/internal/dto"
	"github.com/yazu-codes/scanme-ordering.git/internal/middleware"
	"github.com/yazu-codes/scanme-ordering.git/internal/service"
)

type FeeHandler struct {
	Service *service.FeeService
}

func (h *FeeHandler) Report(c *gin.Context) {
	report, err := h.Service.Report(c.Request.Context(), c.Query("month"))
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(http.StatusOK, report)
}

func (h *FeeHandler) SetRate(c *gin.Context) {
	var req dto.SetFeeRequest
	if !bind(c, &req) {
		return
	}
	if err := h.Service.SetRate(c.Request.Context(), middleware.User(c), req); err != nil {
		fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}
