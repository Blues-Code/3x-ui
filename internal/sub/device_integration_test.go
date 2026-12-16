package sub

import (
	"encoding/base64"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/websocket"
	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/devicews"
	"github.com/mhsanaei/3x-ui/v3/internal/web/service"
)

// Explicit opt-in only: supply absolute paths to isolated test binaries.
func TestDeviceLoopback(t *testing.T) {
	caddy, xray := os.Getenv("TEST_CADDY"), os.Getenv("TEST_XRAY")
	if caddy == "" || xray == "" {
		t.Skip("requires TEST_CADDY and TEST_XRAY")
	}
	router, sub := initHwidSubRouter(t, 1)
	var ib model.Inbound
	db := database.GetDB()
	if err := db.Where("tag=?", "hwid-sub").First(&ib).Error; err != nil {
		t.Fatal(err)
	}
	g := &service.DeviceGateway{Inbound: ib.Id}
	service.Gateway = g
	defer func() { service.Gateway = nil }()
	listen := func() net.Listener {
		l, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		return l
	}
	echo := listen()
	defer echo.Close()
	go func() {
		c, e := echo.Accept()
		if e == nil {
			defer c.Close()
			io.Copy(c, c)
		}
	}()
	start := func(path string, config func(int) string, args ...string) int {
		l := listen()
		port := l.Addr().(*net.TCPAddr).Port
		l.Close()
		cmd := exec.Command(path, args...)
		cmd.Stdin = strings.NewReader(config(port))
		cmd.Env = append(os.Environ(), "HOME="+t.TempDir(), "XDG_CONFIG_HOME="+t.TempDir(), "XDG_DATA_HOME="+t.TempDir())
		cmd.Stderr = os.Stderr
		cmd.Stdout = os.Stdout
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
		for i := 0; i < 100; i++ {
			conn, err := net.DialTimeout("tcp", l.Addr().String(), 100*time.Millisecond)
			if err == nil {
				conn.Close()
				return port
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Fatal("loopback listener not ready")
		return 0
	}
	xp := start(xray, func(p int) string {
		return fmt.Sprintf(`{"log":{"loglevel":"warning"},"inbounds":[{"listen":"127.0.0.1","port":%d,"protocol":"vless","settings":{"clients":[{"id":"11111111-2222-4333-8444-555555555555"}],"decryption":"none"},"streamSettings":{"network":"ws","wsSettings":{"path":"/devices"}}}],"outbounds":[{"protocol":"freedom","settings":{"redirect":"127.0.0.1:%d","finalRules":[{"action":"allow","ip":["127.0.0.1"],"port":%d},{"action":"block","ip":["0.0.0.0/0","::/0"]}]}}]}`, p, echo.Addr().(*net.TCPAddr).Port, echo.Addr().(*net.TCPAddr).Port)
	}, "run", "-config", "stdin:", "-format", "json")
	gw := httptest.NewServer(devicews.Handler(fmt.Sprintf("ws://127.0.0.1:%d/devices", xp), g.Authorize))
	defer gw.Close()
	cp := start(caddy, func(p int) string {
		return fmt.Sprintf("{\n admin off\n auto_https off\n}\nhttp://127.0.0.1:%d {\n bind 127.0.0.1\n reverse_proxy /devices %s {\n header_up X-Device-Source {remote_host}\n }\n}\n", p, gw.URL)
	}, "run", "--config", "-", "--adapter", "caddyfile")
	if err := db.Model(&ib).Updates(map[string]any{"port": cp, "stream_settings": `{"network":"ws","security":"none","wsSettings":{"path":"/devices"}}`}).Error; err != nil {
		t.Fatal(err)
	}
	rec := requestSub(t, router, "GET", "/sub/"+sub, "device-test", "")
	body := rec.Body.String()
	if b, err := base64.StdEncoding.DecodeString(body); err == nil {
		body = string(b)
	}
	_, token, err := g.Credentials(sub, "device-test")
	if err != nil || token == "" || !strings.Contains(body, token) {
		t.Fatal("subscription did not issue device credential")
	}
	client, _, err := websocket.DefaultDialer.Dial(fmt.Sprintf("ws://127.0.0.1:%d/devices", cp), http.Header{"X-Device-Source": {"192.0.2.44"}})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	client.SetReadDeadline(time.Now().Add(6 * time.Second))
	id := uuid.MustParse(token)
	p := echo.Addr().(*net.TCPAddr).Port
	msg := append([]byte{0}, id[:]...)
	msg = append(msg, 0, 1, byte(p>>8), byte(p), 1, 127, 0, 0, 1, 'o', 'k')
	if err := client.WriteMessage(websocket.BinaryMessage, msg); err != nil {
		t.Fatal(err)
	}
	var got []byte
	for len(got) < 4 {
		_, data, err := client.ReadMessage()
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, data...)
	}
	if string(got) != "\x00\x00ok" {
		t.Fatal("bad echo")
	}
	var hw model.ClientHwid
	if err := db.Where("device_token=?", token).First(&hw).Error; err != nil || hw.SourceIP != "127.0.0.1" {
		t.Fatal("source not overwritten", err)
	}
	if err := g.Action(hw.Id, "block"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := client.ReadMessage(); err == nil || strings.Contains(err.Error(), "timeout") {
		t.Fatal("expected immediate close", err)
	}
}
