package outfmt

import (
	"fmt"
	"io"
	"strings"

	"github.com/rivo/uniseg"
)

// formatTable writes data as a colored, aligned table.
func formatTable(w io.Writer, data any) error {
	rows, headers := toRows(data)
	if len(headers) == 0 || len(rows) == 0 {
		return nil
	}

	// Calculate column widths
	widths := make([]int, len(headers))
	for i, h := range headers {
		widths[i] = uniseg.StringWidth(h)
	}
	for _, row := range rows {
		for i, val := range row {
			if i >= len(widths) {
				break
			}
			s := fmt.Sprint(val)
			widths[i] = max(widths[i], uniseg.StringWidth(s))
		}
	}

	colors := newColorHelper()

	// Print header
	headerParts := make([]string, len(headers))
	for i, h := range headers {
		headerParts[i] = strings.ToUpper(h) + padding(h, widths[i])
	}
	fmt.Fprintln(w, colors.Header(strings.Join(headerParts, "  ")))

	// Print separator
	sepParts := make([]string, len(headers))
	for i, width := range widths {
		sepParts[i] = strings.Repeat("-", width)
	}
	fmt.Fprintln(w, strings.Join(sepParts, "  "))

	// Print rows
	for _, row := range rows {
		parts := make([]string, len(headers))
		for i, val := range row {
			if i >= len(headers) {
				break
			}
			s := fmt.Sprint(val)
			// Color codes take no width, so pad by the plain text.
			parts[i] = colors.StatusColor(s) + padding(s, widths[i])
		}
		fmt.Fprintln(w, strings.Join(parts, "  "))
	}

	return nil
}

// padding returns the spaces that fill s up to width terminal cells.
func padding(s string, width int) string {
	return strings.Repeat(" ", max(0, width-uniseg.StringWidth(s)))
}
