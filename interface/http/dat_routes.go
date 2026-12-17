package http

import (
	"encoding/csv"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	appdat "github.com/lcmps/retroxide/application/dat"
	"github.com/lcmps/retroxide/application/fault"
)

// maxDATUpload is the largest DAT upload, matching the importer's own limit.
const maxDATUpload = 128 << 20

type datHandler struct {
	dats       appdat.AdminAPI
	collection appdat.CollectionAPI
}

// registerDATRoutes mounts completeness, for everyone signed in, and DAT administration, for
// administrators only. Client tokens are refused all of them, and requests from anyone else
// are refused before their body is read.
func registerDATRoutes(api *gin.RouterGroup, service appdat.AdminAPI, collection appdat.CollectionAPI) {
	handler := datHandler{dats: service, collection: collection}
	group := api.Group("/dat", refuseClients)
	group.GET("/completeness", requireService(collection != nil), handler.completeness)
	group.GET("/missing", requireService(collection != nil), handler.missing)
	group.GET("/missing.csv", requireService(collection != nil), handler.exportMissing)
	admin := group.Group("", requireService(service != nil), adminOnly)
	admin.GET("", handler.list)
	admin.POST("", handler.upload)
	admin.POST("/refresh", handler.refresh)
	admin.DELETE("/:id", handler.remove)
}

// completenessQuery reads region, include (flags, comma separated), and for the missing list
// platform, q, limit and cursor.
func completenessQuery(c *gin.Context) (appdat.CompletenessQuery, error) {
	query := appdat.CompletenessQuery{
		Platform: c.Query("platform"), Region: c.Query("region"), Search: c.Query("q"), Cursor: c.Query("cursor"),
	}
	if raw := c.Query("include"); raw != "" {
		query.Include = strings.Split(raw, ",")
	}
	if raw := c.Query("limit"); raw != "" {
		limit, err := strconv.Atoi(raw)
		if err != nil || limit < 1 {
			return query, fault.Validation("limit must be from 1 to 200")
		}
		query.Limit = limit
	}
	return query, nil
}

type completenessResponse struct {
	Items []appdat.PlatformCompleteness `json:"items"`
}

func (handler datHandler) completeness(c *gin.Context) {
	query, err := completenessQuery(c)
	if err != nil {
		writeError(c, err)
		return
	}
	items, err := handler.collection.Completeness(c.Request.Context(), requesterFromContext(c), query)
	respondJSON(c, http.StatusOK, completenessResponse{Items: items}, err)
}

func (handler datHandler) missing(c *gin.Context) {
	query, err := completenessQuery(c)
	if err != nil {
		writeError(c, err)
		return
	}
	page, err := handler.collection.Missing(c.Request.Context(), requesterFromContext(c), query)
	respondJSON(c, http.StatusOK, page, err)
}

// missingCSVColumns heads the missing list's export: a row per title, its games and their regions
// and flags joined by "; ".
var missingCSVColumns = []string{"title", "missing_discs", "discs", "games", "regions", "flags", "dat", "dat_version"}

// exportMissing streams a platform's whole missing list, with the same filters as the list, as
// CSV. A refusal, such as a platform without a DAT, comes before any row as an ordinary error.
func (handler datHandler) exportMissing(c *gin.Context) {
	query, err := completenessQuery(c)
	if err != nil {
		writeError(c, err)
		return
	}
	writer := csv.NewWriter(c.Writer)
	var dat appdat.DATSummary
	started := false
	err = handler.collection.ExportMissing(c.Request.Context(), requesterFromContext(c), query, func(platform string, summary appdat.DATSummary) error {
		started, dat = true, summary
		header := c.Writer.Header()
		header.Set("Content-Type", "text/csv; charset=utf-8")
		header.Set("Content-Disposition", `attachment; filename="retroxide-missing-`+fileNamePart(platform)+"-"+time.Now().UTC().Format("2006-01-02")+`.csv"`)
		header.Set("Cache-Control", "no-store")
		c.Status(http.StatusOK)
		return writer.Write(missingCSVColumns)
	}, func(title appdat.MissingTitle) error {
		return writer.Write(missingCSVRow(title, dat))
	})
	if err != nil {
		if !started {
			writeError(c, err)
			return
		}
		slog.WarnContext(c.Request.Context(), "missing list export stopped early", "error", err)
		_ = c.Error(err)
		return
	}
	writer.Flush()
	if err := writer.Error(); err != nil {
		_ = c.Error(err)
	}
}

func missingCSVRow(title appdat.MissingTitle, dat appdat.DATSummary) []string {
	var games, regions, flags []string
	seen := map[string]bool{}
	add := func(list *[]string, kind, value string) {
		if !seen[kind+value] {
			seen[kind+value] = true
			*list = append(*list, value)
		}
	}
	for _, game := range title.Games {
		games = append(games, game.Name)
		for _, region := range game.Regions {
			add(&regions, "r", region)
		}
		for _, flag := range game.Flags {
			add(&flags, "f", flag)
		}
	}
	missingDiscs := make([]string, len(title.MissingDiscs))
	for index, disc := range title.MissingDiscs {
		missingDiscs[index] = strconv.Itoa(disc)
	}
	discs := ""
	if title.Discs > 0 {
		discs = strconv.Itoa(title.Discs)
	}
	row := []string{
		title.Title, strings.Join(missingDiscs, "; "), discs, strings.Join(games, "; "),
		strings.Join(regions, "; "), strings.Join(flags, "; "), dat.Name, dat.Version,
	}
	for index, cell := range row {
		row[index] = neutralizeFormula(cell)
	}
	return row
}

// fileNamePart keeps the letters, digits and dashes of value, for a download's file name.
func fileNamePart(value string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' {
			return r
		}
		return -1
	}, value)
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
