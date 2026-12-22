package http

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/lcmps/retroxide/application/fault"
)

// servedCatalog is a translation catalog as sent: its bytes, gzipped once, and a tag naming
// its content.
type servedCatalog struct {
	plain, gzipped []byte
	etag           string
}

// registerLocaleRoutes serves the embedded translation catalogs, keyed by locale tag. Browsers
// check their copy on each load and are told it still holds with a bodiless 304, so the text
// of an upgrade shows at once, and a catalog is compressed once rather than for every request.
func registerLocaleRoutes(api *gin.RouterGroup, catalogs map[string][]byte) {
	served := make(map[string]servedCatalog, len(catalogs))
	for locale, catalog := range catalogs {
		sum := sha256.Sum256(catalog)
		entry := servedCatalog{plain: catalog, etag: `"` + hex.EncodeToString(sum[:8]) + `"`}
		var compressed bytes.Buffer
		writer, _ := gzip.NewWriterLevel(&compressed, gzip.BestCompression)
		if _, err := writer.Write(catalog); err == nil && writer.Close() == nil {
			entry.gzipped = compressed.Bytes()
		}
		served[locale] = entry
	}
	api.GET("/i18n/:locale", func(c *gin.Context) {
		catalog, ok := served[c.Param("locale")]
		if !ok {
			writeError(c, fault.NotFound())
			return
		}
		header := c.Writer.Header()
		header.Set("Cache-Control", "no-cache")
		header.Set("ETag", catalog.etag)
		header.Add("Vary", "Accept-Encoding")
		if c.GetHeader("If-None-Match") == catalog.etag {
			c.Status(http.StatusNotModified)
			return
		}
		if catalog.gzipped != nil && acceptsGzip(c.Request) {
			header.Set("Content-Encoding", "gzip")
			c.Data(http.StatusOK, "application/json", catalog.gzipped)
			return
		}
		c.Data(http.StatusOK, "application/json", catalog.plain)
	})
}
