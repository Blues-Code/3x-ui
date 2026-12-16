package service

import (
	"github.com/google/uuid"
	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"testing"
)

func TestDeviceGatewayLifecycle(t *testing.T) {
	initClientHwidTestDB(t)
	db := database.GetDB()
	rec := seedHwidClient(t, 2)
	if err := db.Create(&model.ClientInbound{ClientId: rec.Id, InboundId: 99}).Error; err != nil {
		t.Fatal(err)
	}
	g := &DeviceGateway{Inbound: 99}
	s := ClientService{}
	issue := func(h string) string {
		t.Helper()
		r, err := s.EnforceHwidForSubID(rec.SubID, HwidRequest{Hwid: h})
		if err != nil || !r.Allowed {
			t.Fatalf("registration: %+v %v", r, err)
		}
		p, d, err := g.Credentials(rec.SubID, h)
		if err != nil || p != rec.UUID || d == p || d == "" {
			t.Fatalf("issuance: %v", err)
		}
		return d
	}
	a, b := issue("device-a"), issue("device-b")
	if a == b || a != issue("device-a") {
		t.Fatal("unstable device identity")
	}
	if r, err := s.EnforceHwidForSubID(rec.SubID, HwidRequest{Hwid: "device-c"}); err != nil || r.Allowed {
		t.Fatal("third device admitted")
	}
	reject := func(token string) {
		t.Helper()
		if _, _, _, ok := g.Authorize(uuid.MustParse(token), "192.0.2.1"); ok {
			t.Fatal("unauthorized")
		}
	}
	reject(rec.UUID)
	open := func(token string) (<-chan struct{}, func(int64, int64)) {
		t.Helper()
		p, ch, finish, ok := g.Authorize(uuid.MustParse(token), "192.0.2.1")
		if !ok || uuid.UUID(p).String() != rec.UUID {
			t.Fatal("bad mapping")
		}
		return ch, finish
	}
	ch, finish := open(a)
	other, end := open(b)
	defer end(0, 0)
	var r model.ClientHwid
	if err := db.Where("device_token=?", a).First(&r).Error; err != nil || g.status(r).Connections != 1 || r.SourceIP != "192.0.2.1" {
		t.Fatal("missing session", err)
	}
	if err := g.Action(r.Id, "kick"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-ch:
	default:
		t.Fatal("not kicked")
	}
	finish(12, 34)
	if err := db.First(&r, r.Id).Error; err != nil || r.UploadBytes != 12 || r.DownloadBytes != 34 {
		t.Fatal("missing counters", err)
	}
	ch, finish = open(a)
	if err := g.Action(r.Id, "block"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-ch:
	default:
		t.Fatal("not blocked")
	}
	finish(0, 0)
	reject(a)
	if _, _, err := g.Credentials(rec.SubID, "device-a"); err == nil {
		t.Fatal("blocked renewal")
	}
	if err := g.Action(r.Id, "allow"); err != nil {
		t.Fatal(err)
	}
	ch, finish = open(a)
	if err := s.DeleteClientHwid(rec.Email, r.Id); err != nil {
		t.Fatal(err)
	}
	g.Reconcile()
	select {
	case <-ch:
	default:
		t.Fatal("not revoked")
	}
	finish(0, 0)
	reject(a)
	if issue("device-a") == a {
		t.Fatal("old credential revived")
	}
	select {
	case <-other:
		t.Fatal("sibling terminated")
	default:
	}
	if err := db.Model(rec).Update("uuid", uuid.NewString()).Error; err != nil {
		t.Fatal(err)
	}
	g.Reconcile()
	select {
	case <-other:
	default:
		t.Fatal("parent rotation not applied")
	}
	reject(b)
}
