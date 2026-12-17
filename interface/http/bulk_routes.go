package http

import (
	"encoding/json"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/lcmps/retroxide/application/fault"
	"github.com/lcmps/retroxide/application/rom"
	"github.com/lcmps/retroxide/domain/identity"
)

// bulkDownloadPath serves zips of many ROMs to a form the browser submits, authorized by the
// signed token in the form rather than a bearer token.
const bulkDownloadPath = "/api/v1/rom/bulk/download"

// BulkDownloads issues and verifies the short-lived tokens bulk zip downloads carry.
type BulkDownloads interface {
	Sign(requester identity.Requester) (token string, expiresAt time.Time, err error)
	Verify(token string) (identity.Requester, error)
}

type bulkHandler struct {
	bulk      rom.BulkAPI
	downloads BulkDownloads
}

func registerBulkRoutes(api *gin.RouterGroup, bulk rom.BulkAPI, downloads BulkDownloads) {
	handler := bulkHandler{bulk: bulk, downloads: downloads}
	group := api.Group("/rom/bulk", requireService(bulk != nil))
	group.POST("/download", requireService(downloads != nil), handler.download)
	signedIn := group.Group("", refuseClients)
	signedIn.POST("", handler.act)
	signedIn.POST("/preview", handler.preview)
	signedIn.POST("/download-token", requireService(downloads != nil), handler.downloadToken)
}

// refuseClients turns away client tokens, which may read every ROM but not act on many at once.
func refuseClients(c *gin.Context) {
	if requesterFromContext(c).Role == identity.RoleClient {
		writeError(c, fault.Forbidden())
		c.Abort()
		return
	}
	c.Next()
}

// selectionInput is a bulk request's selection: ROM IDs, or the library's search, platform and library,
// less any excluded ROMs.
type selectionInput struct {
	ROMIDs []string `json:"rom_ids"`
	Filter *struct {
		Search   *string `json:"search"`
		Platform *string `json:"platform"`
		Library  *string `json:"library"`
	} `json:"filter"`
	Exclude []string `json:"exclude"`
}

func (input selectionInput) selection() rom.Selection {
	selection := rom.Selection{ROMIDs: input.ROMIDs, Exclude: input.Exclude}
	if input.Filter != nil {
		selection.Filter = &rom.SelectionFilter{Search: input.Filter.Search, Platform: input.Filter.Platform, Library: input.Filter.Library}
	}
	return selection
}

type bulkActionRequest struct {
	Action    string         `json:"action"`
	Selection selectionInput `json:"selection"`
	LibraryID string         `json:"library_id"`
}

func (handler bulkHandler) act(c *gin.Context) {
	var input bulkActionRequest
	if !bindJSON(c, &input) {
		return
	}
	ctx, requester, selection := c.Request.Context(), requesterFromContext(c), input.Selection.selection()
	var result rom.BulkResultDTO
	var err error
	switch input.Action {
	case "delete":
		result, err = handler.bulk.Delete(ctx, requester, selection)
	case "compress":
		result, err = handler.bulk.Compress(ctx, requester, selection)
	case "rescrape":
		result, err = handler.bulk.Rescrape(ctx, requester, selection)
	case "dat_name":
		result, err = handler.bulk.ApplyDATNames(ctx, requester, selection)
	case "library_add":
		result, err = handler.bulk.AddToLibrary(ctx, requester, input.LibraryID, selection)
	case "library_remove":
		result, err = handler.bulk.RemoveFromLibrary(ctx, requester, input.LibraryID, selection)
	default:
		err = fault.Validation("action must be delete, compress, rescrape, dat_name, library_add or library_remove")
	}
	respondJSON(c, http.StatusOK, result, err)
}

type bulkPreviewRequest struct {
	Selection selectionInput `json:"selection"`
}

func (handler bulkHandler) preview(c *gin.Context) {
	var input bulkPreviewRequest
	if !bindJSON(c, &input) {
		return
	}
	preview, err := handler.bulk.Preview(c.Request.Context(), requesterFromContext(c), input.Selection.selection())
	respondJSON(c, http.StatusOK, preview, err)
}

type bulkDownloadTokenResponse struct {
	Token     string    `json:"token"`
	ExpiresAt time.Time `json:"expires_at"`
}

func (handler bulkHandler) downloadToken(c *gin.Context) {
	token, expiresAt, err := handler.downloads.Sign(requesterFromContext(c))
	if err != nil {
		writeError(c, fault.Internal(err))
		return
	}
	c.JSON(http.StatusCreated, bulkDownloadTokenResponse{Token: token, ExpiresAt: expiresAt.UTC()})
}

// download streams a zip to a form the browser submitted with a token and the selection as JSON,
// so the browser saves it as it would any download.
func (handler bulkHandler) download(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxJSONBodyBytes)
	if err := c.Request.ParseForm(); err != nil {
		writeError(c, fault.Validation("invalid download form"))
		return
	}
	requester, err := handler.downloads.Verify(c.Request.PostForm.Get("token"))
	if err != nil {
		writeError(c, err)
		return
	}
	var input selectionInput
	if err := json.Unmarshal([]byte(c.Request.PostForm.Get("selection")), &input); err != nil {
		writeError(c, fault.Validation("invalid selection"))
		return
	}
	output, err := handler.bulk.Download(c.Request.Context(), requester, input.selection())
	if err != nil {
		writeError(c, err)
		return
	}
	sent := writeDownload(c, output)
	if bodyWasServed(c) && output.Served != nil {
		output.Served(c.Request.Context(), sent)
	}
}
