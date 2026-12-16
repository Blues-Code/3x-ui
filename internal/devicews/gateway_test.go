package devicews

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestGateway(t *testing.T) {
	var hits atomic.Int32
	closed := make(chan struct{})
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.URL.Path != "/v" {
			t.Error("wrong upstream path")
		}
		var u websocket.Upgrader
		ws, err := u.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer ws.Close()
		defer close(closed)
		for {
			kind, b, err := ws.ReadMessage()
			if err != nil {
				return
			}
			if ws.WriteMessage(kind, b) != nil {
				return
			}
		}
	}))
	defer backend.Close()
	device, parent := [16]byte{1}, [16]byte{2}
	revoked := make(chan struct{})
	finished := make(chan [2]int64, 2)
	front := httptest.NewServer(Handler("ws"+backend.URL[4:]+"/v", func(id [16]byte, ip string) ([16]byte, <-chan struct{}, func(int64, int64), bool) {
		return parent, revoked, func(u, d int64) { finished <- [2]int64{u, d} }, id == device && ip == "192.0.2.1"
	}))
	defer front.Close()
	url := "ws" + front.URL[4:]
	for _, h := range []http.Header{nil, {"X-Device-Source": {"bad"}}, {"X-Device-Source": {"192.0.2.1"}, "Sec-WebSocket-Protocol": {"early"}}} {
		if c, res, _ := websocket.DefaultDialer.Dial(url, h); c != nil || res == nil || res.StatusCode != 400 {
			t.Fatal("expected rejection")
		}
	}
	connect := func() *websocket.Conn {
		c, _, err := websocket.DefaultDialer.Dial(url, http.Header{"X-Device-Source": {"192.0.2.1"}})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.Close() })
		c.SetReadDeadline(time.Now().Add(3 * time.Second))
		return c
	}
	expectClosed := func(c *websocket.Conn) {
		if _, _, err := c.ReadMessage(); err == nil || websocket.IsUnexpectedCloseError(err, 1006, 1000) {
			t.Fatalf("expected disconnect: %v", err)
		} else if e, ok := err.(interface{ Timeout() bool }); ok && e.Timeout() {
			t.Fatal(err)
		}
	}
	for _, bad := range [][]byte{append([]byte{0}, parent[:]...), append([]byte{1}, device[:]...)} {
		c := connect()
		c.WriteMessage(websocket.BinaryMessage, bad)
		expectClosed(c)
	}
	if hits.Load() != 0 {
		t.Fatal("unauthorized dial")
	}
	c := connect()
	packet := append(append([]byte{0}, device[:]...), 0, 1, 2, 3)
	for _, part := range [][]byte{packet[:3], packet[3:]} {
		if err := c.WriteMessage(websocket.BinaryMessage, part); err != nil {
			t.Fatal(err)
		}
	}
	got := make([]byte, len(packet))
	copy(packet[1:], parent[:])
	if _, err := io.ReadFull(&stream{conn: c}, got); err != nil || !bytes.Equal(got, packet) {
		t.Fatalf("echo mismatch: %x %v", got, err)
	}
	close(revoked)
	expectClosed(c)
	select {
	case <-closed:
	case <-time.After(time.Second):
		t.Fatal("upstream open")
	}
	select {
	case counts := <-finished:
		if counts != [2]int64{21, 21} {
			t.Fatal(counts)
		}
	case <-time.After(time.Second):
		t.Fatal("missing accounting")
	}
	front.Close()
	if len(finished) != 0 {
		t.Fatal("duplicate accounting")
	}
}
