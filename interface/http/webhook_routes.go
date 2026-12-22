package http

import (
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"

	"github.com/lcmps/retroxide/application/fault"
	"github.com/lcmps/retroxide/application/notifications"
	notificationsdomain "github.com/lcmps/retroxide/domain/notifications"
)

const defaultDeliveriesPageSize = 20

type webhookHandler struct {
	webhooks notifications.API
}

// registerWebhookRoutes mounts webhook administration, for administrators only. Requests from
// anyone else are refused before their body is read.
func registerWebhookRoutes(api *gin.RouterGroup, service notifications.API) {
	handler := webhookHandler{webhooks: service}
	group := api.Group("/webhooks", requireService(service != nil), adminOnly)
	group.GET("", handler.list)
	group.POST("", handler.create)
	group.PATCH("/:id", handler.update)
	group.DELETE("/:id", handler.delete)
	group.POST("/:id/rotate-secret", handler.rotateSecret)
	group.POST("/:id/test", handler.test)
	group.GET("/:id/deliveries", handler.deliveries)
	group.POST("/deliveries/:id/retry", handler.retryDelivery)
}

func adminOnly(c *gin.Context) {
	if !requesterFromContext(c).IsAdmin() {
		writeError(c, fault.Forbidden())
		c.Abort()
		return
	}
	c.Next()
}

type webhookListResponse struct {
	Items []notifications.EndpointDTO `json:"items"`
	// Events are the actions a webhook can be sent, which the form offers.
	Events []notificationsdomain.Event `json:"events"`
}

func (handler webhookHandler) list(c *gin.Context) {
	items, err := handler.webhooks.List(c.Request.Context(), requesterFromContext(c))
	respondJSON(c, http.StatusOK, webhookListResponse{Items: items, Events: notificationsdomain.Events()}, err)
}

func (handler webhookHandler) create(c *gin.Context) {
	var input notifications.EndpointInput
	if !bindJSON(c, &input) {
		return
	}
	endpoint, err := handler.webhooks.Create(c.Request.Context(), requesterFromContext(c), input)
	respondJSON(c, http.StatusCreated, endpoint, err)
}

func (handler webhookHandler) update(c *gin.Context) {
	var input notifications.EndpointInput
	if !bindJSON(c, &input) {
		return
	}
	endpoint, err := handler.webhooks.Update(c.Request.Context(), requesterFromContext(c), c.Param("id"), input)
	respondJSON(c, http.StatusOK, endpoint, err)
}

func (handler webhookHandler) delete(c *gin.Context) {
	respondNoContent(c, handler.webhooks.Delete(c.Request.Context(), requesterFromContext(c), c.Param("id")))
}

func (handler webhookHandler) rotateSecret(c *gin.Context) {
	endpoint, err := handler.webhooks.RotateSecret(c.Request.Context(), requesterFromContext(c), c.Param("id"))
	respondJSON(c, http.StatusOK, endpoint, err)
}

func (handler webhookHandler) test(c *gin.Context) {
	result, err := handler.webhooks.Test(c.Request.Context(), requesterFromContext(c), c.Param("id"))
	respondJSON(c, http.StatusOK, result, err)
}

func (handler webhookHandler) deliveries(c *gin.Context) {
	limit := defaultDeliveriesPageSize
	if raw := c.Query("limit"); raw != "" {
		var err error
		if limit, err = strconv.Atoi(raw); err != nil || limit < 1 {
			writeError(c, fault.Validation("limit must be a positive number"))
			return
		}
	}
	var cursor *string
	if raw := c.Query("cursor"); raw != "" {
		cursor = &raw
	}
	page, err := handler.webhooks.Deliveries(c.Request.Context(), requesterFromContext(c), c.Param("id"), limit, cursor)
	respondJSON(c, http.StatusOK, page, err)
}

func (handler webhookHandler) retryDelivery(c *gin.Context) {
	deliveryID, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		writeError(c, fault.NotFound())
		return
	}
	respondNoContent(c, handler.webhooks.RetryDelivery(c.Request.Context(), requesterFromContext(c), deliveryID))
}
