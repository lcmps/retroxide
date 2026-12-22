package http

import (
	"encoding/csv"
	"encoding/json"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"
	// The runtime image carries no zone files, so the audit filter's time zones come with the binary.
	_ "time/tzdata"

	"github.com/gin-gonic/gin"

	"github.com/lcmps/retroxide/application/audit"
	"github.com/lcmps/retroxide/application/fault"
	auditdomain "github.com/lcmps/retroxide/domain/audit"
)

const defaultAuditPageSize = 50

// auditCSVColumns are the export's columns, in order.
var auditCSVColumns = []string{"at", "actor_kind", "actor_id", "actor_name", "action", "target_type", "target_id", "target_name", "ip", "request_id", "details"}

type auditHandler struct {
	audit audit.API
}

// registerAuditRoutes mounts the audit log; the service allows administrators only.
func registerAuditRoutes(api *gin.RouterGroup, service audit.API) {
	handler := auditHandler{audit: service}
	group := api.Group("/audit", requireService(service != nil))
	group.GET("", handler.list)
	group.GET("/export.csv", handler.export)
}

func (handler auditHandler) list(c *gin.Context) {
	filter, err := auditFilterFromQuery(c)
	if err != nil {
		writeError(c, err)
		return
	}
	limit := defaultAuditPageSize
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
	page, err := handler.audit.List(c.Request.Context(), requesterFromContext(c), filter, limit, cursor)
	respondJSON(c, http.StatusOK, page, err)
}

// export streams matching events as CSV. Headers are sent with the first row, so a refusal or a
// failure before any row is still an ordinary error response.
func (handler auditHandler) export(c *gin.Context) {
	filter, err := auditFilterFromQuery(c)
	if err != nil {
		writeError(c, err)
		return
	}
	// The file is named by the reader's day, like the dates it was filtered by.
	zone, _ := readerZone(c)
	writer := csv.NewWriter(c.Writer)
	started := false
	begin := func() error {
		started = true
		header := c.Writer.Header()
		header.Set("Content-Type", "text/csv; charset=utf-8")
		header.Set("Content-Disposition", `attachment; filename="retroxide-audit-`+time.Now().In(zone).Format("2006-01-02")+`.csv"`)
		header.Set("Cache-Control", "no-store")
		c.Status(http.StatusOK)
		return writer.Write(auditCSVColumns)
	}
	err = handler.audit.Export(c.Request.Context(), requesterFromContext(c), filter, func(event audit.EventDTO) error {
		if !started {
			if err := begin(); err != nil {
				return err
			}
		}
		return writer.Write(auditCSVRow(event))
	})
	if err == nil && !started {
		err = begin()
	}
	if err != nil {
		if !started {
			writeError(c, err)
			return
		}
		// The response is under way: all that is left is to stop it short.
		slog.WarnContext(c.Request.Context(), "audit export stopped early", "error", err)
		_ = c.Error(err)
		return
	}
	writer.Flush()
	if err := writer.Error(); err != nil {
		_ = c.Error(err)
	}
}

func auditCSVRow(event audit.EventDTO) []string {
	details := ""
	if len(event.Details) > 0 {
		if encoded, err := json.Marshal(event.Details); err == nil {
			details = string(encoded)
		}
	}
	row := []string{
		event.At, event.ActorKind, event.ActorID, event.ActorName, event.Action,
		event.TargetType, event.TargetID, event.TargetName, event.IP, event.RequestID, details,
	}
	for index, cell := range row {
		row[index] = neutralizeFormula(cell)
	}
	return row
}

// neutralizeFormula keeps spreadsheet programs from running a cell as a formula: names and
// titles are chosen by users, and one starting with "=" would otherwise run when the export is
// opened.
func neutralizeFormula(cell string) string {
	if cell != "" && strings.ContainsRune("=+-@\t\r", rune(cell[0])) {
		return "'" + cell
	}
	return cell
}

// readerZone is the IANA time zone named by "tz", such as America/Sao_Paulo, or UTC without one.
func readerZone(c *gin.Context) (*time.Location, error) {
	name := strings.TrimSpace(c.Query("tz"))
	if name == "" {
		return time.UTC, nil
	}
	zone, err := time.LoadLocation(name)
	if err != nil || name == "Local" {
		return nil, fault.Validation("tz must be an IANA time zone, such as America/Sao_Paulo")
	}
	return zone, nil
}

// auditFilterFromQuery reads the filter from the query string. Dates are RFC 3339 times or
// plain days (YYYY-MM-DD); a plain "to" day includes that whole day. Plain days are read in
// the IANA time zone named by "tz", such as America/Sao_Paulo, or in UTC without one, so a
// day means the reader's day and not the server's.
func auditFilterFromQuery(c *gin.Context) (auditdomain.Filter, error) {
	filter := auditdomain.Filter{
		ActorID:    strings.TrimSpace(c.Query("actor")),
		Action:     strings.TrimSpace(c.Query("action")),
		TargetType: strings.TrimSpace(c.Query("target_type")),
		TargetID:   strings.TrimSpace(c.Query("target_id")),
	}
	zone, err := readerZone(c)
	if err != nil {
		return auditdomain.Filter{}, err
	}
	for _, bound := range []struct {
		name   string
		target **time.Time
		endOf  bool
	}{{"from", &filter.From, false}, {"to", &filter.To, true}} {
		raw := strings.TrimSpace(c.Query(bound.name))
		if raw == "" {
			continue
		}
		at, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			day, dayErr := time.ParseInLocation(time.DateOnly, raw, zone)
			if dayErr != nil {
				return auditdomain.Filter{}, fault.Validation(bound.name + " must be a date (YYYY-MM-DD) or an RFC 3339 time")
			}
			at = day
			if bound.endOf {
				at = day.AddDate(0, 0, 1)
			}
		}
		*bound.target = &at
	}
	return filter, nil
}
