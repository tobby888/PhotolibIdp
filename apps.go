package main

import (
	"cmp"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

var (
	clientIDPattern       = regexp.MustCompile(`^[A-Za-z0-9_.-]{3,64}$`)
	permissionCodePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_.:-]{0,63}$`)
)

const maxAppPermissions = 50

func generateClientID() string {
	var b [12]byte
	_, _ = rand.Read(b[:])
	return "app_" + hex.EncodeToString(b[:])
}

func (s *idpStore) canAccessAppLocked(user userAccount, app registeredApp) bool {
	if user.Deleted || !user.Enabled || !app.Enabled {
		return false
	}
	if user.Admin || app.AccessPolicy == "ALL_AUTHENTICATED" {
		return true
	}
	return slices.Contains(app.AllowedUserIDs, user.ID)
}

// validateStudentIDFill: an application may only fill in student IDs it is allowed to read;
// otherwise it could probe for IDs it never receives (a 409 "already recorded" leaks one).
func validateStudentIDFill(claims []string, fill bool) error {
	if fill && !slices.Contains(claims, claimStudentID) {
		return errors.New("允许补录学号的应用必须同时获准读取学号")
	}
	return nil
}

func (s *idpStore) effectiveAppPermissionsLocked(user userAccount, app registeredApp) []string {
	if !s.canAccessAppLocked(user, app) || len(app.Permissions) == 0 {
		return []string{}
	}
	if user.Admin {
		all := make([]string, 0, len(app.Permissions))
		for _, def := range app.Permissions {
			all = append(all, def.Code)
		}
		return all
	}
	assigned := make(map[string]struct{}, len(app.DefaultPermissions)+len(app.UserPermissions[user.ID]))
	for _, code := range app.DefaultPermissions {
		assigned[code] = struct{}{}
	}
	for _, code := range app.UserPermissions[user.ID] {
		assigned[code] = struct{}{}
	}
	result := make([]string, 0, len(assigned))
	for _, def := range app.Permissions {
		if _, ok := assigned[def.Code]; ok {
			result = append(result, def.Code)
		}
	}
	return result
}

func normalizeAppPermissions(raw []appPermissionDef) ([]appPermissionDef, map[string]struct{}, error) {
	if len(raw) > maxAppPermissions {
		return nil, nil, errors.New("单个应用最多配置 50 个权限项")
	}
	defs := make([]appPermissionDef, 0, len(raw))
	codes := make(map[string]struct{}, len(raw))
	for _, item := range raw {
		code := strings.ToLower(strings.TrimSpace(item.Code))
		name := strings.TrimSpace(item.Name)
		desc := strings.TrimSpace(item.Description)
		if code == "" && name == "" && desc == "" {
			continue
		}
		if !permissionCodePattern.MatchString(code) {
			return nil, nil, errors.New("权限码须为 1-64 位小写字母、数字或 _ . : -，且以字母或数字开头")
		}
		if name == "" || len([]rune(name)) > 60 {
			return nil, nil, errors.New("权限名称不能为空且不能超过 60 个字符")
		}
		if len([]rune(desc)) > 160 {
			return nil, nil, errors.New("权限说明不能超过 160 个字符")
		}
		if _, dup := codes[code]; dup {
			return nil, nil, errors.New("权限码重复：" + code)
		}
		codes[code] = struct{}{}
		defs = append(defs, appPermissionDef{Code: code, Name: name, Description: desc})
	}
	return defs, codes, nil
}

func normalizePermissionCodeList(raw []string, valid map[string]struct{}) ([]string, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	out := make([]string, 0, len(raw))
	for _, item := range raw {
		code := strings.ToLower(strings.TrimSpace(item))
		if code == "" {
			continue
		}
		if _, ok := valid[code]; !ok {
			return nil, errors.New("引用了未声明的权限码：" + code)
		}
		if !slices.Contains(out, code) {
			out = append(out, code)
		}
	}
	return out, nil
}

func (s *idpStore) normalizeUserPermissionsLocked(raw map[string][]string, valid map[string]struct{}, policy string, allowedUsers []int64) (map[int64][]string, error) {
	if len(raw) == 0 || len(valid) == 0 {
		return nil, nil
	}
	out := make(map[int64][]string, len(raw))
	for rawUID, rawCodes := range raw {
		uid, err := strconv.ParseInt(strings.TrimSpace(rawUID), 10, 64)
		if err != nil || uid <= 0 {
			return nil, errors.New("权限分配中包含无效的用户 ID")
		}
		u, ok := s.state.Users[uid]
		if !ok || u.Deleted {
			continue
		}
		if u.Admin {
			continue
		}
		if policy == "RESTRICTED" && !slices.Contains(allowedUsers, uid) {
			continue
		}
		codes, err := normalizePermissionCodeList(rawCodes, valid)
		if err != nil {
			return nil, err
		}
		if len(codes) > 0 {
			out[uid] = codes
		}
	}
	if len(out) == 0 {
		return nil, nil
	}
	return out, nil
}

func normalizeRedirectURIs(raw []string) ([]string, error) {
	if len(raw) == 0 {
		return nil, errors.New("请至少填写一个回调 URL")
	}
	normalized := make([]string, 0, len(raw))
	for _, item := range raw {
		if strings.TrimSpace(item) == "" {
			continue
		}
		uri, err := validateRedirectURI(item)
		if err != nil {
			return nil, err
		}
		if !slices.Contains(normalized, uri) {
			normalized = append(normalized, uri)
		}
	}
	if len(normalized) == 0 {
		return nil, errors.New("请至少填写一个有效的回调 URL")
	}
	return normalized, nil
}

func (s *idpStore) parseAllowedUsersLocked(raw []string) ([]int64, error) {
	ids := make([]int64, 0, len(raw))
	for _, item := range raw {
		if strings.TrimSpace(item) == "" {
			continue
		}
		id, err := strconv.ParseInt(strings.TrimSpace(item), 10, 64)
		if err != nil || id <= 0 {
			return nil, errors.New("授权名单中包含无效的用户 ID")
		}
		u, ok := s.state.Users[id]
		if !ok || u.Deleted {
			return nil, errors.New("授权名单中的用户不存在")
		}
		if !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	return ids, nil
}

func (s *idpStore) revokeAppTokensLocked(clientID string, prevApp, nextApp *registeredApp) {
	shouldRevoke := func(userID int64) bool {
		if nextApp == nil {
			return true
		}
		u := s.state.Users[userID]
		if !s.canAccessAppLocked(u, *nextApp) {
			return true
		}
		if prevApp != nil {
			oldPerms := s.effectiveAppPermissionsLocked(u, *prevApp)
			newPerms := s.effectiveAppPermissionsLocked(u, *nextApp)
			if !slices.Equal(oldPerms, newPerms) {
				return true
			}
		}
		return false
	}
	for k, g := range s.grants {
		if g.ClientID == clientID && shouldRevoke(g.UserID) {
			delete(s.grants, k)
		}
	}
	for k, tok := range s.accessTokens {
		if tok.ClientID == clientID && shouldRevoke(tok.UserID) {
			delete(s.accessTokens, k)
		}
	}
	for k, tok := range s.refreshTokens {
		if tok.ClientID == clientID && shouldRevoke(tok.UserID) {
			delete(s.refreshTokens, k)
		}
	}
}

func (s *idpStore) handleListApps(w http.ResponseWriter, _ *http.Request, _ userAccount) {
	s.mu.Lock()
	items := make([]appView, 0, len(s.state.Apps))
	for _, app := range s.state.Apps {
		items = append(items, app.view())
	}
	s.mu.Unlock()
	slices.SortFunc(items, func(a, b appView) int {
		return cmp.Compare(a.ID, b.ID)
	})
	writeOK(w, items)
}

func (s *idpStore) handleCreateApp(w http.ResponseWriter, r *http.Request, _ userAccount) {
	var req struct {
		Name           string   `json:"name"`
		Description    string   `json:"description"`
		ClientID       string   `json:"clientId"`
		RedirectURIs   []string `json:"redirectUris"`
		HomepageURL    string   `json:"homepageUrl"`
		WebhookURL     string   `json:"webhookUrl"`
		AccessPolicy   string   `json:"accessPolicy"`
		AllowedUserIDs []string `json:"allowedUserIds"`
		// Omitted claims mean the historical default (legacyClaims): student IDs are opt-in.
		Claims             *[]string           `json:"claims"`
		StudentIDFill      bool                `json:"studentIdFill"`
		Permissions        []appPermissionDef  `json:"permissions"`
		DefaultPermissions []string            `json:"defaultPermissions"`
		UserPermissions    map[string][]string `json:"userPermissions"`
	}
	if err := readJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "VALIDATION_ERROR", "请求内容无法解析")
		return
	}
	claims := slices.Clone(legacyClaims)
	if req.Claims != nil {
		normalized, err := normalizeClaims(*req.Claims)
		if err != nil {
			writeError(w, http.StatusBadRequest, "VALIDATION_ERROR", err.Error())
			return
		}
		claims = normalized
	}
	if err := validateStudentIDFill(claims, req.StudentIDFill); err != nil {
		writeError(w, http.StatusBadRequest, "VALIDATION_ERROR", err.Error())
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" || len([]rune(name)) > 100 {
		writeError(w, http.StatusBadRequest, "VALIDATION_ERROR", "请填写应用名称（不超过 100 个字符）")
		return
	}
	redirects, err := normalizeRedirectURIs(req.RedirectURIs)
	if err != nil {
		writeError(w, http.StatusBadRequest, "VALIDATION_ERROR", err.Error())
		return
	}
	policy := strings.ToUpper(strings.TrimSpace(req.AccessPolicy))
	if policy == "" {
		policy = "ALL_AUTHENTICATED"
	}
	if policy != "ALL_AUTHENTICATED" && policy != "RESTRICTED" {
		writeError(w, http.StatusBadRequest, "VALIDATION_ERROR", "访问控制策略必须是 ALL_AUTHENTICATED 或 RESTRICTED")
		return
	}
	clientID := strings.TrimSpace(req.ClientID)
	if clientID == "" {
		clientID = generateClientID()
	} else if !clientIDPattern.MatchString(clientID) {
		writeError(w, http.StatusBadRequest, "VALIDATION_ERROR", "应用 Client ID 须为 3-64 位字母、数字或 ._-")
		return
	}
	homepage := strings.TrimSpace(req.HomepageURL)
	if homepage != "" {
		if _, err := validateRedirectURI(homepage); err != nil {
			writeError(w, http.StatusBadRequest, "VALIDATION_ERROR", "应用主页 URL 无效")
			return
		}
	}
	webhook := strings.TrimSpace(req.WebhookURL)
	if webhook != "" {
		if _, err := validateRedirectURI(webhook); err != nil {
			writeError(w, http.StatusBadRequest, "VALIDATION_ERROR", "Webhook URL 无效")
			return
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	for _, existing := range s.state.Apps {
		if strings.EqualFold(existing.ClientID, clientID) {
			writeError(w, http.StatusConflict, "DUPLICATE_RESOURCE", "该 Client ID 已被其他应用使用")
			return
		}
	}
	allowedUsers, err := s.parseAllowedUsersLocked(req.AllowedUserIDs)
	if err != nil {
		writeError(w, http.StatusBadRequest, "VALIDATION_ERROR", err.Error())
		return
	}
	permDefs, validCodes, err := normalizeAppPermissions(req.Permissions)
	if err != nil {
		writeError(w, http.StatusBadRequest, "VALIDATION_ERROR", err.Error())
		return
	}
	defaultPerms, err := normalizePermissionCodeList(req.DefaultPermissions, validCodes)
	if err != nil {
		writeError(w, http.StatusBadRequest, "VALIDATION_ERROR", err.Error())
		return
	}
	userPerms, err := s.normalizeUserPermissionsLocked(req.UserPermissions, validCodes, policy, allowedUsers)
	if err != nil {
		writeError(w, http.StatusBadRequest, "VALIDATION_ERROR", err.Error())
		return
	}
	secret := randomToken()
	now := s.now()
	id := s.state.NextAppID
	s.state.NextAppID++
	app := registeredApp{
		ID:                 id,
		Name:               name,
		Description:        strings.TrimSpace(req.Description),
		ClientID:           clientID,
		SecretHash:         sha256Hex(secret),
		RedirectURIs:       redirects,
		HomepageURL:        homepage,
		WebhookURL:         webhook,
		AccessPolicy:       policy,
		AllowedUserIDs:     allowedUsers,
		Claims:             claims,
		StudentIDFill:      req.StudentIDFill,
		Permissions:        permDefs,
		DefaultPermissions: defaultPerms,
		UserPermissions:    userPerms,
		Enabled:            true,
		Version:            1,
		CreatedAt:          now,
		UpdatedAt:          now,
	}
	s.state.Apps[id] = app
	if err := s.persistLocked(); err != nil {
		delete(s.state.Apps, id)
		writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "无法保存应用注册信息")
		return
	}
	writeOK(w, map[string]any{
		"app":          app.view(),
		"clientSecret": secret,
	})
}

func (s *idpStore) handleUpdateApp(w http.ResponseWriter, r *http.Request, _ userAccount) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusNotFound, "RESOURCE_NOT_FOUND", "应用不存在")
		return
	}
	var req struct {
		Name           string   `json:"name"`
		Description    string   `json:"description"`
		RedirectURIs   []string `json:"redirectUris"`
		HomepageURL    string   `json:"homepageUrl"`
		WebhookURL     string   `json:"webhookUrl"`
		AccessPolicy   string   `json:"accessPolicy"`
		AllowedUserIDs []string `json:"allowedUserIds"`
		Enabled        bool     `json:"enabled"`
		Version        int      `json:"version"`
		// Omitted claims / studentIdFill leave the stored values unchanged, so an older client
		// saving the access list cannot silently change what the application receives.
		Claims             *[]string           `json:"claims"`
		StudentIDFill      *bool               `json:"studentIdFill"`
		Permissions        *[]appPermissionDef `json:"permissions"`
		DefaultPermissions *[]string           `json:"defaultPermissions"`
		UserPermissions    map[string][]string `json:"userPermissions"`
	}
	if err := readJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "VALIDATION_ERROR", "请求内容无法解析")
		return
	}
	var claims []string
	if req.Claims != nil {
		normalized, err := normalizeClaims(*req.Claims)
		if err != nil {
			writeError(w, http.StatusBadRequest, "VALIDATION_ERROR", err.Error())
			return
		}
		claims = normalized
	}
	name := strings.TrimSpace(req.Name)
	if name == "" || len([]rune(name)) > 100 {
		writeError(w, http.StatusBadRequest, "VALIDATION_ERROR", "请填写应用名称")
		return
	}
	redirects, err := normalizeRedirectURIs(req.RedirectURIs)
	if err != nil {
		writeError(w, http.StatusBadRequest, "VALIDATION_ERROR", err.Error())
		return
	}
	policy := strings.ToUpper(strings.TrimSpace(req.AccessPolicy))
	if policy != "ALL_AUTHENTICATED" && policy != "RESTRICTED" {
		writeError(w, http.StatusBadRequest, "VALIDATION_ERROR", "访问控制策略必须是 ALL_AUTHENTICATED 或 RESTRICTED")
		return
	}
	homepage := strings.TrimSpace(req.HomepageURL)
	if homepage != "" {
		if _, err := validateRedirectURI(homepage); err != nil {
			writeError(w, http.StatusBadRequest, "VALIDATION_ERROR", "应用主页 URL 无效")
			return
		}
	}
	webhook := strings.TrimSpace(req.WebhookURL)
	if webhook != "" {
		if _, err := validateRedirectURI(webhook); err != nil {
			writeError(w, http.StatusBadRequest, "VALIDATION_ERROR", "Webhook URL 无效")
			return
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	app, ok := s.state.Apps[id]
	if !ok {
		writeError(w, http.StatusNotFound, "RESOURCE_NOT_FOUND", "应用不存在")
		return
	}
	if req.Version > 0 && app.Version != req.Version {
		writeError(w, http.StatusConflict, "RESOURCE_STATE_CONFLICT", "应用已被其他操作修改，请刷新后重试")
		return
	}
	prevApp := app
	allowedUsers, err := s.parseAllowedUsersLocked(req.AllowedUserIDs)
	if err != nil {
		writeError(w, http.StatusBadRequest, "VALIDATION_ERROR", err.Error())
		return
	}
	if claims == nil {
		claims = app.Claims
	}
	studentIDFill := app.StudentIDFill
	if req.StudentIDFill != nil {
		studentIDFill = *req.StudentIDFill
	}
	if err := validateStudentIDFill(claims, studentIDFill); err != nil {
		writeError(w, http.StatusBadRequest, "VALIDATION_ERROR", err.Error())
		return
	}
	app.Claims = claims
	app.StudentIDFill = studentIDFill
	permDefs := app.Permissions
	validCodes := make(map[string]struct{}, len(permDefs))
	for _, p := range permDefs {
		validCodes[p.Code] = struct{}{}
	}
	if req.Permissions != nil {
		permDefs, validCodes, err = normalizeAppPermissions(*req.Permissions)
		if err != nil {
			writeError(w, http.StatusBadRequest, "VALIDATION_ERROR", err.Error())
			return
		}
	}
	defaultPerms := app.DefaultPermissions
	if req.DefaultPermissions != nil {
		defaultPerms, err = normalizePermissionCodeList(*req.DefaultPermissions, validCodes)
		if err != nil {
			writeError(w, http.StatusBadRequest, "VALIDATION_ERROR", err.Error())
			return
		}
	} else if req.Permissions != nil {
		filtered := make([]string, 0, len(defaultPerms))
		for _, code := range defaultPerms {
			if _, ok := validCodes[code]; ok {
				filtered = append(filtered, code)
			}
		}
		defaultPerms = filtered
	}
	userPerms := app.UserPermissions
	if req.UserPermissions != nil {
		userPerms, err = s.normalizeUserPermissionsLocked(req.UserPermissions, validCodes, policy, allowedUsers)
		if err != nil {
			writeError(w, http.StatusBadRequest, "VALIDATION_ERROR", err.Error())
			return
		}
	} else if len(userPerms) > 0 {
		cleaned := make(map[int64][]string, len(userPerms))
		for uid, codes := range userPerms {
			if policy == "RESTRICTED" && !slices.Contains(allowedUsers, uid) {
				continue
			}
			kept := make([]string, 0, len(codes))
			for _, code := range codes {
				if _, ok := validCodes[code]; ok {
					kept = append(kept, code)
				}
			}
			if len(kept) > 0 {
				cleaned[uid] = kept
			}
		}
		if len(cleaned) == 0 {
			userPerms = nil
		} else {
			userPerms = cleaned
		}
	}
	app.Name = name
	app.Description = strings.TrimSpace(req.Description)
	app.RedirectURIs = redirects
	app.HomepageURL = homepage
	app.WebhookURL = webhook
	app.AccessPolicy = policy
	app.AllowedUserIDs = allowedUsers
	app.Permissions = permDefs
	app.DefaultPermissions = defaultPerms
	app.UserPermissions = userPerms
	app.Enabled = req.Enabled
	app.Version++
	app.UpdatedAt = s.now()
	s.state.Apps[id] = app
	s.revokeAppTokensLocked(app.ClientID, &prevApp, &app)
	if err := s.persistLocked(); err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "无法保存应用修改")
		return
	}
	writeOK(w, app.view())
}

func (s *idpStore) handleRotateAppSecret(w http.ResponseWriter, r *http.Request, _ userAccount) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusNotFound, "RESOURCE_NOT_FOUND", "应用不存在")
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	app, ok := s.state.Apps[id]
	if !ok {
		writeError(w, http.StatusNotFound, "RESOURCE_NOT_FOUND", "应用不存在")
		return
	}
	secret := randomToken()
	app.SecretHash = sha256Hex(secret)
	app.Version++
	app.UpdatedAt = s.now()
	s.state.Apps[id] = app
	if err := s.persistLocked(); err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "无法重置应用密钥")
		return
	}
	writeOK(w, map[string]any{
		"app":          app.view(),
		"clientSecret": secret,
	})
}

func (s *idpStore) handleDeleteApp(w http.ResponseWriter, r *http.Request, _ userAccount) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusNotFound, "RESOURCE_NOT_FOUND", "应用不存在")
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	app, ok := s.state.Apps[id]
	if !ok {
		writeError(w, http.StatusNotFound, "RESOURCE_NOT_FOUND", "应用不存在")
		return
	}
	s.revokeAppTokensLocked(app.ClientID, nil, nil)
	delete(s.state.Apps, id)
	if err := s.persistLocked(); err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "无法删除应用")
		return
	}
	writeOK(w, nil)
}
