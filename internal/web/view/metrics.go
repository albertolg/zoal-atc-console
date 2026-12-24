package view

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	webmodel "github.com/x-z7a/zoal-atc-console/internal/web/model"
)

// Metrics writes the Prometheus text format by hand: the alternative is a
// dependency for a handful of gauges, and the format is a few lines of
// printing.
func Metrics(c *gin.Context, metrics webmodel.Metrics) {
	c.Header("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	c.String(http.StatusOK, "%s", Prometheus(metrics))
}

// Prometheus is metrics in the text exposition format.
func Prometheus(metrics webmodel.Metrics) string {
	var out strings.Builder
	for _, family := range metrics.Families {
		_, _ = fmt.Fprintf(&out, "# HELP %s %s\n# TYPE %s %s\n", family.Name, family.Help, family.Name, family.Kind)
		for _, sample := range family.Samples {
			out.WriteString(family.Name)
			if len(sample.Labels) > 0 {
				out.WriteByte('{')
				for i, label := range sample.Labels {
					if i > 0 {
						out.WriteByte(',')
					}
					_, _ = fmt.Fprintf(&out, "%s=%q", label.Name, label.Value)
				}
				out.WriteByte('}')
			}
			out.WriteByte(' ')
			out.WriteString(strconv.FormatFloat(sample.Value, 'f', -1, 64))
			out.WriteByte('\n')
		}
	}
	return out.String()
}
