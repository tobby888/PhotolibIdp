package main

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"
)

const (
	defaultSlogan       = "统一身份认证与访问准入中心"
	sessionCookieName   = "__Host-photolib-idp-session"
	sessionDuration     = 8 * time.Hour
	authCodeDuration    = 60 * time.Second
	accessTokenDuration = 15 * time.Minute
	refreshDuration     = 30 * 24 * time.Hour
)

type siteSettings struct {
	Slogan    string    `json:"slogan"`
	UpdatedAt time.Time `json:"updatedAt"`
}

type userAccount struct {
	ID                 int64     `json:"id"`
	Username           string    `json:"username"`
	PasswordHash       string    `json:"passwordHash"`
	DisplayName        string    `json:"displayName"`
	Email              string    `json:"email,omitempty"`
	Phone              string    `json:"phone,omitempty"`
	WecomUserid        string    `json:"wecomUserid,omitempty"`
	StudentID          string    `json:"studentId,omitempty"`
	Admin              bool      `json:"admin"`
	Enabled            bool      `json:"enabled"`
	MustChangePassword bool      `json:"mustChangePassword"`
	Version            int       `json:"version"`
	CreatedAt          time.Time `json:"createdAt"`
	UpdatedAt          time.Time `json:"updatedAt"`
	Deleted            bool      `json:"deleted,omitempty"`
}

type userView struct {
	ID                 string    `json:"id"`
	Sub                string    `json:"sub"`
	Username           string    `json:"username"`
	DisplayName        string    `json:"displayName"`
	Email              string    `json:"email,omitempty"`
	Phone              string    `json:"phone,omitempty"`
	WecomUserid        string    `json:"wecomUserid,omitempty"`
	StudentID          string    `json:"studentId,omitempty"`
	Admin              bool      `json:"admin"`
	Enabled            bool      `json:"enabled"`
	MustChangePassword bool      `json:"mustChangePassword"`
	Version            int       `json:"version"`
	CreatedAt          time.Time `json:"createdAt"`
	UpdatedAt          time.Time `json:"updatedAt"`
}

func (u userAccount) view() userView {
	id := strconv.FormatInt(u.ID, 10)
	return userView{
		ID:                 id,
		Sub:                id,
		Username:           u.Username,
		DisplayName:        u.DisplayName,
		Email:              u.Email,
		Phone:              u.Phone,
		WecomUserid:        u.WecomUserid,
		StudentID:          u.StudentID,
		Admin:              u.Admin,
		Enabled:            u.Enabled,
		MustChangePassword: u.MustChangePassword,
		Version:            u.Version,
		CreatedAt:          u.CreatedAt,
		UpdatedAt:          u.UpdatedAt,
	}
}

type appUserView struct {
	userView
	Permissions []string `json:"permissions"`
}

type appPermissionDef struct {
	Code        string `json:"code"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}

type registeredApp struct {
	ID             int64    `json:"id"`
	Name           string   `json:"name"`
	Description    string   `json:"description,omitempty"`
	ClientID       string   `json:"clientId"`
	SecretHash     string   `json:"secretHash"`
	RedirectURIs   []string `json:"redirectUris"`
	HomepageURL    string   `json:"homepageUrl,omitempty"`
	WebhookURL     string   `json:"webhookUrl,omitempty"`
	AccessPolicy   string   `json:"accessPolicy"` // "ALL_AUTHENTICATED" or "RESTRICTED"
	AllowedUserIDs []int64  `json:"allowedUserIds"`
	// Claims lists the optional profile claims released to this application (see claims.go).
	// nil only in state files older than schema version 2, which the migration fills in.
	Claims []string `json:"claims"`
	// StudentIDFill lets this application record the student ID of an account that has none
	// yet, on that account's behalf (PUT /api/v1/oauth/users/{id}/student-id).
	StudentIDFill      bool               `json:"studentIdFill,omitempty"`
	Permissions        []appPermissionDef `json:"permissions,omitempty"`
	DefaultPermissions []string           `json:"defaultPermissions,omitempty"`
	UserPermissions    map[int64][]string `json:"userPermissions,omitempty"`
	Enabled            bool               `json:"enabled"`
	Version            int                `json:"version"`
	CreatedAt          time.Time          `json:"createdAt"`
	UpdatedAt          time.Time          `json:"updatedAt"`
}

type appView struct {
	ID                 string              `json:"id"`
	Name               string              `json:"name"`
	Description        string              `json:"description,omitempty"`
	ClientID           string              `json:"clientId"`
	RedirectURIs       []string            `json:"redirectUris"`
	HomepageURL        string              `json:"homepageUrl,omitempty"`
	WebhookURL         string              `json:"webhookUrl,omitempty"`
	AccessPolicy       string              `json:"accessPolicy"`
	AllowedUserIDs     []string            `json:"allowedUserIds"`
	Claims             []string            `json:"claims"`
	StudentIDFill      bool                `json:"studentIdFill"`
	Permissions        []appPermissionDef  `json:"permissions"`
	DefaultPermissions []string            `json:"defaultPermissions"`
	UserPermissions    map[string][]string `json:"userPermissions"`
	Enabled            bool                `json:"enabled"`
	Version            int                 `json:"version"`
	CreatedAt          time.Time           `json:"createdAt"`
	UpdatedAt          time.Time           `json:"updatedAt"`
}

func (a registeredApp) view() appView {
	allowed := make([]string, 0, len(a.AllowedUserIDs))
	for _, id := range a.AllowedUserIDs {
		allowed = append(allowed, strconv.FormatInt(id, 10))
	}
	perms := make([]appPermissionDef, len(a.Permissions))
	copy(perms, a.Permissions)
	defaults := make([]string, len(a.DefaultPermissions))
	copy(defaults, a.DefaultPermissions)
	userPerms := make(map[string][]string, len(a.UserPermissions))
	for uid, list := range a.UserPermissions {
		if len(list) == 0 {
			continue
		}
		userPerms[strconv.FormatInt(uid, 10)] = slices.Clone(list)
	}
	return appView{
		ID:                 strconv.FormatInt(a.ID, 10),
		Name:               a.Name,
		Description:        a.Description,
		ClientID:           a.ClientID,
		RedirectURIs:       slices.Clone(a.RedirectURIs),
		HomepageURL:        a.HomepageURL,
		WebhookURL:         a.WebhookURL,
		AccessPolicy:       a.AccessPolicy,
		AllowedUserIDs:     allowed,
		Claims:             slices.Clone(a.Claims),
		StudentIDFill:      a.StudentIDFill,
		Permissions:        perms,
		DefaultPermissions: defaults,
		UserPermissions:    userPerms,
		Enabled:            a.Enabled,
		Version:            a.Version,
		CreatedAt:          a.CreatedAt,
		UpdatedAt:          a.UpdatedAt,
	}
}

type registrationCode struct {
	ID            int64     `json:"id"`
	Code          string    `json:"code"`
	Name          string    `json:"name"`
	AllowedAppIDs []int64   `json:"allowedAppIds,omitempty"`
	MaxUses       int       `json:"maxUses"`
	UsedCount     int       `json:"usedCount"`
	ValidFrom     time.Time `json:"validFrom"`
	ValidUntil    time.Time `json:"validUntil"`
	Enabled       bool      `json:"enabled"`
	Version       int       `json:"version"`
	CreatedBy     int64     `json:"createdBy"`
	CreatedAt     time.Time `json:"createdAt"`
	UpdatedAt     time.Time `json:"updatedAt"`
}

type registrationApplication struct {
	ID              int64      `json:"id"`
	CodeID          int64      `json:"codeId"`
	Username        string     `json:"username"`
	DisplayName     string     `json:"displayName"`
	Email           string     `json:"email"`
	PasswordHash    string     `json:"passwordHash"`
	Status          string     `json:"status"` // "PENDING", "APPROVED", "REJECTED"
	PendingUsername string     `json:"pendingUsername,omitempty"`
	PendingEmail    string     `json:"pendingEmail,omitempty"`
	ReviewerID      int64      `json:"reviewerId,omitempty"`
	ReviewedAt      *time.Time `json:"reviewedAt,omitempty"`
	RejectReason    string     `json:"rejectReason,omitempty"`
	UserID          int64      `json:"userId,omitempty"`
	CreatedAt       time.Time  `json:"createdAt"`
	UpdatedAt       time.Time  `json:"updatedAt"`
}

type persistentState struct {
	SchemaVersion     int                               `json:"schemaVersion"`
	NextUserID        int64                             `json:"nextUserId"`
	NextAppID         int64                             `json:"nextAppId"`
	NextCodeID        int64                             `json:"nextCodeId"`
	NextApplicationID int64                             `json:"nextApplicationId"`
	Settings          siteSettings                      `json:"settings"`
	Users             map[int64]userAccount             `json:"users"`
	Apps              map[int64]registeredApp           `json:"apps"`
	Codes             map[int64]registrationCode        `json:"codes"`
	Applications      map[int64]registrationApplication `json:"applications"`
}

// The committed copy must not share writable slices or maps with a handler.
// In particular, deleting users edits application access lists in place.
func (s persistentState) clone() persistentState {
	s.Users = maps.Clone(s.Users)
	s.Apps = maps.Clone(s.Apps)
	s.Codes = maps.Clone(s.Codes)
	s.Applications = maps.Clone(s.Applications)
	for id, app := range s.Apps {
		app.RedirectURIs = slices.Clone(app.RedirectURIs)
		app.AllowedUserIDs = slices.Clone(app.AllowedUserIDs)
		app.Claims = slices.Clone(app.Claims)
		app.Permissions = slices.Clone(app.Permissions)
		app.DefaultPermissions = slices.Clone(app.DefaultPermissions)
		app.UserPermissions = maps.Clone(app.UserPermissions)
		for userID, perms := range app.UserPermissions {
			app.UserPermissions[userID] = slices.Clone(perms)
		}
		s.Apps[id] = app
	}
	for id, code := range s.Codes {
		code.AllowedAppIDs = slices.Clone(code.AllowedAppIDs)
		s.Codes[id] = code
	}
	for id, application := range s.Applications {
		if application.ReviewedAt != nil {
			reviewed := *application.ReviewedAt
			application.ReviewedAt = &reviewed
			s.Applications[id] = application
		}
	}
	return s
}

type webSession struct {
	UserID    int64
	ExpiresAt time.Time
}

type authGrant struct {
	Code          string
	ClientID      string
	RedirectURI   string
	CodeChallenge string
	UserID        int64
	ExpiresAt     time.Time
}

type issuedToken struct {
	Token     string
	ClientID  string
	UserID    int64
	ExpiresAt time.Time
	Refresh   bool
}

type idpStore struct {
	mu            sync.Mutex
	path          string
	origin        string
	state         persistentState
	committed     persistentState
	mysql         *mysqlStorage
	audit         loginAudit
	sessions      map[string]webSession
	grants        map[string]authGrant
	accessTokens  map[string]issuedToken
	refreshTokens map[string]issuedToken
	passwords     *passwordProtection
	risk          *loginRisk
	// In-memory e-mail flows (see emailverify.go and passwordreset.go). Keys of emailTickets
	// and resetTokens are SHA-256 hashes of the tokens handed to the browser.
	emailCodes   map[string]emailVerification
	emailTickets map[string]emailTicket
	resetTokens  map[string]passwordResetToken
	resetSentAt  map[int64]time.Time
	mailer       mailSender // nil when PhotolibMail is not configured
	logger       *slog.Logger
	// background runs work that must not delay the HTTP response (tests run it inline).
	background func(func())
	now        func() time.Time
}

// beijing is used for human-readable times in e-mails.
var beijing = time.FixedZone("CST", 8*60*60)

func openStore(cfg config) (*idpStore, error) {
	if err := os.MkdirAll(cfg.stateDir, 0700); err != nil {
		return nil, err
	}
	store := &idpStore{
		path:          filepath.Join(cfg.stateDir, "idp-state.json"),
		origin:        cfg.publicOrigin,
		sessions:      make(map[string]webSession),
		grants:        make(map[string]authGrant),
		accessTokens:  make(map[string]issuedToken),
		refreshTokens: make(map[string]issuedToken),
		passwords:     newPasswordProtection(),
		risk:          newLoginRisk(),
		emailCodes:    make(map[string]emailVerification),
		emailTickets:  make(map[string]emailTicket),
		resetTokens:   make(map[string]passwordResetToken),
		resetSentAt:   make(map[int64]time.Time),
		logger:        slog.Default(),
		background:    func(f func()) { go f() },
		now:           func() time.Time { return time.Now().UTC().Truncate(time.Second) },
	}
	if cfg.mailURL != "" {
		store.mailer = newPhotolibMailClient(cfg.mailURL, cfg.mailToken)
	}
	store.audit.path = filepath.Join(cfg.stateDir, "idp-login-logs.json")
	if err := store.openStorage(cfg); err != nil {
		store.close()
		return nil, err
	}
	return store, nil
}

func (s *idpStore) close() {
	if s.mysql != nil {
		s.mysql.db.Close()
	}
	if s.audit.city != nil {
		s.audit.city.Close()
	}
}

func (s *idpStore) openStorage(cfg config) error {
	if err := s.audit.openCityDB(cfg.geoIPDB); err != nil {
		return err
	}
	// Once the database has become authoritative, a missing DSN or an empty
	// replacement database must not silently resurrect the old credentials.
	marker := filepath.Join(cfg.stateDir, "idp-mysql.enabled")
	_, err := os.Stat(marker)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	marked := err == nil
	if cfg.mysqlDSN != "" {
		s.mysql, err = openMySQL(cfg.mysqlDSN)
		if err != nil {
			return err
		}
		if err := s.mysql.load(&s.state, &s.audit); err != nil {
			return fmt.Errorf("load PhotolibIdp MySQL database: %w", err)
		}
	}
	importing := s.mysql != nil && s.mysql.revision == 0
	if s.mysql == nil || importing {
		if marked {
			return errors.New("this state directory already uses MySQL. Check IDP_MYSQL_DSN and restore the initialized database")
		}
		if err := s.loadJSON(); err != nil {
			return err
		}
		if err := s.audit.loadFile(); err != nil {
			return err
		}
	}
	if !importing {
		s.committed = s.state.clone()
	}
	migrated, err := migrateState(&s.state)
	if err != nil {
		return err
	}
	created, err := s.bootstrapAdmin(cfg)
	if err != nil {
		return err
	}
	if importing || migrated || created {
		if err := s.persistLocked(); err != nil {
			return fmt.Errorf("initialize PhotolibIdp state: %w", err)
		}
	}
	if importing {
		s.logger.Info("initialized MySQL storage", "users", len(s.state.Users), "apps", len(s.state.Apps),
			"codes", len(s.state.Codes), "applications", len(s.state.Applications), "loginLogs", len(s.audit.entries))
		s.audit.entries = nil
	}
	if s.mysql != nil && !marked {
		return writeAtomic(marker, []byte("MySQL is authoritative. Keep IDP_MYSQL_DSN configured.\n"))
	}
	return nil
}

func (s *idpStore) loadJSON() error {
	data, err := os.ReadFile(s.path)
	if errors.Is(err, os.ErrNotExist) {
		s.state.SchemaVersion = currentSchemaVersion
		s.state.Settings.UpdatedAt = s.now()
	} else if err != nil {
		return err
	} else {
		if err := json.Unmarshal(data, &s.state); err != nil {
			return fmt.Errorf("invalid PhotolibIdp state file: %w", err)
		}
		if s.state.Users == nil && s.state.Apps == nil && s.state.SchemaVersion == 0 {
			return errors.New("unrecognized PhotolibIdp state file")
		}
	}
	if strings.TrimSpace(s.state.Settings.Slogan) == "" {
		s.state.Settings.Slogan = defaultSlogan
	}
	return s.state.prepareCollections()
}

func (s *idpStore) bootstrapAdmin(cfg config) (bool, error) {
	for _, u := range s.state.Users {
		if !u.Deleted && u.Admin && u.Enabled {
			return false, nil
		}
	}
	if cfg.adminPassword == "" {
		return false, nil
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(cfg.adminPassword), bcrypt.DefaultCost)
	if err != nil {
		return false, err
	}
	now := s.now()
	id := s.state.NextUserID
	s.state.NextUserID++
	s.state.Users[id] = userAccount{
		ID:                 id,
		Username:           cleanUsername(cfg.adminUsername),
		PasswordHash:       string(hash),
		DisplayName:        cfg.adminDisplayName,
		Email:              cleanEmail(cfg.adminEmail),
		Admin:              true,
		Enabled:            true,
		MustChangePassword: false,
		Version:            1,
		CreatedAt:          now,
		UpdatedAt:          now,
	}
	return true, nil
}

func (s *idpStore) persistLocked() error {
	var err error
	if s.mysql != nil {
		err = s.mysql.save(&s.state, &s.committed, &s.audit)
	} else {
		var data []byte
		if data, err = json.MarshalIndent(s.state, "", "  "); err == nil {
			err = writeAtomic(s.path, data)
		}
	}
	if err != nil {
		s.state = s.committed.clone()
		s.logger.Error("cannot persist PhotolibIdp state", "error", err)
		return err
	}
	s.committed = s.state.clone()
	return nil
}

func writeAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	file, err := os.CreateTemp(dir, ".idp-state-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, writeErr := file.Write(data)
	syncErr := file.Sync()
	closeErr := file.Close()
	if err := errors.Join(writeErr, syncErr, closeErr); err != nil {
		return fmt.Errorf("persist PhotolibIdp state: %w", err)
	}
	if err := os.Rename(file.Name(), path); err != nil {
		return err
	}
	if runtime.GOOS == "windows" {
		return nil
	}
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}

func randomToken() string {
	var data [32]byte
	_, _ = rand.Read(data[:])
	return base64.RawURLEncoding.EncodeToString(data[:])
}

func validToken(token string) bool {
	b, err := base64.RawURLEncoding.Strict().DecodeString(token)
	return err == nil && len(b) == 32 && len(token) == 43
}

func sha256Hex(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}

func pkceChallenge(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}
