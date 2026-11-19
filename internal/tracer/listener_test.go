package tracer

import (
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Active is the TUI's live signal: it counts traced apps connected to the
// listener, and drops back to zero when the app exits and its socket closes.
func TestListenerActiveTracksConnections(t *testing.T) {
	// Short path: macOS refuses a unix socket path over ~104 bytes, so the
	// test's own temp dir is not usable here.
	dir, err := os.MkdirTemp("", "cadr")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	cfg := Config{Protocol: "uds", Socket: filepath.Join(dir, "t.sock")}
	l, err := StartListenerWithConfig(cfg, func(Event) {})
	if err != nil {
		t.Fatalf("start listener: %v", err)
	}
	defer l.Close()

	if got := l.Active(); got != 0 {
		t.Fatalf("Active() = %d before any app connected, want 0", got)
	}

	conn, err := net.Dial("unix", cfg.Socket)
	if err != nil {
		t.Fatalf("dial listener: %v", err)
	}
	waitForActive(t, l, 1)
	if got := l.Active(); got != 1 {
		t.Fatalf("Active() = %d with one app connected, want 1", got)
	}

	conn.Close()
	waitForActive(t, l, 0)
}

func waitForActive(t *testing.T, l *Listener, want int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if l.Active() == want {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("Active() = %d, want %d", l.Active(), want)
}
