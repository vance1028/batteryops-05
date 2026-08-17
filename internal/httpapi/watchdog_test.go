package httpapi

import (
	"net/http"
	"os"
	"testing"
	"time"
)

// requestPatience bounds every request this package's tests make. A handler that
// never returns is a finding in its own right, and without a bound the whole
// package would sit there until the -timeout deadline instead of saying so.
const requestPatience = 3 * time.Second

// TestMain gives the shared client a deadline so that a handler which never
// returns shows up as a failed request rather than as a stalled test binary.
func TestMain(m *testing.M) {
	http.DefaultClient.Timeout = requestPatience
	code := m.Run()
	http.DefaultClient.Timeout = 0
	os.Exit(code)
}
