package main

import (
	"cmp"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"golang.org/x/crypto/bcrypt"
)

var (
	errLoginRateLimited = errors.New("登录尝试过于频繁，请稍后再试")
	errAltchaRequired   = errors.New("请先完成安全验证")
	errAccountDisabled  = errors.New("该账号已被停用，请联系管理员")
	usernamePattern     = regexp.MustCompile(`^[A-Za-z0-9_.-]{3,64}$`)
	wecomPattern        = regexp.MustCompile(`^[A-Za-z0-9_@.-]{0,64}$`)
	emailPattern        = regexp.MustCompile(`^[^\s@]+@[^\s@]+\.[^\s@]+$`)
)

const passwordChars = "ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz23456789"
const dummyBcryptHash = "$2a$10$wHhY5zYDsMdG2mvvEJPi7eM6FBfXwLwqEyqfL7IGRBxV6JrxEzk3q"

func cleanUsername(value string) string {
	var b strings.Builder
	for _, r := range strings.TrimSpace(value) {
		if r == '\u200b' || r == '\u200c' || r == '\u200d' || r == '\ufeff' {
			continue
		}
		if r >= 0xFF01 && r <= 0xFF5E {
			r -= 0xFEE0
		}
		b.WriteRune(r)
	}
	return strings.TrimSpace(b.String())
}

func cleanEmail(value string) string {
	cleaned := strings.ToLower(cleanUsername(value))
	return cleaned
}

func validPassword(password string) bool {
	if len(password) < 10 || len(password) > 72 {
		return false
	}
	var hasLetter, hasDigit bool
	for _, r := range password {
		if unicode.IsLetter(r) {
			hasLetter = true
		} else if unicode.IsDigit(r) {
			hasDigit = true
		}
	}
	return hasLetter && hasDigit
}

func generateInitialPassword() []byte {
	password := make([]byte, 16)
	copy(password, "P1!")
	_, _ = rand.Read(password[3:])
	for i := 3; i < len(password); i++ {
		password[i] = passwordChars[int(password[i])%len(passwordChars)]
	}
	return password
}

func (s *idpStore) usernameTakenLocked(username string, excludeID int64) bool {
	for id, u := range s.state.Users {
		if !u.Deleted && id != excludeID && strings.EqualFold(u.Username, username) {
			return true
		}
	}
	for _, app := range s.state.Applications {
		if app.Status == "PENDING" && strings.EqualFold(app.PendingUsername, username) {
			return true
		}
	}
	return false
}

func (s *idpStore) emailTakenLocked(email string, excludeID int64) bool {
	if email == "" {
		return false
	}
	for id, u := range s.state.Users {
		if !u.Deleted && id != excludeID && u.Email != "" && strings.EqualFold(u.Email, email) {
			return true
		}
	}
	for _, app := range s.state.Applications {
		if app.Status == "PENDING" && app.PendingEmail != "" && strings.EqualFold(app.PendingEmail, email) {
			return true
		}
	}
	return false
}

func (s *idpStore) wecomTakenLocked(wecom string, excludeID int64) bool {
	if wecom == "" {
		return false
	}
	for id, u := range s.state.Users {
		if !u.Deleted && id != excludeID && u.WecomUserid != "" && strings.EqualFold(u.WecomUserid, wecom) {
			return true
		}
	}
	return false
}

func (s *idpStore) isLastEnabledAdminLocked(targetID int64) bool {
	target, ok := s.state.Users[targetID]
	if !ok || target.Deleted || !target.Admin || !target.Enabled {
		return false
	}
	count := 0
	for _, u := range s.state.Users {
		if !u.Deleted && u.Admin && u.Enabled {
			count++
		}
	}
	return count <= 1
}

func (s *idpStore) revokeUserSessionsLocked(userID int64) {
	s.risk.forgetUser(userID)
	for k, sess := range s.sessions {
		if sess.UserID == userID {
			delete(s.sessions, k)
		}
	}
	for k, tok := range s.accessTokens {
		if tok.UserID == userID {
			delete(s.accessTokens, k)
		}
	}
	for k, tok := range s.refreshTokens {
		if tok.UserID == userID {
			delete(s.refreshTokens, k)
		}
	}
	for k, g := range s.grants {
		if g.UserID == userID {
			delete(s.grants, k)
		}
	}
}

func (s *idpStore) authenticate(identifier, password string, exemptUserID int64, entry *loginLog) (userAccount, error) {
	cleaned := cleanUsername(identifier)
	email := cleanEmail(identifier)
	s.mu.Lock()
	var candidates []userAccount
	for _, u := range s.state.Users {
		if u.Deleted {
			continue
		}
		if u.Username == cleaned || u.Username == strings.TrimSpace(identifier) {
			candidates = append([]userAccount{u}, candidates...)
		} else if email != "" && strings.Contains(email, "@") && strings.EqualFold(u.Email, email) {
			candidates = append(candidates, u)
		}
	}
	s.mu.Unlock()

	// Match against the current account ID, even if a username or e-mail
	// has been reassigned since the device last signed in.
	if exemptUserID != 0 && (len(candidates) != 1 || candidates[0].ID != exemptUserID) {
		return userAccount{}, errAltchaRequired
	}
	// Keep the canonical account, never the submitted identifier (it may
	// be a private email address or even a password typed into the wrong box).
	if len(candidates) == 1 {
		entry.UserID, entry.Username = candidates[0].ID, candidates[0].Username
	}

	// The username and e-mail of one account share a budget across IPs.
	// Unknown identifiers also have a budget and still use the dummy hash.
	key := sha256Hex(email)
	if len(candidates) > 0 {
		key = strconv.FormatInt(candidates[0].ID, 10)
	}
	if !s.passwords.account.allow(key) {
		return userAccount{}, errLoginRateLimited
	}
	if len(candidates) == 0 {
		_ = bcrypt.CompareHashAndPassword([]byte(dummyBcryptHash), []byte(password))
		return userAccount{}, errors.New("账号、邮箱或密码错误")
	}
	for _, candidate := range candidates {
		if bcrypt.CompareHashAndPassword([]byte(candidate.PasswordHash), []byte(password)) == nil {
			if !candidate.Enabled {
				return userAccount{}, errAccountDisabled
			}
			return candidate, nil
		}
	}
	return userAccount{}, errors.New("账号、邮箱或密码错误")
}

func (s *idpStore) createSessionLocked(w http.ResponseWriter, userID int64) {
	token := randomToken()
	now := s.now()
	for k, v := range s.sessions {
		if !now.Before(v.ExpiresAt) {
			delete(s.sessions, k)
		}
	}
	s.sessions[token] = webSession{UserID: userID, ExpiresAt: now.Add(sessionDuration)}
	setCookie(w, sessionCookieName, token, int(sessionDuration.Seconds()))
}

func (s *idpStore) currentUser(r *http.Request) (userAccount, bool) {
	cookie, err := r.Cookie(sessionCookieName)
	if err != nil || !validToken(cookie.Value) {
		return userAccount{}, false
	}
	now := s.now()
	s.mu.Lock()
	defer s.mu.Unlock()
	sess, ok := s.sessions[cookie.Value]
	if !ok || !now.Before(sess.ExpiresAt) {
		delete(s.sessions, cookie.Value)
		return userAccount{}, false
	}
	user, ok := s.state.Users[sess.UserID]
	if !ok || user.Deleted || !user.Enabled {
		delete(s.sessions, cookie.Value)
		return userAccount{}, false
	}
	return user, true
}

func (s *idpStore) handleGetSettings(w http.ResponseWriter, _ *http.Request) {
	s.mu.Lock()
	settings := s.state.Settings
	s.mu.Unlock()
	writeOK(w, map[string]any{
		"slogan":    settings.Slogan,
		"updatedAt": settings.UpdatedAt,
		// mailEnabled tells the sign-in pages whether e-mail verification and
		// self-service password reset can work.
		"mailEnabled": s.mailer != nil,
	})
}

func (s *idpStore) handleUpdateSettings(w http.ResponseWriter, r *http.Request, _ userAccount) {
	var req struct {
		Slogan string `json:"slogan"`
	}
	if err := readJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "VALIDATION_ERROR", "请求内容无法解析")
		return
	}
	slogan := strings.TrimSpace(req.Slogan)
	if slogan == "" || len([]rune(slogan)) > 120 {
		writeError(w, http.StatusBadRequest, "VALIDATION_ERROR", "标语不能为空，且不能超过 120 个字符")
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.state.Settings = siteSettings{Slogan: slogan, UpdatedAt: s.now()}
	if err := s.persistLocked(); err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "无法保存标语设置")
		return
	}
	writeOK(w, s.state.Settings)
}

func (s *idpStore) handleLogin(w http.ResponseWriter, r *http.Request) {
	if !s.passwords.loginIP.allow(clientAddress(r)) {
		writeError(w, http.StatusTooManyRequests, "RATE_LIMITED", errLoginRateLimited.Error())
		return
	}
	var req struct {
		verificationFields
		Username string `json:"username"`
		Password string `json:"password"`
		Website  string `json:"website"`
	}
	if !s.readPasswordRequest(w, r, &req) {
		return
	}
	signals := s.risk.signals(r, req.Fingerprints)
	entry := s.audit.attempt(r, req.Fingerprints)
	// Only record same-origin, IP-limited, successfully decrypted attempts.
	// Successful logins must be persisted before we issue a session.
	defer func() {
		if entry.Result != "SUCCESS" {
			s.recordLogin(entry)
		}
	}()
	var exemptUserID int64
	if req.Altcha == "" {
		exemptUserID = s.risk.takeExemption(signals, s.now())
		if exemptUserID == 0 {
			invalidAltcha(w)
			return
		}
		entry.Verification = "EXEMPT"
	} else {
		var ok bool
		entry.AltchaCost, ok = s.verifyAltcha(r, "login", req.verificationFields)
		if !ok {
			invalidAltcha(w)
			return
		}
		entry.Verification = "VERIFIED"
	}
	// Only charge the risk budget for attempts with a proof or exemption.
	if req.Website != "" {
		entry.Result = "HONEYPOT"
		s.risk.failed(signals, s.now(), failureStep)
		invalidAltcha(w)
		return
	}
	if strings.TrimSpace(req.Username) == "" || req.Password == "" {
		entry.Result = "INVALID_INPUT"
		writeError(w, http.StatusBadRequest, "VALIDATION_ERROR", "请输入账号或邮箱以及密码")
		return
	}
	user, err := s.authenticate(req.Username, req.Password, exemptUserID, &entry)
	if errors.Is(err, errAltchaRequired) {
		entry.Verification = "REJECTED"
		invalidAltcha(w)
		return
	}
	if err != nil {
		s.risk.failed(signals, s.now(), 1)
		if errors.Is(err, errLoginRateLimited) {
			entry.Result = "RATE_LIMITED"
			writeError(w, http.StatusTooManyRequests, "RATE_LIMITED", err.Error())
			return
		}
		entry.Result = "INVALID_CREDENTIALS"
		if errors.Is(err, errAccountDisabled) {
			entry.Result = "DISABLED"
		}
		writeError(w, http.StatusUnauthorized, "UNAUTHORIZED", err.Error())
		return
	}
	// A password reset or disabling the account during bcrypt must not
	// restore the sessions or device trust it just revoked.
	s.mu.Lock()
	current := s.state.Users[user.ID]
	if !current.Enabled || current.Deleted || current.PasswordHash != user.PasswordHash {
		s.mu.Unlock()
		entry.Result = "ACCOUNT_CHANGED"
		writeError(w, http.StatusUnauthorized, "UNAUTHORIZED", "账号状态已变更，请重新登录")
		return
	}
	entry.Result = "SUCCESS"
	entry.UserID, entry.Username = current.ID, current.Username
	if !s.recordLogin(entry) {
		s.mu.Unlock()
		writeError(w, http.StatusServiceUnavailable, "SERVICE_UNAVAILABLE", "暂时无法完成登录，请稍后重试")
		return
	}
	s.createSessionLocked(w, current.ID)
	s.risk.remember(w, signals, s.now(), current)
	s.mu.Unlock()
	writeOK(w, map[string]any{
		"user":               current.view(),
		"mustChangePassword": current.MustChangePassword,
	})
}

func (s *idpStore) handleLogout(w http.ResponseWriter, r *http.Request) {
	if cookie, err := r.Cookie(sessionCookieName); err == nil {
		s.mu.Lock()
		delete(s.sessions, cookie.Value)
		s.mu.Unlock()
	}
	setCookie(w, sessionCookieName, "", -1)
	writeOK(w, nil)
}

func (s *idpStore) handleMe(w http.ResponseWriter, _ *http.Request, user userAccount) {
	s.mu.Lock()
	apps := make([]map[string]string, 0)
	for _, app := range s.state.Apps {
		if app.Enabled && s.canAccessAppLocked(user, app) {
			apps = append(apps, map[string]string{
				"id":          strconv.FormatInt(app.ID, 10),
				"name":        app.Name,
				"clientId":    app.ClientID,
				"description": app.Description,
				"homepageUrl": app.HomepageURL,
			})
		}
	}
	slogan := s.state.Settings.Slogan
	s.mu.Unlock()
	writeOK(w, map[string]any{
		"user":   user.view(),
		"apps":   apps,
		"slogan": slogan,
	})
}

func (s *idpStore) handleInitialPassword(w http.ResponseWriter, r *http.Request, user userAccount) {
	var req struct {
		verificationFields
		InitialPassword string `json:"initialPassword"`
		NewPassword     string `json:"newPassword"`
	}
	if !s.readPasswordRequest(w, r, &req) || !s.requireAltcha(w, r, "initial", req.verificationFields) {
		return
	}
	if !validPassword(req.NewPassword) {
		writeError(w, http.StatusBadRequest, "VALIDATION_ERROR", "密码至少10位，且必须包含字母和数字")
		return
	}
	if bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(req.InitialPassword)) != nil {
		s.risk.failed(s.risk.signals(r, req.Fingerprints), s.now(), 1)
		writeError(w, http.StatusUnauthorized, "UNAUTHORIZED", "初始密码错误")
		return
	}
	if req.InitialPassword == req.NewPassword {
		writeError(w, http.StatusBadRequest, "VALIDATION_ERROR", "新密码不能与初始密码相同")
		return
	}
	if current, ok := s.changeOwnPassword(w, user, req.NewPassword); ok {
		writeOK(w, current.view())
	}
}

func (s *idpStore) handleChangePassword(w http.ResponseWriter, r *http.Request, user userAccount) {
	var req struct {
		OldPassword string `json:"oldPassword"`
		NewPassword string `json:"newPassword"`
	}
	if !s.readPasswordRequest(w, r, &req) {
		return
	}
	if !validPassword(req.NewPassword) {
		writeError(w, http.StatusBadRequest, "VALIDATION_ERROR", "密码至少10位，且必须包含字母和数字")
		return
	}
	if bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(req.OldPassword)) != nil {
		writeError(w, http.StatusUnauthorized, "UNAUTHORIZED", "当前密码错误")
		return
	}
	if _, ok := s.changeOwnPassword(w, user, req.NewPassword); ok {
		writeOK(w, nil)
	}
}

func (s *idpStore) changeOwnPassword(w http.ResponseWriter, user userAccount, password string) (userAccount, bool) {
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "密码加密失败")
		return userAccount{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	current := s.state.Users[user.ID]
	if !current.Enabled || current.Deleted || current.PasswordHash != user.PasswordHash {
		writeError(w, http.StatusUnauthorized, "UNAUTHORIZED", "账号状态已变更，请重新登录")
		return userAccount{}, false
	}
	current, err = s.replacePasswordLocked(current, hash, false)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "无法保存新密码")
		return userAccount{}, false
	}
	s.createSessionLocked(w, user.ID)
	return current, true
}

// All password replacements invalidate reset links, sessions, app tokens and
// device trust. In particular, other sessions using an initial password must
// not gain full access when the owner finishes setting their new password.
func (s *idpStore) replacePasswordLocked(user userAccount, hash []byte, temporary bool) (userAccount, error) {
	user.PasswordHash = string(hash)
	user.MustChangePassword = temporary
	user.Version++
	user.UpdatedAt = s.now()
	s.state.Users[user.ID] = user
	if err := s.persistLocked(); err != nil {
		return userAccount{}, err
	}
	s.dropPasswordResetsLocked(user.ID)
	s.revokeUserSessionsLocked(user.ID)
	return user, nil
}

func (s *idpStore) handleListUsers(w http.ResponseWriter, r *http.Request, _ userAccount) {
	keyword := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("keyword")))
	s.mu.Lock()
	items := make([]userView, 0, len(s.state.Users))
	for _, u := range s.state.Users {
		if u.Deleted {
			continue
		}
		if keyword != "" &&
			!strings.Contains(strings.ToLower(u.Username), keyword) &&
			!strings.Contains(strings.ToLower(u.DisplayName), keyword) &&
			!strings.Contains(strings.ToLower(u.Email), keyword) &&
			!strings.Contains(strings.ToLower(u.StudentID), keyword) {
			continue
		}
		items = append(items, u.view())
	}
	s.mu.Unlock()
	slices.SortFunc(items, func(a, b userView) int {
		return cmp.Compare(a.ID, b.ID)
	})
	writeOK(w, items)
}

func (s *idpStore) handleCreateUser(w http.ResponseWriter, r *http.Request, _ userAccount) {
	var req struct {
		ReplyKey    []byte `json:"replyKey"`
		Username    string `json:"username"`
		DisplayName string `json:"displayName"`
		Email       string `json:"email"`
		Phone       string `json:"phone"`
		WecomUserid string `json:"wecomUserid"`
		StudentID   string `json:"studentId"`
		Admin       bool   `json:"admin"`
	}
	if !s.readPasswordRequest(w, r, &req) {
		return
	}
	username := cleanUsername(req.Username)
	displayName := strings.TrimSpace(req.DisplayName)
	email := cleanEmail(req.Email)
	phone := strings.TrimSpace(req.Phone)
	wecom := strings.TrimSpace(req.WecomUserid)
	if !usernamePattern.MatchString(username) || strings.HasPrefix(strings.ToLower(username), "del.") {
		writeError(w, http.StatusBadRequest, "VALIDATION_ERROR", "登录账号须为 3-64 位字母、数字或 ._-，且不能以 del. 开头")
		return
	}
	if displayName == "" || len([]rune(displayName)) > 100 {
		writeError(w, http.StatusBadRequest, "VALIDATION_ERROR", "请填写显示姓名（不超过 100 个字符）")
		return
	}
	if email != "" && (!emailPattern.MatchString(email) || len(email) > 255) {
		writeError(w, http.StatusBadRequest, "VALIDATION_ERROR", "请输入有效的邮箱地址")
		return
	}
	if !wecomPattern.MatchString(wecom) {
		writeError(w, http.StatusBadRequest, "VALIDATION_ERROR", "企业微信 UserID 只能包含字母、数字和 _-@. ，且不超过 64 个字符")
		return
	}
	studentID, err := normalizeStudentID(req.StudentID)
	if err != nil {
		writeError(w, http.StatusBadRequest, "VALIDATION_ERROR", err.Error())
		return
	}
	hash, sealed, ok := s.prepareInitialPassword(w, r, req.ReplyKey)
	if !ok {
		return
	}

	s.mu.Lock()
	if s.usernameTakenLocked(username, 0) {
		s.mu.Unlock()
		writeError(w, http.StatusConflict, "DUPLICATE_RESOURCE", "登录账号已被其他用户或待审核的注册申请使用")
		return
	}
	if s.emailTakenLocked(email, 0) {
		s.mu.Unlock()
		writeError(w, http.StatusConflict, "DUPLICATE_RESOURCE", "邮箱已被其他用户或待审核的注册申请使用")
		return
	}
	if s.wecomTakenLocked(wecom, 0) {
		s.mu.Unlock()
		writeError(w, http.StatusConflict, "DUPLICATE_RESOURCE", "企业微信 UserID 已被其他用户使用")
		return
	}
	if s.studentIDTakenLocked(studentID, 0) {
		s.mu.Unlock()
		writeError(w, http.StatusConflict, "DUPLICATE_RESOURCE", "学号已被其他用户使用")
		return
	}
	now := s.now()
	id := s.state.NextUserID
	s.state.NextUserID++
	created := userAccount{
		ID:                 id,
		Username:           username,
		PasswordHash:       string(hash),
		DisplayName:        displayName,
		Email:              email,
		Phone:              phone,
		WecomUserid:        wecom,
		StudentID:          studentID,
		Admin:              req.Admin,
		Enabled:            true,
		MustChangePassword: true,
		Version:            1,
		CreatedAt:          now,
		UpdatedAt:          now,
	}
	s.state.Users[id] = created
	if err := s.persistLocked(); err != nil {
		s.mu.Unlock()
		writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "无法保存账号")
		return
	}
	s.mu.Unlock()
	writeOK(w, map[string]any{
		"user":                     created.view(),
		"encryptedInitialPassword": sealed,
	})
}

func (s *idpStore) handleUpdateUser(w http.ResponseWriter, r *http.Request, _ userAccount) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusNotFound, "RESOURCE_NOT_FOUND", "用户不存在")
		return
	}
	var req struct {
		Username    string `json:"username"`
		DisplayName string `json:"displayName"`
		Email       string `json:"email"`
		Phone       string `json:"phone"`
		WecomUserid string `json:"wecomUserid"`
		// StudentID is a pointer so that clients unaware of the field (older admin UIs) leave
		// the stored value alone instead of silently clearing it.
		StudentID *string `json:"studentId"`
		Admin     bool    `json:"admin"`
		Enabled   bool    `json:"enabled"`
		Version   int     `json:"version"`
	}
	if err := readJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "VALIDATION_ERROR", "请求内容无法解析")
		return
	}
	displayName := strings.TrimSpace(req.DisplayName)
	if displayName == "" || len([]rune(displayName)) > 100 {
		writeError(w, http.StatusBadRequest, "VALIDATION_ERROR", "请填写显示姓名")
		return
	}
	email := cleanEmail(req.Email)
	if email != "" && (!emailPattern.MatchString(email) || len(email) > 255) {
		writeError(w, http.StatusBadRequest, "VALIDATION_ERROR", "请输入有效的邮箱地址")
		return
	}
	wecom := strings.TrimSpace(req.WecomUserid)
	if !wecomPattern.MatchString(wecom) {
		writeError(w, http.StatusBadRequest, "VALIDATION_ERROR", "企业微信 UserID 格式不合法")
		return
	}
	var studentID *string
	if req.StudentID != nil {
		normalized, err := normalizeStudentID(*req.StudentID)
		if err != nil {
			writeError(w, http.StatusBadRequest, "VALIDATION_ERROR", err.Error())
			return
		}
		studentID = &normalized
	}

	s.mu.Lock()
	existing, ok := s.state.Users[id]
	if !ok || existing.Deleted {
		s.mu.Unlock()
		writeError(w, http.StatusNotFound, "RESOURCE_NOT_FOUND", "用户不存在")
		return
	}
	if req.Version > 0 && existing.Version != req.Version {
		s.mu.Unlock()
		writeError(w, http.StatusConflict, "RESOURCE_STATE_CONFLICT", "用户已被其他操作修改，请刷新后重试")
		return
	}
	if s.isLastEnabledAdminLocked(id) && (!req.Admin || !req.Enabled) {
		s.mu.Unlock()
		writeError(w, http.StatusConflict, "RESOURCE_STATE_CONFLICT", "不能停用或移除唯一可用管理员的权限")
		return
	}
	username := existing.Username
	if strings.TrimSpace(req.Username) != "" {
		username = cleanUsername(req.Username)
	}
	if !usernamePattern.MatchString(username) || strings.HasPrefix(strings.ToLower(username), "del.") {
		s.mu.Unlock()
		writeError(w, http.StatusBadRequest, "VALIDATION_ERROR", "登录账号须为 3-64 位字母、数字或 ._-，且不能以 del. 开头")
		return
	}
	if s.usernameTakenLocked(username, id) {
		s.mu.Unlock()
		writeError(w, http.StatusConflict, "DUPLICATE_RESOURCE", "登录账号已被其他用户或待审核的注册申请使用")
		return
	}
	if s.emailTakenLocked(email, id) {
		s.mu.Unlock()
		writeError(w, http.StatusConflict, "DUPLICATE_RESOURCE", "邮箱已被其他用户或待审核的注册申请使用")
		return
	}
	if s.wecomTakenLocked(wecom, id) {
		s.mu.Unlock()
		writeError(w, http.StatusConflict, "DUPLICATE_RESOURCE", "企业微信 UserID 已被其他用户使用")
		return
	}
	if studentID != nil && s.studentIDTakenLocked(*studentID, id) {
		s.mu.Unlock()
		writeError(w, http.StatusConflict, "DUPLICATE_RESOURCE", "学号已被其他用户使用")
		return
	}
	existing.Username = username
	existing.DisplayName = displayName
	existing.Email = email
	existing.Phone = strings.TrimSpace(req.Phone)
	existing.WecomUserid = wecom
	if studentID != nil {
		existing.StudentID = *studentID
	}
	existing.Admin = req.Admin
	existing.Enabled = req.Enabled
	existing.Version++
	existing.UpdatedAt = s.now()
	s.state.Users[id] = existing
	if err := s.persistLocked(); err != nil {
		s.mu.Unlock()
		writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "无法保存账号更改")
		return
	}
	if !existing.Enabled {
		s.revokeUserSessionsLocked(id)
	}
	s.mu.Unlock()
	writeOK(w, existing.view())
}

func (s *idpStore) handleToggleUser(enabled bool) func(http.ResponseWriter, *http.Request, userAccount) {
	return func(w http.ResponseWriter, r *http.Request, _ userAccount) {
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil || id <= 0 {
			writeError(w, http.StatusNotFound, "RESOURCE_NOT_FOUND", "用户不存在")
			return
		}
		s.mu.Lock()
		existing, ok := s.state.Users[id]
		if !ok || existing.Deleted {
			s.mu.Unlock()
			writeError(w, http.StatusNotFound, "RESOURCE_NOT_FOUND", "用户不存在")
			return
		}
		if !enabled && s.isLastEnabledAdminLocked(id) {
			s.mu.Unlock()
			writeError(w, http.StatusConflict, "RESOURCE_STATE_CONFLICT", "不能停用唯一可用的管理员")
			return
		}
		existing.Enabled = enabled
		existing.Version++
		existing.UpdatedAt = s.now()
		s.state.Users[id] = existing
		if err := s.persistLocked(); err != nil {
			s.mu.Unlock()
			writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "无法保存状态")
			return
		}
		if !enabled {
			s.revokeUserSessionsLocked(id)
		}
		s.mu.Unlock()
		writeOK(w, existing.view())
	}
}

func (s *idpStore) handleResetPassword(w http.ResponseWriter, r *http.Request, _ userAccount) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusNotFound, "RESOURCE_NOT_FOUND", "用户不存在")
		return
	}
	var req struct {
		verificationFields
		ReplyKey []byte `json:"replyKey"`
	}
	if !s.readPasswordRequest(w, r, &req) || !s.requireAltcha(w, r, "admin-reset", req.verificationFields) {
		return
	}
	hash, sealed, ok := s.prepareInitialPassword(w, r, req.ReplyKey)
	if !ok {
		return
	}
	s.mu.Lock()
	existing, ok := s.state.Users[id]
	if !ok || existing.Deleted {
		s.mu.Unlock()
		writeError(w, http.StatusNotFound, "RESOURCE_NOT_FOUND", "用户不存在")
		return
	}
	if _, err := s.replacePasswordLocked(existing, hash, true); err != nil {
		s.mu.Unlock()
		writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "无法重置密码")
		return
	}
	s.mu.Unlock()
	writeOK(w, map[string]any{"encryptedInitialPassword": sealed})
}

func (s *idpStore) handleDeleteUser(w http.ResponseWriter, r *http.Request, current userAccount) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusNotFound, "RESOURCE_NOT_FOUND", "用户不存在")
		return
	}
	if id == current.ID {
		writeError(w, http.StatusConflict, "RESOURCE_STATE_CONFLICT", "不能删除当前登录的账号")
		return
	}
	s.mu.Lock()
	existing, ok := s.state.Users[id]
	if !ok || existing.Deleted {
		s.mu.Unlock()
		writeError(w, http.StatusNotFound, "RESOURCE_NOT_FOUND", "用户不存在")
		return
	}
	if s.isLastEnabledAdminLocked(id) {
		s.mu.Unlock()
		writeError(w, http.StatusConflict, "RESOURCE_STATE_CONFLICT", "不能删除唯一可用的管理员")
		return
	}
	freed := "del." + strconv.FormatInt(id, 10) + "." + existing.Username
	if len(freed) > 64 {
		freed = freed[:64]
	}
	existing.Username = freed
	existing.Email = ""
	existing.WecomUserid = ""
	existing.StudentID = ""
	existing.Enabled = false
	existing.Deleted = true
	existing.Version++
	existing.UpdatedAt = s.now()
	s.state.Users[id] = existing
	for appID, app := range s.state.Apps {
		changed := false
		if slices.Contains(app.AllowedUserIDs, id) {
			app.AllowedUserIDs = slices.DeleteFunc(app.AllowedUserIDs, func(uid int64) bool { return uid == id })
			changed = true
		}
		if _, hasPerms := app.UserPermissions[id]; hasPerms {
			delete(app.UserPermissions, id)
			changed = true
		}
		if changed {
			s.state.Apps[appID] = app
		}
	}
	if err := s.persistLocked(); err != nil {
		s.mu.Unlock()
		writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "无法删除账号")
		return
	}
	s.revokeUserSessionsLocked(id)
	s.mu.Unlock()
	writeOK(w, nil)
}

func readJSON(w http.ResponseWriter, r *http.Request, dst any) error {
	body := http.MaxBytesReader(w, r.Body, 64<<10)
	defer body.Close()
	return json.NewDecoder(body).Decode(dst)
}
