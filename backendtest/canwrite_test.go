package backendtest

import (
	"os"
	"testing"
)

// TestCanWrite_ViewStartsInsideAPage lends canWrite views of less than a page
// that start inside a read-only page. Steps of one page from the first byte
// never leave that page, so only the probe of the last byte can find the
// writable page the first view ends in.
func TestCanWrite_ViewStartsInsideAPage(t *testing.T) {
	page := os.Getpagesize()
	m, unmap, err := mapFrozenHead(make([]byte, 2*page))
	if err != nil {
		t.Fatalf("map a read-only page before a writable one: %v", err)
	}
	t.Cleanup(func() {
		if err := unmap(); err != nil {
			t.Errorf("release the mapping: %v", err)
		}
	})

	for _, tc := range []struct {
		name       string
		start, end int
		want       bool
	}{
		{name: "ends in the writable page", start: page / 2, end: page + 1, want: true},
		{name: "ends in the read-only page", start: page / 2, end: page, want: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := canWrite(m[tc.start:tc.end]); got != tc.want {
				t.Errorf("canWrite(bytes %d to %d, page size %d) = %v, want %v", tc.start, tc.end, page, got, tc.want)
			}
		})
	}
}
