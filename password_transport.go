package main

import (
	"crypto/ecdh"
	"crypto/hpke"
	"encoding/json"
	"io"
	"net/http"
	"sync"
	"time"
)

const (
	passwordCookieName    = "__Host-photolib-idp-challenge"
	passwordChallengeTTL  = time.Minute
	maxPasswordChallenges = 4096
)

type passwordChallenge struct {
	key     hpke.PrivateKey
	binding string
	expires time.Time
}

// Challenges and rate budgets are process-local, like browser sessions.
type passwordProtection struct {
	mu                        sync.Mutex
	pending                   map[string]passwordChallenge
	nextPrune                 time.Time
	issueIP, loginIP, account *keyRateLimiter
}

func newPasswordProtection() *passwordProtection {
	return &passwordProtection{
		pending: make(map[string]passwordChallenge),
		issueIP: newKeyRateLimiter(time.Second, 60),
		loginIP: newKeyRateLimiter(2*time.Second, 30),
		account: newKeyRateLimiter(15*time.Second, 8),
	}
}

func passwordBinding(r *http.Request, browser string) string {
	var session string
	if c, err := r.Cookie(sessionCookieName); err == nil {
		session = c.Value
	}
	return sha256Hex(browser + "\n" + session)
}

func (p *passwordProtection) add(id string, challenge passwordChallenge, now time.Time) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !now.Before(p.nextPrune) {
		for k, c := range p.pending {
			if !now.Before(c.expires) {
				delete(p.pending, k)
			}
		}
		p.nextPrune = now.Add(time.Second)
	}
	if len(p.pending) >= maxPasswordChallenges {
		return false
	}
	p.pending[id] = challenge
	return true
}

func (s *idpStore) handlePasswordChallenge(w http.ResponseWriter, r *http.Request) {
	if !s.passwords.issueIP.allow(clientAddress(r)) {
		writeError(w, http.StatusTooManyRequests, "RATE_LIMITED", "请求过于频繁，请稍后再试")
		return
	}
	key, err := hpke.DHKEM(ecdh.P384()).GenerateKey()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "无法建立加密连接，请稍后重试")
		return
	}
	var browser string
	if c, err := r.Cookie(passwordCookieName); err == nil && validToken(c.Value) {
		browser = c.Value
	} else {
		browser = randomToken()
	}
	id, now := randomToken(), s.now()
	if !s.passwords.add(id, passwordChallenge{
		key: key, binding: passwordBinding(r, browser), expires: now.Add(passwordChallengeTTL),
	}, now) {
		writeError(w, http.StatusTooManyRequests, "RATE_LIMITED", "请求过多，请稍后再试")
		return
	}
	setCookie(w, passwordCookieName, browser, 600)
	writeOK(w, map[string]any{"id": id, "publicKey": key.PublicKey().Bytes()})
}

// Consume before decryption, including for invalid ciphertext. A concurrent
// duplicate cannot reach the password verifier or create a second session.
func (p *passwordProtection) take(id, binding string, now time.Time) hpke.PrivateKey {
	p.mu.Lock()
	defer p.mu.Unlock()
	c, ok := p.pending[id]
	if !ok || c.binding != binding {
		return nil
	}
	delete(p.pending, id)
	if !now.Before(c.expires) {
		return nil
	}
	return c.key
}

type passwordEnvelope struct {
	ChallengeID string `json:"challengeId"`
	Ciphertext  []byte `json:"ciphertext"`
}

func (s *idpStore) readPasswordRequest(w http.ResponseWriter, r *http.Request, dst any) bool {
	if s.openPasswordRequest(w, r, dst) {
		return true
	}
	writeError(w, http.StatusBadRequest, "INVALID_PASSWORD_REQUEST", "加密请求无效或已过期，请刷新页面后重试")
	return false
}

func (s *idpStore) openPasswordRequest(w http.ResponseWriter, r *http.Request, dst any) bool {
	browser, err := r.Cookie(passwordCookieName)
	if err != nil || !validToken(browser.Value) {
		return false
	}
	body := http.MaxBytesReader(w, r.Body, 16<<10)
	defer body.Close()
	var envelope passwordEnvelope
	dec := json.NewDecoder(body)
	dec.DisallowUnknownFields()
	if dec.Decode(&envelope) != nil || dec.Decode(new(any)) != io.EOF || !validToken(envelope.ChallengeID) {
		return false
	}
	key := s.passwords.take(envelope.ChallengeID, passwordBinding(r, browser.Value), s.now())
	if key == nil {
		return false
	}
	// RFC 9180 single-shot HPKE. The context is reconstructed from trusted
	// request metadata, never taken from the unencrypted envelope.
	info := "PhotolibIdp/v1\n" + s.origin + "\n" + r.Method + " " + r.URL.Path + "\n" + envelope.ChallengeID
	plain, err := hpke.Open(key, hpke.HKDFSHA384(), hpke.AES256GCM(), []byte(info), envelope.Ciphertext)
	if err != nil {
		return false
	}
	defer clear(plain)
	return json.Unmarshal(plain, dst) == nil
}
