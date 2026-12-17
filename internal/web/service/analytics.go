package service

import (
	"database/sql"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	_ "github.com/mattn/go-sqlite3"
	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/logger"
)

// Set once before the panel starts. A separate store never participates in quota writes.
var analytics *usageStore
var usageZone = time.FixedZone("UTC+8", 8*3600)

const totalKey = "*"
const rateWindow = 15

type volume struct{ Up, Down, Connections int64 }
type usageKey struct {
	Account int
	Hour    int64
	Domain  string
}
type rateSample struct {
	at int64
	volume
}
type usageStore struct {
	db               *sql.DB
	since, threshold int64
	allowed          map[int]bool
	mu               sync.Mutex
	pending          map[usageKey]volume
	rates            map[int][]rateSample
	lastPrune        int64
	seenHour         int64
	seen             map[int]map[string]bool
}

func StartAnalytics(folder string) (func(), error) {
	if os.Getenv("XUI_ANALYTICS") != "true" {
		return func() {}, nil
	}
	a := &usageStore{threshold: 10 << 20, allowed: map[int]bool{}, pending: map[usageKey]volume{}, rates: map[int][]rateSample{}}
	if v, err := strconv.ParseInt(os.Getenv("XUI_ALERT_BPS"), 10, 64); err == nil && v > 0 {
		a.threshold = v
	}
	var ids []string
	for s := range strings.SplitSeq(os.Getenv("XUI_DOMAIN_ACCOUNT_IDS"), ",") {
		if id, err := strconv.Atoi(strings.TrimSpace(s)); err == nil && id > 0 {
			a.allowed[id] = true
			ids = append(ids, strconv.Itoa(id))
		}
	}
	path := filepath.Join(folder, "analytics.db")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	f.Close()
	db, err := sql.Open("sqlite3", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	a.db = db
	if _, err = db.Exec(`CREATE TABLE IF NOT EXISTS meta(id INTEGER PRIMARY KEY,since INTEGER NOT NULL);
 INSERT OR IGNORE INTO meta VALUES(1,?);
 CREATE TABLE IF NOT EXISTS usage(account INTEGER,h INTEGER,domain TEXT,up INTEGER,down INTEGER,n INTEGER,PRIMARY KEY(account,h,domain)) WITHOUT ROWID;
 DELETE FROM usage WHERE domain!='*' AND account NOT IN (`+strings.Join(ids, ",")+")", time.Now().UnixMilli()); err == nil {
		err = db.QueryRow("SELECT since FROM meta").Scan(&a.since)
	}
	if err == nil {
		err = a.flush(time.Now())
	}
	if err != nil {
		db.Close()
		return nil, err
	}
	analytics = a
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		tick := time.NewTicker(5 * time.Second)
		defer tick.Stop()
		for {
			exit := false
			select {
			case <-tick.C:
			case <-stop:
				exit = true
			}
			if err := a.flush(time.Now()); err != nil {
				logger.Warning("analytics write failed; interval not stored")
			}
			if exit {
				return
			}
		}
	}()
	return func() { close(stop); <-done; db.Close() }, nil
}

func (g *DeviceGateway) Observe(ch <-chan struct{}) func(string, int64, int64, bool) {
	a := analytics
	if a == nil {
		return nil
	}
	g.mu.Lock()
	id := g.active[ch].AccountID
	g.mu.Unlock()
	if !a.allowed[id] {
		return nil
	}
	return func(domain string, up, down int64, opened bool) {
		v := volume{Up: up, Down: down}
		if opened {
			v.Connections = 1
		}
		a.add(id, domain, v, time.Now())
	}
}

func (a *usageStore) recordUsage(batch map[string]volume, now time.Time) {
	var accounts []model.ClientRecord
	if err := database.GetDB().Select("id,email").Where("email IN ?", slices.Collect(maps.Keys(batch))).Find(&accounts).Error; err != nil {
		logger.Warning("analytics account lookup failed")
		return
	}
	for _, c := range accounts {
		a.add(c.Id, totalKey, batch[c.Email], now)
	}
}

func (a *usageStore) add(id int, domain string, v volume, now time.Time) {
	a.mu.Lock()
	defer a.mu.Unlock()
	k := usageKey{id, now.Unix() / 3600, domain}
	if domain == totalKey {
		r := a.rates[id]
		for len(r) > 0 && r[0].at <= now.Unix()-rateWindow {
			r = r[1:]
		}
		a.rates[id] = append(r, rateSample{now.Unix(), v})
	} else if domain != "" {
		// Bound storage even when clients generate a distinct name for every request.
		if a.seenHour != k.Hour || a.seen == nil {
			a.seenHour = k.Hour
			a.seen = map[int]map[string]bool{}
		}
		if a.seen[id] == nil {
			a.seen[id] = map[string]bool{}
		}
		if len(a.seen[id]) >= 512 && !a.seen[id][domain] {
			k.Domain = ""
		} else {
			a.seen[id][domain] = true
		}
	}
	old := a.pending[k]
	old.Up += v.Up
	old.Down += v.Down
	old.Connections += v.Connections
	a.pending[k] = old
}

// Only the background writer touches SQLite; gateway callbacks just update counters.
func (a *usageStore) flush(now time.Time) error {
	h := now.Unix() / 3600
	a.mu.Lock()
	pending := a.pending
	a.pending = map[usageKey]volume{}
	for id, r := range a.rates {
		if r[len(r)-1].at <= now.Unix()-rateWindow {
			delete(a.rates, id)
		}
	}
	a.mu.Unlock()
	prune := h != a.lastPrune
	if len(pending) == 0 && !prune {
		return nil
	}
	tx, err := a.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if prune {
		if _, err = tx.Exec("DELETE FROM usage WHERE h<? OR (domain!='*' AND h<?)", h-31*24+1, h-7*24+1); err != nil {
			return err
		}
	}
	stmt, err := tx.Prepare(`INSERT INTO usage VALUES(?,?,?,?,?,?) ON CONFLICT(account,h,domain) DO UPDATE SET up=up+excluded.up,down=down+excluded.down,n=n+excluded.n`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for k, v := range pending {
		if _, err = stmt.Exec(k.Account, k.Hour, k.Domain, v.Up, v.Down, v.Connections); err != nil {
			return err
		}
	}
	if err = tx.Commit(); err == nil {
		a.lastPrune = h
	}
	return err
}

func dayStart(t time.Time) int64 {
	y, m, d := t.In(usageZone).Date()
	return time.Date(y, m, d, 0, 0, 0, 0, usageZone).Unix() / 3600
}

func (g *DeviceGateway) liveAccounts() (map[int]map[int][]liveSession, error) {
	out := map[int]map[int][]liveSession{}
	if g == nil {
		return out, nil
	}
	var ids []int
	if err := g.accounts().Select("clients.id").Where("clients.limit_hwid>0").Pluck("clients.id", &ids).Error; err != nil {
		return nil, err
	}
	for _, id := range ids {
		out[id] = map[int][]liveSession{}
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, s := range g.active {
		if set := out[s.AccountID]; set != nil {
			set[s.ID] = append(set[s.ID], s)
		}
	}
	return out, nil
}

func AnalyticsSummary() (map[string]any, error) {
	a := analytics
	if a == nil {
		return map[string]any{"since": 0, "accounts": []any{}, "now": time.Now().UnixMilli(), "threshold": 0}, nil
	}
	return a.summary(time.Now())
}
func (a *usageStore) summary(now time.Time) (map[string]any, error) {
	var clients []model.ClientRecord
	if err := database.GetDB().Select("id,email,limit_hwid").Order("id").Find(&clients).Error; err != nil {
		return nil, err
	}
	live, err := Gateway.liveAccounts()
	if err != nil {
		return nil, err
	}
	today := dayStart(now)
	month := today - int64(now.In(usageZone).Day()-1)*24
	rows, err := a.db.Query(`SELECT account,SUM(CASE WHEN h>=? THEN up+down ELSE 0 END),
 SUM(CASE WHEN h>=? AND h<? THEN up+down ELSE 0 END),
 SUM(CASE WHEN h>=? THEN up+down ELSE 0 END) FROM usage WHERE domain='*' AND h BETWEEN ? AND ? GROUP BY account`, today, today-24, today, month, min(month, today-24), now.Unix()/3600)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	sums := map[int][3]int64{}
	for rows.Next() {
		var id int
		var v [3]int64
		if err = rows.Scan(&id, &v[0], &v[1], &v[2]); err != nil {
			return nil, err
		}
		sums[id] = v
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	accounts := make([]any, 0, len(clients))
	for _, c := range clients {
		id := c.Id
		v := sums[id]
		var up, down int64
		a.mu.Lock()
		for _, r := range a.rates[id] {
			if r.at > now.Unix()-rateWindow {
				up += r.Up
				down += r.Down
			}
		}
		a.mu.Unlock()
		devices := []any{}
		var online, connections any
		if set, ok := live[id]; ok {
			n := 0
			for _, key := range slices.Sorted(maps.Keys(set)) {
				ss := set[key]
				n += len(ss)
				ips := map[string]bool{}
				for _, s := range ss {
					ips[s.IP] = true
				}
				devices = append(devices, map[string]any{"name": ss[0].DeviceModel, "ip": strings.Join(slices.Sorted(maps.Keys(ips)), ", "), "connections": len(ss)})
			}
			online = len(set)
			connections = n
		}
		accounts = append(accounts, map[string]any{
			"id": id, "email": c.Email, "today": v[0], "yesterday": v[1], "month": v[2],
			"upRate": up / rateWindow, "downRate": down / rateWindow, "alert": (up+down)/rateWindow >= a.threshold,
			"limit": c.LimitHwid, "online": online, "connections": connections, "devices": devices,
			"domainsEnabled": live[id] != nil && a.allowed[id],
		})
	}
	return map[string]any{"since": a.since, "now": now.UnixMilli(), "threshold": a.threshold, "accounts": accounts}, nil
}

type usagePoint struct {
	Time int64 `json:"time"`
	Up   int64 `json:"up"`
	Down int64 `json:"down"`
}

func usageSeries(last, step int64, n int) []usagePoint {
	points := make([]usagePoint, n)
	for i := range points {
		points[i].Time = (last - int64(n-1-i)*step) * 3600000
	}
	return points
}
func AnalyticsDetail(id int) (map[string]any, error) {
	if analytics == nil || id <= 0 {
		return nil, errors.New("analytics unavailable")
	}
	var c model.ClientRecord
	if err := database.GetDB().Select("id").First(&c, id).Error; err != nil {
		return nil, err
	}
	return analytics.detail(id, time.Now())
}
func (a *usageStore) detail(id int, now time.Time) (map[string]any, error) {
	h := now.Unix() / 3600
	today := dayStart(now)
	hours, days := usageSeries(h, 1, 24), usageSeries(today, 24, 30)
	start := today - 29*24
	rows, err := a.db.Query("SELECT h,up,down FROM usage WHERE account=? AND domain='*' AND h BETWEEN ? AND ?", id, start, h)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var t, u, d int64
		if err = rows.Scan(&t, &u, &d); err != nil {
			return nil, err
		}
		day := &days[(t-start)/24]
		day.Up += u
		day.Down += d
		if i := t - h + 23; i >= 0 {
			hours[i].Up = u
			hours[i].Down = d
		}
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	domains := []any{}
	if a.allowed[id] && Gateway != nil {
		rows, err := a.db.Query(`SELECT domain,sum(up),sum(down),sum(n) FROM usage WHERE account=? AND domain!='*' AND h BETWEEN ? AND ? GROUP BY domain ORDER BY domain='' DESC,sum(up+down) DESC,domain LIMIT 101`, id, h-167, h)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		for rows.Next() {
			var name string
			var v volume
			if err = rows.Scan(&name, &v.Up, &v.Down, &v.Connections); err != nil {
				return nil, err
			}
			domains = append(domains, map[string]any{"domain": name, "up": v.Up, "down": v.Down, "connections": v.Connections})
		}
		if err = rows.Err(); err != nil {
			return nil, err
		}
	}
	return map[string]any{"hours": hours, "days": days, "domains": domains}, nil
}
