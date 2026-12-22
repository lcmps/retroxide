package http

import (
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"

	"github.com/lcmps/retroxide/application/fault"
	appstorage "github.com/lcmps/retroxide/application/storage"
)

type storageHandler struct {
	storage appstorage.API
}

// registerStorageRoutes mounts storage usage and volume administration, for administrators
// only. Requests from anyone else are refused before their body is read.
func registerStorageRoutes(api *gin.RouterGroup, service appstorage.API) {
	handler := storageHandler{storage: service}
	group := api.Group("/storage", requireService(service != nil), adminOnly)
	group.GET("", handler.snapshot)
	group.GET("/history", handler.history)
	group.POST("/volumes", handler.add)
	group.PATCH("/volumes/:id", handler.update)
	group.DELETE("/volumes/:id", handler.remove)
	group.POST("/volumes/:id/drain", handler.drain)
	group.POST("/volumes/:id/undrain", handler.undrain)
	group.GET("/duplicates", handler.duplicates)
	group.POST("/duplicates/merge", handler.mergeDuplicates)
}

func (handler storageHandler) duplicates(c *gin.Context) {
	found, err := handler.storage.Duplicates(c.Request.Context(), requesterFromContext(c))
	respondJSON(c, http.StatusOK, found, err)
}

func (handler storageHandler) mergeDuplicates(c *gin.Context) {
	merged, err := handler.storage.MergeDuplicates(c.Request.Context(), requesterFromContext(c))
	respondJSON(c, http.StatusOK, merged, err)
}

func (handler storageHandler) snapshot(c *gin.Context) {
	snapshot, err := handler.storage.Snapshot(c.Request.Context(), requesterFromContext(c))
	respondJSON(c, http.StatusOK, snapshot, err)
}

type storageHistoryResponse struct {
	Items []appstorage.HistoryPoint `json:"items"`
}

func (handler storageHandler) history(c *gin.Context) {
	days := appstorage.HistoryDays
	if raw := c.Query("days"); raw != "" {
		var err error
		if days, err = strconv.Atoi(raw); err != nil || days < 1 || days > appstorage.HistoryDays {
			writeError(c, fault.Validation("days must be a number from 1 to 90"))
			return
		}
	}
	items, err := handler.storage.History(c.Request.Context(), requesterFromContext(c), days)
	if items == nil {
		items = []appstorage.HistoryPoint{}
	}
	respondJSON(c, http.StatusOK, storageHistoryResponse{Items: items}, err)
}

func (handler storageHandler) add(c *gin.Context) {
	var input appstorage.VolumeInput
	if !bindJSON(c, &input) {
		return
	}
	snapshot, err := handler.storage.AddVolume(c.Request.Context(), requesterFromContext(c), input)
	respondJSON(c, http.StatusCreated, snapshot, err)
}

func (handler storageHandler) update(c *gin.Context) {
	var input appstorage.VolumeInput
	if !bindJSON(c, &input) {
		return
	}
	snapshot, err := handler.storage.UpdateVolume(c.Request.Context(), requesterFromContext(c), c.Param("id"), input)
	respondJSON(c, http.StatusOK, snapshot, err)
}

func (handler storageHandler) remove(c *gin.Context) {
	snapshot, err := handler.storage.RemoveVolume(c.Request.Context(), requesterFromContext(c), c.Param("id"))
	respondJSON(c, http.StatusOK, snapshot, err)
}

func (handler storageHandler) drain(c *gin.Context) {
	snapshot, err := handler.storage.DrainVolume(c.Request.Context(), requesterFromContext(c), c.Param("id"))
	respondJSON(c, http.StatusOK, snapshot, err)
}

func (handler storageHandler) undrain(c *gin.Context) {
	snapshot, err := handler.storage.UndrainVolume(c.Request.Context(), requesterFromContext(c), c.Param("id"))
	respondJSON(c, http.StatusOK, snapshot, err)
}
