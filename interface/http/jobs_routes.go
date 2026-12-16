package http

import (
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"

	"github.com/lcmps/retroxide/application/fault"
	"github.com/lcmps/retroxide/application/jobs"
	jobsdomain "github.com/lcmps/retroxide/domain/jobs"
)

const defaultJobsPageSize = 50

type jobsHandler struct {
	jobs jobs.API
}

// registerJobsRoutes mounts the jobs page's API; the service allows administrators only.
func registerJobsRoutes(api *gin.RouterGroup, service jobs.API) {
	handler := jobsHandler{jobs: service}
	group := api.Group("/jobs", requireService(service != nil))
	group.GET("", handler.list)
	group.GET("/summary", handler.summary)
	group.POST("/failed/retry", handler.retryFailed)
	group.DELETE("/failed", handler.clearFailed)
	group.POST("/:id/retry", handler.retry)
	group.POST("/:id/cancel", handler.cancel)
	group.DELETE("/:id", handler.dismiss)
}

func (handler jobsHandler) summary(c *gin.Context) {
	summary, err := handler.jobs.Summary(c.Request.Context(), requesterFromContext(c))
	respondJSON(c, http.StatusOK, summary, err)
}

func (handler jobsHandler) list(c *gin.Context) {
	state, err := jobs.ParseState(c.Query("state"))
	if err != nil {
		writeError(c, err)
		return
	}
	kind, err := jobs.ParseKind(c.Query("kind"))
	if err != nil {
		writeError(c, err)
		return
	}
	limit := defaultJobsPageSize
	if raw := c.Query("limit"); raw != "" {
		if limit, err = strconv.Atoi(raw); err != nil || limit < 1 {
			writeError(c, fault.Validation("limit must be a positive number"))
			return
		}
	}
	var cursor *string
	if raw := c.Query("cursor"); raw != "" {
		cursor = &raw
	}
	page, err := handler.jobs.List(c.Request.Context(), requesterFromContext(c), state, kind, limit, cursor)
	respondJSON(c, http.StatusOK, page, err)
}

func (handler jobsHandler) retry(c *gin.Context) {
	respondNoContent(c, handler.jobs.Retry(c.Request.Context(), requesterFromContext(c), c.Param("id")))
}

type cancelResponse struct {
	Outcome jobsdomain.CancelOutcome `json:"outcome"`
}

func (handler jobsHandler) cancel(c *gin.Context) {
	outcome, err := handler.jobs.Cancel(c.Request.Context(), requesterFromContext(c), c.Param("id"))
	respondJSON(c, http.StatusOK, cancelResponse{Outcome: outcome}, err)
}

func (handler jobsHandler) dismiss(c *gin.Context) {
	respondNoContent(c, handler.jobs.Dismiss(c.Request.Context(), requesterFromContext(c), c.Param("id")))
}

type countResponse struct {
	Count int `json:"count"`
}

func (handler jobsHandler) retryFailed(c *gin.Context) {
	kind, err := jobs.ParseKind(c.Query("kind"))
	if err != nil {
		writeError(c, err)
		return
	}
	count, err := handler.jobs.RetryFailed(c.Request.Context(), requesterFromContext(c), kind)
	respondJSON(c, http.StatusOK, countResponse{Count: count}, err)
}

func (handler jobsHandler) clearFailed(c *gin.Context) {
	kind, err := jobs.ParseKind(c.Query("kind"))
	if err != nil {
		writeError(c, err)
		return
	}
	count, err := handler.jobs.ClearFailed(c.Request.Context(), requesterFromContext(c), kind)
	respondJSON(c, http.StatusOK, countResponse{Count: count}, err)
}
