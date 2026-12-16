package http

import (
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	appdat "github.com/lcmps/retroxide/application/dat"
	"github.com/lcmps/retroxide/application/fault"
)

// maxDATUpload is the largest DAT upload, matching the importer's own limit.
const maxDATUpload = 128 << 20

type datHandler struct {
	dats appdat.AdminAPI
}

// registerDATRoutes mounts DAT administration, for administrators only. Requests from anyone
// else are refused before their body is read.
func registerDATRoutes(api *gin.RouterGroup, service appdat.AdminAPI) {
	handler := datHandler{dats: service}
	group := api.Group("/dat", requireService(service != nil), adminOnly)
	group.GET("", handler.list)
	group.POST("", handler.upload)
	group.POST("/refresh", handler.refresh)
	group.DELETE("/:id", handler.remove)
}

func (handler datHandler) list(c *gin.Context) {
	listing, err := handler.dats.List(c.Request.Context(), requesterFromContext(c))
	respondJSON(c, http.StatusOK, listing, err)
}

// upload takes a multipart form with the DAT as "file" and, optionally, the platform it is for
// as "platform", sent before the file.
func (handler datHandler) upload(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxDATUpload+multipartOverhead)
	reader, err := c.Request.MultipartReader()
	if err != nil {
		writeError(c, fault.Validation("send the DAT as a multipart form"))
		return
	}
	platform := ""
	for {
		part, err := reader.NextPart()
		if err != nil {
			writeError(c, fault.Validation("the DAT file is required"))
			return
		}
		switch part.FormName() {
		case "platform":
			value, err := io.ReadAll(io.LimitReader(part, 65))
			if err != nil || len(value) > 64 {
				part.Close()
				writeError(c, fault.Validation("unknown platform"))
				return
			}
			platform = strings.TrimSpace(string(value))
		case "file":
			file, err := handler.dats.Upload(c.Request.Context(), requesterFromContext(c), part, platform)
			part.Close()
			var tooLarge *http.MaxBytesError
			if errors.As(err, &tooLarge) {
				err = fault.UploadTooLarge(tooLarge.Limit, maxDATUpload)
			}
			respondJSON(c, http.StatusAccepted, file, err)
			return
		}
		part.Close()
	}
}

func (handler datHandler) refresh(c *gin.Context) {
	if err := handler.dats.Refresh(c.Request.Context(), requesterFromContext(c)); err != nil {
		writeError(c, err)
		return
	}
	c.Status(http.StatusAccepted)
}

func (handler datHandler) remove(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(c, fault.NotFound())
		return
	}
	respondNoContent(c, handler.dats.Delete(c.Request.Context(), requesterFromContext(c), id))
}
