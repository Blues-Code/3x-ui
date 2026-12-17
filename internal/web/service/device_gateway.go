package service

import (
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/logger"
	"gorm.io/gorm"
)

// One local VLESS/WS inbound per process. Only set before serving requests.
var Gateway *DeviceGateway

type DeviceGateway struct {
	Inbound  int
	mu       sync.Mutex
	active   map[<-chan struct{}]liveSession
	sessions map[int]map[chan struct{}]string
}

type DeviceStatus struct {
	Connections   int    `json:"connections"`
	SourceIP      string `json:"sourceIp"`
	ConnectedAt   int64  `json:"connectedAt"`
	UploadBytes   int64  `json:"uploadBytes"`
	DownloadBytes int64  `json:"downloadBytes"`
	Blocked       bool   `json:"blocked"`
}

func (g *DeviceGateway) status(r model.ClientHwid) *DeviceStatus {
	if g == nil || r.DeviceToken == "" {
		return nil
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	return &DeviceStatus{len(g.sessions[r.Id]), r.SourceIP, r.ConnectedAt, r.UploadBytes, r.DownloadBytes, r.Blocked}
}

var errDenied = errors.New("device access denied")

func (g *DeviceGateway) accounts() *gorm.DB {
	return database.GetDB().Table("clients").Select("clients.*").
		Joins("JOIN client_inbounds ci ON ci.client_id=clients.id").
		Where("ci.inbound_id = ?", g.Inbound)
}

// Credentials are scoped to a single account and registration. Rotating the
// parent credential invalidates the issued UUID even before the next fetch.
func (g *DeviceGateway) Credentials(sub, hwid string) (string, string, error) {
	if g == nil {
		return "", "", nil
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	var records []model.ClientRecord
	if err := g.accounts().Where("clients.sub_id = ?", sub).Limit(2).Find(&records).Error; err != nil {
		return "", "", err
	}
	if len(records) == 0 {
		return "", "", nil
	}
	if len(records) != 1 || !records[0].Enable || records[0].LimitHwid <= 0 {
		return "", "", errDenied
	}
	// Rewriting a shared credential would also change unrelated endpoints.
	var n int64
	db := database.GetDB()
	if err := db.Model(&model.ClientInbound{}).Where("client_id=?", records[0].Id).Count(&n).Error; err != nil || n != 1 {
		return "", "", errDenied
	}
	if err := db.Model(&model.ClientRecord{}).Where("sub_id=?", sub).Count(&n).Error; err != nil || n != 1 {
		return "", "", errDenied
	}
	parent := records[0].UUID
	if _, err := uuid.Parse(parent); err != nil {
		return "", "", errDenied
	}
	var r model.ClientHwid
	if err := db.Where("sub_id = ? AND hwid_hash = ?", sub, hashHwid(strings.TrimSpace(hwid))).First(&r).Error; err != nil || r.Blocked {
		return "", "", errDenied
	}
	if r.DeviceToken == "" || r.OwnerHash != hashHwid(parent) {
		r.DeviceToken = uuid.NewString()
		res := db.Model(&r).Updates(map[string]any{"device_token": r.DeviceToken, "owner_hash": hashHwid(parent)})
		if res.Error != nil || res.RowsAffected != 1 {
			return "", "", errDenied
		}
		g.kick(r.Id)
	}
	return parent, r.DeviceToken, nil
}

type liveSession struct {
	AccountID, ID   int
	DeviceModel, IP string
}

func (g *DeviceGateway) lookup(token string) (liveSession, uuid.UUID, bool) {
	var row struct {
		AccountID, ID int
		DeviceModel   string
		UUID          string
		OwnerHash     string
	}
	err := g.accounts().Select("d.id, clients.id as account_id, d.device_model, clients.uuid, d.owner_hash").
		Joins("JOIN client_hwids d ON d.sub_id=clients.sub_id").
		Where("d.device_token=? AND d.blocked=? AND clients.enable=? AND clients.limit_hwid>0", token, false, true).
		Limit(1).Find(&row).Error
	if err != nil || row.ID == 0 || row.OwnerHash != hashHwid(row.UUID) {
		return liveSession{}, uuid.Nil, false
	}
	parent, err := uuid.Parse(row.UUID)
	return liveSession{row.AccountID, row.ID, row.DeviceModel, ""}, parent, err == nil
}

func (g *DeviceGateway) Authorize(id [16]byte, ip string) ([16]byte, <-chan struct{}, func(int64, int64), bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	token := uuid.UUID(id).String()
	live, parent, ok := g.lookup(token)
	key := live.ID
	if !ok {
		return uuid.Nil, nil, nil, false
	}
	db := database.GetDB()
	result := db.Model(&model.ClientHwid{}).Where("id=? AND device_token=?", key, token).Updates(map[string]any{"source_ip": ip, "connected_at": time.Now().UnixMilli()})
	if result.Error != nil || result.RowsAffected != 1 {
		return uuid.Nil, nil, nil, false
	}
	if g.sessions == nil {
		g.active = make(map[<-chan struct{}]liveSession)
		g.sessions = make(map[int]map[chan struct{}]string)
	}
	if g.sessions[key] == nil {
		g.sessions[key] = make(map[chan struct{}]string)
	}
	stop := make(chan struct{})
	g.sessions[key][stop] = token
	live.IP = ip
	g.active[stop] = live
	finish := func(up, down int64) {
		g.mu.Lock()
		delete(g.active, stop)
		delete(g.sessions[key], stop)
		if len(g.sessions[key]) == 0 {
			delete(g.sessions, key)
		}
		g.mu.Unlock()
		if err := db.Model(&model.ClientHwid{}).Where("id=?", key).Updates(map[string]any{
			"upload_bytes": gorm.Expr("upload_bytes + ?", up), "download_bytes": gorm.Expr("download_bytes + ?", down),
		}).Error; err != nil {
			logger.Warning("device counters update failed")
		}
	}
	return parent, stop, finish, true
}

func (g *DeviceGateway) kick(id int) {
	for ch := range g.sessions[id] {
		delete(g.active, ch)
		close(ch)
	}
	delete(g.sessions, id)
}

// Reconcile active registrations after unbind, bulk changes or key rotation.
func (g *DeviceGateway) Reconcile() {
	g.mu.Lock()
	defer g.mu.Unlock()
	for key, set := range g.sessions {
		for _, token := range set {
			if id, _, ok := g.lookup(token); !ok || key != id.ID {
				g.kick(key)
			}
			break
		}
	}
}

func (g *DeviceGateway) Action(id int, action string) error {
	if g == nil || id <= 0 {
		return errDenied
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	switch action {
	case "block", "allow":
		res := database.GetDB().Model(&model.ClientHwid{}).Where("id=? AND device_token <> ''", id).Update("blocked", action == "block")
		if res.Error != nil || res.RowsAffected != 1 {
			return errDenied
		}
	case "kick":
		if len(g.sessions[id]) == 0 {
			return errDenied
		}
	default:
		return errors.New("unknown device action")
	}
	if action != "allow" {
		g.kick(id)
	}
	return nil
}
