// Package devicews authenticates the first VLESS request on a binary WS stream.
package devicews

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/netip"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

// Handler must only be mounted behind a trusted proxy that replaces X-Device-Source.
// upstream is a fixed local websocket endpoint, never taken from the request.
func Handler(upstream string, authorize func(id [16]byte, ip string) (parent [16]byte, revoked <-chan struct{}, finish func(up, down int64), ok bool)) http.Handler {
	return MeteredHandler(upstream, authorize, nil)
}

// MeteredHandler asks observe once per authorized session. Return nil to
// disable parsing. Reports are serialized per session and must return promptly.
func MeteredHandler(upstream string, authorize func(id [16]byte, ip string) (parent [16]byte, revoked <-chan struct{}, finish func(up, down int64), ok bool), observe func(revoked <-chan struct{}) func(domain string, up, down int64, opened bool)) http.Handler {
	upgrade := websocket.Upgrader{HandshakeTimeout: 5 * time.Second}
	dial := websocket.Dialer{HandshakeTimeout: 5 * time.Second}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ip, err := netip.ParseAddr(r.Header.Get("X-Device-Source"))
		if err != nil || ip.Zone() != "" || len(r.Header.Values("X-Device-Source")) != 1 || len(r.Header.Values("Sec-WebSocket-Protocol")) != 0 {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		client, err := upgrade.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer client.Close()
		client.SetReadLimit(4 << 20)
		client.SetReadDeadline(time.Now().Add(10 * time.Second))
		src := &stream{conn: client}
		var header [17]byte
		if _, err := io.ReadFull(src, header[:]); err != nil || header[0] != 0 {
			return
		}
		parent, revoked, finish, ok := authorize([16]byte(header[1:]), ip.Unmap().String())
		if !ok {
			return
		}
		var up, down int64
		defer func() { finish(up, down) }()
		var meter *sessionMeter
		if observe != nil {
			if report := observe(revoked); report != nil {
				meter = &sessionMeter{report: report}
				defer meter.flush()
			}
		}
		copy(header[1:], parent[:])
		select {
		case <-revoked:
			return
		default:
		}
		ctx, cancel := context.WithCancel(r.Context())
		defer cancel()
		go func() {
			select {
			case <-revoked:
				cancel()
			case <-ctx.Done():
			}
		}()
		server, _, err := dial.DialContext(ctx, upstream, nil)
		if err != nil {
			return
		}
		defer server.Close()
		server.SetReadLimit(4 << 20)
		client.SetReadDeadline(time.Time{})
		idle := time.AfterFunc(5*time.Minute, cancel)
		defer idle.Stop()
		stop := context.AfterFunc(ctx, func() { client.Close(); server.Close() })
		defer stop()
		var wg sync.WaitGroup
		wg.Add(2)
		relay := func(dst *websocket.Conn, in io.Reader, total *int64) {
			defer wg.Done()
			defer cancel()
			buf := make([]byte, 32<<10)
			for ctx.Err() == nil {
				n, err := in.Read(buf)
				if n > 0 {
					select {
					case <-revoked:
						return
					default:
					}
					dst.SetWriteDeadline(time.Now().Add(30 * time.Second))
					if dst.WriteMessage(websocket.BinaryMessage, buf[:n]) != nil {
						return
					}
					*total += int64(n)
					if meter != nil {
						meter.record(buf[:n], total == &up)
					}
					idle.Reset(5 * time.Minute)
				}
				if err != nil {
					return
				}
			}
		}
		go relay(server, io.MultiReader(bytes.NewReader(header[:]), src), &up)
		go relay(client, &stream{conn: server}, &down)
		wg.Wait()
	})
}

type stream struct {
	conn    *websocket.Conn
	current io.Reader
}

func (s *stream) Read(p []byte) (int, error) {
	for {
		if s.current == nil {
			kind, r, err := s.conn.NextReader()
			if err != nil {
				return 0, err
			}
			if kind != websocket.BinaryMessage {
				return 0, errors.New("binary message required")
			}
			s.current = r
		}
		n, err := s.current.Read(p)
		if err != io.EOF {
			return n, err
		}
		s.current = nil
		if n > 0 {
			return n, nil
		}
	}
}
