package auth

import (
	"bufio"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// smtpDelivery is what fakeSMTPServer was told.
type smtpDelivery struct {
	auth, from, to string
	message        string
}

// fakeSMTPServer takes one delivery on a loopback port.
type fakeSMTPServer struct {
	rejectRecipient bool

	delivery smtpDelivery
	done     chan struct{} // closed once delivery is complete
}

// start listens and returns the port.
func (f *fakeSMTPServer) start(tb testing.TB) int {
	tb.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(tb, err)
	f.done = make(chan struct{})
	tb.Cleanup(func() {
		assert.NoError(tb, listener.Close())
		<-f.done
	})
	go func() {
		defer close(f.done)
		conn, err := listener.Accept()
		if err != nil {
			return // the test never connected
		}
		assert.NoError(tb, conn.SetDeadline(time.Now().Add(5*time.Second)))
		f.serve(conn)
		assert.NoError(tb, conn.Close())
	}()
	return listener.Addr().(*net.TCPAddr).Port
}

func (f *fakeSMTPServer) serve(conn net.Conn) {
	// A failed write shows as a failed SendMagicLink on the client's side.
	reply := func(line string) { _, _ = conn.Write([]byte(line + "\r\n")) }
	lines := bufio.NewScanner(conn)
	reply("220 fake ESMTP")
	for lines.Scan() {
		line := lines.Text()
		verb, _, _ := strings.Cut(line, " ")
		switch verb {
		case "EHLO":
			reply("250-fake")
			reply("250 AUTH PLAIN")
		case "AUTH":
			f.delivery.auth = strings.TrimPrefix(line, "AUTH PLAIN ")
			reply("235 ok")
		case "MAIL":
			f.delivery.from = line
			reply("250 ok")
		case "RCPT":
			if f.rejectRecipient {
				reply("550 no such user")
				continue
			}
			f.delivery.to = line
			reply("250 ok")
		case "DATA":
			reply("354 go on")
			for lines.Scan() && lines.Text() != "." {
				f.delivery.message += lines.Text() + "\n"
			}
			reply("250 ok")
		case "QUIT":
			reply("221 bye")
			return
		default:
			reply("500 unknown")
		}
	}
}
