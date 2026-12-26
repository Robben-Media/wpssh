package outfmt

import (
	"strings"
	"testing"

	"github.com/rivo/uniseg"
)

// TestTableAlignsWideAndAccentedText checks that the second column starts at
// the same terminal cell in every row, whatever bytes the first one holds.
func TestTableAlignsWideAndAccentedText(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	type row struct {
		Name string `json:"name"`
		Mark string `json:"mark"`
	}
	var out strings.Builder
	names := []string{"abcde", "René", "Rene\u0301", "日本", "longer name"}
	rows := make([]row, len(names))
	for i, name := range names {
		rows[i] = row{name, "#"}
	}
	if err := NewWithWriter(false, false, "", &out).Format(rows); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")[2:]
	for i, line := range lines {
		before, _, _ := strings.Cut(line, "#")
		if got, want := uniseg.StringWidth(before), len("longer name  "); got != want {
			t.Errorf("%s: the second column starts at cell %d, want %d", names[i], got, want)
		}
	}
	if len(lines) != len(names) {
		t.Errorf("got %d rows, want %d:\n%s", len(lines), len(names), out.String())
	}
}
