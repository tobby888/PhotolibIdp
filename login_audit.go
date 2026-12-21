package main

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/oschwald/geoip2-golang/v2"
	"github.com/phuslu/iploc"
	"golang.org/x/text/language"
	"golang.org/x/text/language/display"
)

type loginLog struct {
	ID                 int64     `json:"id,string"`
	OccurredAt         time.Time `json:"occurredAt"`
	UserID             int64     `json:"userId,string,omitempty"`
	Username           string    `json:"username"`
	IP                 string    `json:"ip"`
	Location           string    `json:"location"`
	BrowserFingerprint string    `json:"browserFingerprint"`
	Verification       string    `json:"verification"`
	AltchaCost         int       `json:"altchaCost"`
	Result             string    `json:"result"`
}

// This key is independent of the process-local risk keys. Restarting the
// service must neither grant device trust nor break historical comparisons.
type loginAudit struct {
	key  string
	city *geoip2.Reader

	// Only the legacy file backend keeps a bounded history in memory.
	mu      sync.Mutex
	path    string
	entries []loginLog
}

func (a *loginAudit) openCityDB(path string) error {
	if path == "" {
		return nil
	}
	var err error
	a.city, err = geoip2.Open(path)
	if err == nil {
		_, err = a.city.City(netip.MustParseAddr("127.0.0.1"))
	}
	if err != nil {
		return fmt.Errorf("open IDP_GEOIP_DB as a City database: %w", err)
	}
	return nil
}

func cityName(city *geoip2.City) string {
	var parts []string
	add := func(names geoip2.Names) {
		name := cmp.Or(names.SimplifiedChinese, names.English)
		if name != "" && (len(parts) == 0 || parts[len(parts)-1] != name) {
			parts = append(parts, name)
		}
	}
	add(city.Country.Names)
	for _, subdivision := range city.Subdivisions {
		add(subdivision.Names)
	}
	add(city.City.Names)
	return strings.Join(parts, " · ")
}

func (a *loginAudit) location(ip netip.Addr) string {
	switch {
	case !ip.IsValid():
		return "未知"
	case ip.IsLoopback():
		return "本机"
	case ip.IsPrivate() || ip.IsLinkLocalUnicast():
		return "内网"
	case !ip.IsGlobalUnicast():
		return "未知"
	}
	if a.city != nil {
		if record, err := a.city.City(ip); err == nil {
			if name := cityName(record); name != "" {
				return name
			}
		}
	}
	if r, err := language.ParseRegion(iploc.IPCountry(ip)); err == nil && r.IsCountry() {
		return cmp.Or(display.Chinese.Regions().Name(r), r.String())
	}
	return "未知"
}

func (a *loginAudit) attempt(r *http.Request, fp fingerprints) loginLog {
	ip, _ := netip.ParseAddr(clientAddress(r))
	ip = ip.Unmap()
	log := loginLog{Location: a.location(ip), Verification: "REJECTED", Result: "INVALID_ALTCHA"}
	if ip.IsValid() {
		log.IP = ip.String()
	}
	if validToken(fp.Browser) {
		log.BrowserFingerprint = keyedDigest([]byte(a.key), "audit-browser", fp.Browser+"\n"+r.UserAgent())
	}
	return log
}

const maxFileLoginLogs = 1000

type loginLogFile struct {
	Key     string     `json:"key"`
	Entries []loginLog `json:"entries"`
}

func (a *loginAudit) loadFile() error {
	raw, err := os.ReadFile(a.path)
	if errors.Is(err, os.ErrNotExist) {
		a.key = randomToken()
		return nil
	}
	if err != nil {
		return err
	}
	var file loginLogFile
	if json.Unmarshal(raw, &file) != nil || !validToken(file.Key) {
		return errors.New("invalid idp-login-logs.json")
	}
	var last int64
	for _, entry := range file.Entries {
		if entry.ID <= last || entry.OccurredAt.IsZero() {
			return errors.New("invalid login history sequence or timestamp")
		}
		last = entry.ID
	}
	a.key, a.entries = file.Key, file.Entries
	return nil
}

func (a *loginAudit) appendFile(entry loginLog) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	entry.ID = 1
	if n := len(a.entries); n > 0 {
		entry.ID = a.entries[n-1].ID + 1
	}
	next := append(a.entries, entry)
	next = next[max(0, len(next)-maxFileLoginLogs):]
	data, err := json.Marshal(loginLogFile{Key: a.key, Entries: next})
	if err != nil {
		return err
	}
	if err := writeAtomic(a.path, data); err != nil {
		return err
	}
	a.entries = next
	return nil
}

type loginLogWriter interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

const loginColumns = "id,occurred_at,user_id,username,ip,location,browser_fingerprint,verification,altcha_cost,result"

func insertLoginLog(ctx context.Context, db loginLogWriter, entry loginLog) error {
	// Preserve imported IDs. NULL requests a fresh AUTO_INCREMENT value.
	var id any
	if entry.ID != 0 {
		id = entry.ID
	}
	_, err := db.ExecContext(ctx, "INSERT INTO idp_login_logs ("+loginColumns+") VALUES (?,?,?,?,?,?,?,?,?,?)",
		id, entry.OccurredAt.UTC(), entry.UserID, entry.Username, entry.IP, entry.Location,
		entry.BrowserFingerprint, entry.Verification, entry.AltchaCost, entry.Result)
	return err
}

func (s *idpStore) recordLogin(entry loginLog) bool {
	entry.OccurredAt = s.now().UTC()
	var err error
	if s.mysql != nil {
		// A disconnect must not cancel a failed-attempt audit record.
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		err = insertLoginLog(ctx, s.mysql.db, entry)
	} else {
		err = s.audit.appendFile(entry)
	}
	if err != nil {
		s.logger.Error("cannot persist login audit record", "error", err)
	}
	return err == nil
}
