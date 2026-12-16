package sub

import (
	"encoding/base64"
	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/web/service"
	"strings"
	"testing"
)

func TestDeviceGatewayBodies(t *testing.T) {
	router, id := initHwidSubRouter(t, 2)
	var ib model.Inbound
	if err := database.GetDB().Where("tag=?", "hwid-sub").First(&ib).Error; err != nil {
		t.Fatal(err)
	}
	if err := database.GetDB().Model(&ib).Update("stream_settings", `{"network":"ws","security":"none","wsSettings":{"path":"/devices"}}`).Error; err != nil {
		t.Fatal(err)
	}
	service.Gateway = &service.DeviceGateway{Inbound: ib.Id}
	defer func() { service.Gateway = nil }()
	for _, hw := range []string{"device-one", "device-two"} {
		for _, prefix := range []string{"/sub/", "/json/", "/clash/"} {
			rec := requestSub(t, router, "GET", prefix+id, hw, "")
			if rec.Code != 200 {
				t.Fatalf("%s status %d", prefix, rec.Code)
			}
			body := rec.Body.String()
			if b, err := base64.StdEncoding.DecodeString(body); err == nil {
				body = string(b)
			}
			parent, token, err := service.Gateway.Credentials(id, hw)
			if err != nil || token == "" || strings.Contains(body, parent) || !strings.Contains(body, token) || !strings.Contains(rec.Header().Get("Cache-Control"), "no-store") {
				t.Fatalf("%s missing private device credential or cache control: %v", prefix, err)
			}
		}
	}
}
