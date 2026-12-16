package main

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"
)

// Self-service password reset by e-mail.
//
// Anyone may ask for a reset by username or e-mail; the response never reveals whether an
// account matched, and the e-mail is sent in the background so response time does not either.
// A matching enabled account with an e-mail on file receives a one-time link valid for
// passwordResetTTL. The link is bound to the password hash and e-mail at issue time, so it
// dies as soon as the password is changed by any route (including an administrator's
// temporary-password reset, which is unchanged) or the e-mail is changed.
const (
	passwordResetTTL            = 30 * time.Minute
	passwordResetResendInterval = 60 * time.Second
	passwordResetRequestMessage = "如果该账号或邮箱已在认证中心登记，重置链接已发送到账号绑定的邮箱，请查收（链接 30 分钟内有效）。"
	passwordResetInvalidMessage = "重置链接无效或已过期，请重新申请找回密码"
)

type passwordResetToken struct {
	UserID       int64
	ExpiresAt    time.Time
	PasswordHash string
	Email        string
}

func (s *idpStore) prunePasswordResetsLocked(now time.Time) {
	for key, t := range s.resetTokens {
		if !now.Before(t.ExpiresAt) {
			delete(s.resetTokens, key)
		}
	}
	for userID, at := range s.resetSentAt {
		if now.Sub(at) >= passwordResetResendInterval {
			delete(s.resetSentAt, userID)
		}
	}
}

func (s *idpStore) dropPasswordResetsLocked(userID int64) {
	for key, t := range s.resetTokens {
		if t.UserID == userID {
			delete(s.resetTokens, key)
		}
	}
}

// findResetAccountLocked matches the identifier against usernames and e-mails (case-insensitive).
func (s *idpStore) findResetAccountLocked(identifier string) (userAccount, bool) {
	username := cleanUsername(identifier)
	email := cleanEmail(identifier)
	for _, u := range s.state.Users {
		if u.Deleted {
			continue
		}
		if strings.EqualFold(u.Username, username) || (u.Email != "" && strings.EqualFold(u.Email, email)) {
			return u, true
		}
	}
	return userAccount{}, false
}

// resetTokenLocked resolves a raw reset token to its still-valid account.
func (s *idpStore) resetTokenLocked(raw string, now time.Time) (string, userAccount, bool) {
	raw = strings.TrimSpace(raw)
	if !validToken(raw) {
		return "", userAccount{}, false
	}
	key := sha256Hex(raw)
	token, ok := s.resetTokens[key]
	if !ok {
		return "", userAccount{}, false
	}
	user, exists := s.state.Users[token.UserID]
	if !now.Before(token.ExpiresAt) || !exists || user.Deleted || !user.Enabled ||
		user.PasswordHash != token.PasswordHash || !strings.EqualFold(user.Email, token.Email) {
		delete(s.resetTokens, key)
		return "", userAccount{}, false
	}
	return key, user, true
}

func (s *idpStore) handleRequestPasswordReset(limiter *registrationRateLimiter) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !limiter.allow(clientAddress(r)) {
			writeError(w, http.StatusTooManyRequests, "RATE_LIMITED", "操作过于频繁，请稍后再试")
			return
		}
		var req struct {
			Identifier string `json:"identifier"`
		}
		if err := readJSON(w, r, &req); err != nil {
			writeError(w, http.StatusBadRequest, "VALIDATION_ERROR", "请求内容无法解析")
			return
		}
		identifier := strings.TrimSpace(req.Identifier)
		if identifier == "" || len(identifier) > 255 {
			writeError(w, http.StatusBadRequest, "VALIDATION_ERROR", "请输入登录账号或邮箱")
			return
		}
		if s.mailer == nil {
			writeError(w, http.StatusServiceUnavailable, "MAIL_NOT_CONFIGURED", "认证中心尚未接入邮件服务，暂时无法通过邮箱找回密码，请联系管理员重置")
			return
		}

		s.mu.Lock()
		now := s.now()
		s.prunePasswordResetsLocked(now)
		var mail *outgoingMail
		var tokenKey string
		if user, ok := s.findResetAccountLocked(identifier); ok && user.Enabled && user.Email != "" {
			if _, recent := s.resetSentAt[user.ID]; !recent {
				// Only the newest link works; asking again retires the earlier ones.
				s.dropPasswordResetsLocked(user.ID)
				token := randomToken()
				tokenKey = sha256Hex(token)
				s.resetTokens[tokenKey] = passwordResetToken{
					UserID:       user.ID,
					ExpiresAt:    now.Add(passwordResetTTL),
					PasswordHash: user.PasswordHash,
					Email:        user.Email,
				}
				s.resetSentAt[user.ID] = now
				mail = &outgoingMail{
					To:           user.Email,
					ToName:       user.DisplayName,
					TemplateCode: mailTemplatePasswordReset,
					Variables: map[string]string{
						"recipientName":  user.DisplayName,
						"username":       user.Username,
						"resetUrl":       s.origin + "/#reset-password?token=" + token,
						"expiresMinutes": strconv.Itoa(int(passwordResetTTL / time.Minute)),
						"requestedAt":    now.In(beijing).Format("2006-01-02 15:04"),
					},
				}
			}
		}
		s.mu.Unlock()

		if mail != nil {
			msg := *mail
			s.background(func() {
				ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
				defer cancel()
				if err := s.sendMail(ctx, msg); err != nil {
					s.logger.Error("发送找回密码邮件失败", "error", err)
					s.mu.Lock()
					delete(s.resetTokens, tokenKey)
					s.mu.Unlock()
				}
			})
		}
		writeOK(w, map[string]any{
			"message":        passwordResetRequestMessage,
			"expiresMinutes": int(passwordResetTTL / time.Minute),
		})
	}
}

func (s *idpStore) handleInspectPasswordReset(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Token string `json:"token"`
	}
	if err := readJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "VALIDATION_ERROR", "请求内容无法解析")
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	key, user, ok := s.resetTokenLocked(req.Token, s.now())
	if !ok {
		writeError(w, http.StatusBadRequest, "INVALID_RESET_TOKEN", passwordResetInvalidMessage)
		return
	}
	writeOK(w, map[string]any{
		"username":    user.Username,
		"displayName": user.DisplayName,
		"expiresAt":   s.resetTokens[key].ExpiresAt,
	})
}

func (s *idpStore) handleConfirmPasswordReset(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Token           string `json:"token"`
		NewPassword     string `json:"newPassword"`
		ConfirmPassword string `json:"confirmPassword"`
	}
	if err := readJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "VALIDATION_ERROR", "请求内容无法解析")
		return
	}
	if req.NewPassword != req.ConfirmPassword {
		writeError(w, http.StatusBadRequest, "VALIDATION_ERROR", "两次输入的新密码不一致")
		return
	}
	if !validPassword(req.NewPassword) {
		writeError(w, http.StatusBadRequest, "VALIDATION_ERROR", "密码至少10位，且必须包含字母和数字")
		return
	}
	s.mu.Lock()
	_, _, ok := s.resetTokenLocked(req.Token, s.now())
	s.mu.Unlock()
	if !ok {
		writeError(w, http.StatusBadRequest, "INVALID_RESET_TOKEN", passwordResetInvalidMessage)
		return
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(req.NewPassword), bcrypt.DefaultCost)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "密码加密失败")
		return
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	// Re-resolve under the lock: the token may have been spent or invalidated while hashing.
	key, user, ok := s.resetTokenLocked(req.Token, s.now())
	if !ok {
		writeError(w, http.StatusBadRequest, "INVALID_RESET_TOKEN", passwordResetInvalidMessage)
		return
	}
	previous := user
	user.PasswordHash = string(hash)
	user.MustChangePassword = false
	user.Version++
	user.UpdatedAt = s.now()
	s.state.Users[user.ID] = user
	if err := s.persistLocked(); err != nil {
		s.state.Users[user.ID] = previous
		writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "无法保存新密码")
		return
	}
	delete(s.resetTokens, key)
	s.dropPasswordResetsLocked(user.ID)
	// Whoever knew the old password is signed out everywhere: browser sessions and app tokens.
	s.revokeUserSessionsLocked(user.ID)
	writeOK(w, map[string]string{"username": user.Username})
}
