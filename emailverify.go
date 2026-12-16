package main

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"fmt"
	"math/big"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Registration e-mail verification.
//
// An applicant first asks for a six-digit code (which requires a usable registration code, so
// the endpoint cannot be used to mail arbitrary addresses), then exchanges the code for a
// short-lived e-mail ticket. The registration submit endpoint only accepts an application whose
// e-mail matches an unexpired ticket. Codes and tickets live in memory only, like sessions.
const (
	emailCodeDigits         = 6
	emailCodeTTL            = 10 * time.Minute
	emailCodeResendInterval = 60 * time.Second
	emailCodeMaxAttempts    = 5
	emailCodeSendWindow     = time.Hour
	emailCodeMaxSendsWindow = 5
	emailTicketTTL          = 30 * time.Minute
)

type emailVerification struct {
	// CodeHash is empty once the code was used up (verified, or too many wrong guesses);
	// the entry is kept so the resend interval and hourly cap still apply.
	CodeHash  string
	ExpiresAt time.Time
	Attempts  int
	SentAt    []time.Time // sends within emailCodeSendWindow, oldest first
}

type emailTicket struct {
	Email     string
	ExpiresAt time.Time
}

func randomEmailCode() (string, error) {
	limit := big.NewInt(1)
	for range emailCodeDigits {
		limit.Mul(limit, big.NewInt(10))
	}
	n, err := rand.Int(rand.Reader, limit)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%0*d", emailCodeDigits, n.Int64()), nil
}

func emailCodeHash(email, code string) string {
	return sha256Hex("photolib-idp/email-code\x00" + email + "\x00" + code)
}

func normalizeEmailCode(value string) string {
	var b strings.Builder
	for _, r := range value {
		if r >= 0xFF10 && r <= 0xFF19 { // full-width digits
			r -= 0xFEE0
		}
		if r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func (s *idpStore) pruneEmailVerificationLocked(now time.Time) {
	for email, v := range s.emailCodes {
		last := time.Time{}
		if n := len(v.SentAt); n > 0 {
			last = v.SentAt[n-1]
		}
		if !now.Before(v.ExpiresAt) && now.Sub(last) > emailCodeSendWindow {
			delete(s.emailCodes, email)
		}
	}
	for key, t := range s.emailTickets {
		if !now.Before(t.ExpiresAt) {
			delete(s.emailTickets, key)
		}
	}
}

// verifiedEmailTicketLocked checks the ticket presented with a registration and returns its map
// key so the caller can spend it once the application is saved.
func (s *idpStore) verifiedEmailTicketLocked(token, email string, now time.Time) (string, *httpError) {
	token = strings.TrimSpace(token)
	if token == "" || !validToken(token) {
		return "", &httpError{status: http.StatusBadRequest, code: "EMAIL_NOT_VERIFIED", message: "请先完成邮箱验证"}
	}
	key := sha256Hex(token)
	ticket, ok := s.emailTickets[key]
	if !ok || !now.Before(ticket.ExpiresAt) {
		delete(s.emailTickets, key)
		return "", &httpError{status: http.StatusBadRequest, code: "EMAIL_NOT_VERIFIED", message: "邮箱验证已失效，请重新获取验证码"}
	}
	if ticket.Email != email {
		return "", &httpError{status: http.StatusBadRequest, code: "EMAIL_NOT_VERIFIED", message: "邮箱与已验证的邮箱不一致，请重新验证"}
	}
	return key, nil
}

func (s *idpStore) handleSendRegistrationEmailCode(limiter *registrationRateLimiter) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !limiter.allow(clientAddress(r)) {
			writeError(w, http.StatusTooManyRequests, "RATE_LIMITED", "操作过于频繁，请稍后再试")
			return
		}
		var req struct {
			Code  string `json:"code"`
			Email string `json:"email"`
		}
		if err := readJSON(w, r, &req); err != nil {
			writeError(w, http.StatusBadRequest, "VALIDATION_ERROR", "请求内容无法解析")
			return
		}
		email := cleanEmail(req.Email)
		if email == "" || !emailPattern.MatchString(email) || len(email) > 255 {
			writeError(w, http.StatusBadRequest, "VALIDATION_ERROR", "请输入有效的邮箱地址")
			return
		}
		if s.mailer == nil {
			writeError(w, http.StatusServiceUnavailable, "MAIL_NOT_CONFIGURED", "认证中心尚未接入邮件服务，暂时无法发送验证码，请联系管理员")
			return
		}
		code, err := randomEmailCode()
		if err != nil {
			writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "无法生成验证码")
			return
		}

		s.mu.Lock()
		now := s.now()
		s.pruneEmailVerificationLocked(now)
		if _, codeErr := s.activeRegistrationCodeLocked(normalizeRegistrationCode(req.Code), now); codeErr != nil {
			s.mu.Unlock()
			writeError(w, codeErr.status, codeErr.code, codeErr.message)
			return
		}
		if s.emailTakenLocked(email, 0) {
			s.mu.Unlock()
			writeError(w, http.StatusConflict, "DUPLICATE_RESOURCE", "该邮箱已被使用，请换一个")
			return
		}
		previous, hadPrevious := s.emailCodes[email]
		sent := make([]time.Time, 0, len(previous.SentAt)+1)
		for _, at := range previous.SentAt {
			if now.Sub(at) < emailCodeSendWindow {
				sent = append(sent, at)
			}
		}
		if n := len(sent); n > 0 {
			if wait := emailCodeResendInterval - now.Sub(sent[n-1]); wait > 0 {
				s.mu.Unlock()
				writeError(w, http.StatusTooManyRequests, "RATE_LIMITED",
					"验证码发送过于频繁，请 "+strconv.Itoa(int((wait+time.Second-1)/time.Second))+" 秒后再试")
				return
			}
		}
		if len(sent) >= emailCodeMaxSendsWindow {
			s.mu.Unlock()
			writeError(w, http.StatusTooManyRequests, "RATE_LIMITED", "该邮箱获取验证码次数过多，请一小时后再试")
			return
		}
		entry := emailVerification{
			CodeHash:  emailCodeHash(email, code),
			ExpiresAt: now.Add(emailCodeTTL),
			SentAt:    append(sent, now),
		}
		s.emailCodes[email] = entry
		s.mu.Unlock()

		ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
		defer cancel()
		sendErr := s.sendMail(ctx, outgoingMail{
			To:           email,
			TemplateCode: mailTemplateRegisterVerification,
			Variables: map[string]string{
				"code":           code,
				"expiresMinutes": strconv.Itoa(int(emailCodeTTL / time.Minute)),
				"recipientEmail": email,
				"idpUrl":         s.origin,
			},
		})
		if sendErr != nil {
			s.logger.Error("发送注册邮箱验证码失败", "error", sendErr)
			// Nothing reached the applicant, so restore the previous state rather than
			// charging this attempt against the resend interval.
			s.mu.Lock()
			if current, ok := s.emailCodes[email]; ok && current.CodeHash == entry.CodeHash {
				if hadPrevious {
					s.emailCodes[email] = previous
				} else {
					delete(s.emailCodes, email)
				}
			}
			s.mu.Unlock()
			writeError(w, http.StatusBadGateway, "MAIL_DELIVERY_FAILED", "验证码邮件发送失败，请确认邮箱地址无误后稍后重试")
			return
		}
		writeOK(w, map[string]any{
			"email":       email,
			"expiresIn":   int(emailCodeTTL / time.Second),
			"resendAfter": int(emailCodeResendInterval / time.Second),
		})
	}
}

func (s *idpStore) handleVerifyRegistrationEmailCode(limiter *registrationRateLimiter) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !limiter.allow(clientAddress(r)) {
			writeError(w, http.StatusTooManyRequests, "RATE_LIMITED", "操作过于频繁，请稍后再试")
			return
		}
		var req struct {
			Email string `json:"email"`
			Code  string `json:"code"`
		}
		if err := readJSON(w, r, &req); err != nil {
			writeError(w, http.StatusBadRequest, "VALIDATION_ERROR", "请求内容无法解析")
			return
		}
		email := cleanEmail(req.Email)
		code := normalizeEmailCode(req.Code)
		if email == "" || len(code) != emailCodeDigits {
			writeError(w, http.StatusBadRequest, "VALIDATION_ERROR", "请输入邮箱收到的 6 位验证码")
			return
		}

		s.mu.Lock()
		defer s.mu.Unlock()
		now := s.now()
		entry, ok := s.emailCodes[email]
		if !ok || entry.CodeHash == "" || !now.Before(entry.ExpiresAt) {
			writeError(w, http.StatusBadRequest, "VALIDATION_ERROR", "验证码已失效，请重新获取")
			return
		}
		if subtle.ConstantTimeCompare([]byte(entry.CodeHash), []byte(emailCodeHash(email, code))) != 1 {
			entry.Attempts++
			if entry.Attempts >= emailCodeMaxAttempts {
				entry.CodeHash = ""
				s.emailCodes[email] = entry
				writeError(w, http.StatusBadRequest, "VALIDATION_ERROR", "验证码错误次数过多，请重新获取")
				return
			}
			s.emailCodes[email] = entry
			writeError(w, http.StatusBadRequest, "VALIDATION_ERROR",
				"验证码错误，还可再试 "+strconv.Itoa(emailCodeMaxAttempts-entry.Attempts)+" 次")
			return
		}
		entry.CodeHash = ""
		s.emailCodes[email] = entry
		ticket := randomToken()
		s.emailTickets[sha256Hex(ticket)] = emailTicket{Email: email, ExpiresAt: now.Add(emailTicketTTL)}
		writeOK(w, map[string]any{
			"email":      email,
			"emailToken": ticket,
			"expiresIn":  int(emailTicketTTL / time.Second),
		})
	}
}
