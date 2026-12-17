package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"time"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/devicews"
	"github.com/mhsanaei/3x-ui/v3/internal/web/service"
)

// Opt-in, local-only. The public path belongs to Caddy, not this listener.
func startDeviceServer() error {
	raw := os.Getenv("XUI_DEVICE_INBOUND")
	if raw == "" {
		return nil
	}
	id, err := strconv.Atoi(raw)
	if err != nil || id <= 0 {
		return errors.New("invalid XUI_DEVICE_INBOUND")
	}
	var in model.Inbound
	if err := database.GetDB().First(&in, id).Error; err != nil {
		return err
	}
	var stream struct {
		Network    string
		Security   string
		WSSettings struct{ Path string }
	}
	if json.Unmarshal([]byte(in.StreamSettings), &stream) != nil || in.Protocol != "vless" || stream.Network != "ws" || (stream.Security != "" && stream.Security != "none") || in.NodeID != nil || in.Port < 1 || in.Port > 65535 {
		return errors.New("device gateway requires local plain VLESS WS behind TLS termination")
	}
	upstream := url.URL{Scheme: "ws", Host: fmt.Sprintf("127.0.0.1:%d", in.Port), Path: stream.WSSettings.Path}
	port, err := strconv.Atoi(os.Getenv("XUI_DEVICE_PORT"))
	if err != nil || port < 1 || port > 65535 || port == in.Port {
		return errors.New("invalid XUI_DEVICE_PORT")
	}
	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		return err
	}
	g := &service.DeviceGateway{Inbound: id}
	service.Gateway = g
	srv := http.Server{Handler: devicews.MeteredHandler(upstream.String(), g.Authorize, g.Observe), ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 30 * time.Second}
	go func() {
		if err := srv.Serve(ln); err != nil {
			log.Printf("device listener stopped: %v", err)
		}
	}()
	go func() {
		ticker := time.NewTicker(5 * time.Second)
		defer ticker.Stop()
		for range ticker.C {
			g.Reconcile()
		}
	}()
	return nil
}
