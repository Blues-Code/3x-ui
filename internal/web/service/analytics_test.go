package service

import (
	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"strconv"
	"testing"
	"time"
)

func TestAnalytics(t *testing.T) {
	initClientHwidTestDB(t)
	rec := seedHwidClient(t, 2)
	if err := database.GetDB().Create(&model.ClientInbound{ClientId: rec.Id, InboundId: 99}).Error; err != nil {
		t.Fatal(err)
	}
	t.Setenv("XUI_ANALYTICS", "true")
	t.Setenv("XUI_ALERT_BPS", "10")
	t.Setenv("XUI_DOMAIN_ACCOUNT_IDS", strconv.Itoa(rec.Id))
	dir := t.TempDir()
	stop, err := StartAnalytics(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if stop != nil {
			stop()
		}
		Gateway = nil
		analytics = nil
	}()
	ch, other := make(chan struct{}), make(chan struct{})
	Gateway = &DeviceGateway{Inbound: 99, active: map[<-chan struct{}]liveSession{ch: {rec.Id, 1, "Phone", "127.0.0.1"}, other: {rec.Id + 1, 2, "Tablet", "127.0.0.1"}, make(chan struct{}): {rec.Id, 1, "Phone", "127.0.0.1"}}}
	if Gateway.Observe(other) != nil {
		t.Fatal("unexpected meter")
	}
	Gateway.Observe(ch)("demo.test", 2, 3, true)
	now := time.Now()
	a := analytics
	a.recordUsage(map[string]volume{rec.Email: {150, 300, 0}}, now)
	if err = a.flush(now); err != nil {
		t.Fatal(err)
	}
	obj, err := AnalyticsSummary()
	if err != nil {
		t.Fatal(err)
	}
	row := obj["accounts"].([]any)[0].(map[string]any)
	if row["online"] != 1 || row["connections"] != 2 || row["alert"] != true || row["today"] != int64(450) {
		t.Fatal(row)
	}
	detail, err := AnalyticsDetail(rec.Id)
	if err != nil || len(detail["domains"].([]any)) != 1 {
		t.Fatal(err, detail)
	}
	stop()
	stop = nil
	t.Setenv("XUI_DOMAIN_ACCOUNT_IDS", "")
	stop, err = StartAnalytics(dir)
	if err != nil {
		t.Fatal(err)
	}
	var n int
	if err = analytics.db.QueryRow("SELECT COUNT(*) FROM usage WHERE domain!='*'").Scan(&n); err != nil || n != 0 {
		t.Fatal(n, err)
	}
	midnight := time.Date(now.Year()+1, 2, 1, 0, 0, 0, 0, usageZone)
	analytics.add(rec.Id, totalKey, volume{Up: 3}, midnight.Add(-time.Minute))
	analytics.add(rec.Id, totalKey, volume{Down: 4}, midnight)
	if err = analytics.flush(midnight); err != nil {
		t.Fatal(err)
	}
	obj, err = analytics.summary(midnight)
	if err != nil {
		t.Fatal(err)
	}
	row = obj["accounts"].([]any)[0].(map[string]any)
	if row["month"] != int64(4) || row["yesterday"] != int64(3) {
		t.Fatal(row)
	}
	detail, err = analytics.detail(rec.Id, midnight)
	if err != nil {
		t.Fatal(err)
	}
	if detail["hours"].([]usagePoint)[22].Up != 3 || detail["days"].([]usagePoint)[29].Down != 4 {
		t.Fatal(detail)
	}
}
