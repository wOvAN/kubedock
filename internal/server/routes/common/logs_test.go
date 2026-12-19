package common

import (
	"context"
	"fmt"
	"net"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/joyrex2001/kubedock/internal/server/httputil"
)

// A client that hangs up has to end the log stream it read: the read blocks,
// and net/http stops watching a connection that was hijacked.
func TestWatchHangup(t *testing.T) {
	gin.SetMode(gin.TestMode)
	done := make(chan struct{})
	r := gin.New()
	r.GET("/logs", func(c *gin.Context) {
		in, out, err := httputil.HijackConnection(c.Writer)
		if err != nil {
			t.Errorf("hijack: %s", err)
			return
		}
		defer in.Close()
		httputil.UpgradeConnection(c.Request, out)
		ctx, cancel := context.WithCancel(c.Request.Context())
		defer cancel()
		watchHangup(in, cancel)
		<-ctx.Done() // what the log read of a request waits for
		close(done)
	})
	srv := httptest.NewServer(r)
	defer srv.Close()

	conn, err := net.Dial("tcp", srv.Listener.Addr().String())
	if err != nil {
		t.Fatalf("dial: %s", err)
	}
	if _, err := fmt.Fprint(conn, "GET /logs HTTP/1.1\r\nHost: test\r\nConnection: Upgrade\r\nUpgrade: tcp\r\n\r\n"); err != nil {
		t.Fatalf("write: %s", err)
	}
	time.Sleep(200 * time.Millisecond) // let the handler get to its blocking read
	conn.Close()

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Error("the log stream of a client that hung up did not end")
	}
}
