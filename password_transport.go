package main

import (
	"crypto/ecdh"
	"crypto/hpke"
	"encoding/json"
	"io"
	"net/http"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"
)

const (
	passwordCookieName    = "__Host-photolib-idp-challenge"
	passwordChallengeTTL  = time.Minute
	maxPasswordChallenges = 4096
)

type browserChallenge[T any] struct {
	key     T
	binding string
	expires time.Time
}

// Keep encryption and ALTCHA keys in separate, bounded pools. Both challenges
// are single-use and bound to the browser and its session at issuance.
type challengePool[T any] struct {
	mu        sync.Mutex
	pending   map[string]browserChallenge[T]
	nextPrune time.Time
	issueIP   *keyRateLimiter
}

func newChallengePool[T any]() *challengePool[T] {
	return &challengePool[T]{
		pending: make(map[string]browserChallenge[T]),
		issueIP: newKeyRateLimiter(time.Second, 60),
	}
}

type passwordProtection struct {
	encryption       *challengePool[hpke.PrivateKey]
	altcha           *challengePool[altchaTicket]
	loginIP, account *keyRateLimiter
}

func newPasswordProtection() *passwordProtection {
	return &passwordProtection{
		encryption: newChallengePool[hpke.PrivateKey](),
		altcha:     newChallengePool[altchaTicket](),
		loginIP:    newKeyRateLimiter(2*time.Second, 30),
		account:    newKeyRateLimiter(15*time.Second, 8),
	}
}

func passwordBinding(r *http.Request, browser string) string {
	var session string
	if c, err := r.Cookie(sessionCookieName); err == nil {
		session = c.Value
	}
	return sha256Hex(browser + "\n" + session)
}

func (p *challengePool[T]) add(id string, challenge browserChallenge[T], now time.Time) bool {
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

func (p *challengePool[T]) allowIssue(w http.ResponseWriter, r *http.Request) bool {
	if !p.issueIP.allow(clientAddress(r)) {
		writeError(w, http.StatusTooManyRequests, "RATE_LIMITED", "请求过于频繁，请稍后再试")
		return false
	}
	return true
}

func (p *challengePool[T]) issue(w http.ResponseWriter, r *http.Request, id string, key T, now, expires time.Time) bool {
	var browser string
	if c, err := r.Cookie(passwordCookieName); err == nil && validToken(c.Value) {
		browser = c.Value
	} else {
		browser = randomToken()
	}
	if !p.add(id, browserChallenge[T]{
		key: key, binding: passwordBinding(r, browser), expires: expires,
	}, now) {
		writeError(w, http.StatusTooManyRequests, "RATE_LIMITED", "请求过多，请稍后再试")
		return false
	}
	setCookie(w, passwordCookieName, browser, 600)
	return true
}

// Consume before verification or decryption, even on failure.
func (p *challengePool[T]) take(r *http.Request, id string, now time.Time) (T, bool) {
	var zero T
	browser, err := r.Cookie(passwordCookieName)
	if err != nil || !validToken(browser.Value) {
		return zero, false
	}
	binding := passwordBinding(r, browser.Value)
	p.mu.Lock()
	defer p.mu.Unlock()
	c, ok := p.pending[id]
	if !ok || c.binding != binding {
		return zero, false
	}
	delete(p.pending, id)
	if !now.Before(c.expires) {
		return zero, false
	}
	return c.key, true
}

func (s *idpStore) handlePasswordChallenge(w http.ResponseWriter, r *http.Request) {
	if !s.passwords.encryption.allowIssue(w, r) {
		return
	}
	key, err := hpke.DHKEM(ecdh.P384()).GenerateKey()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "无法建立加密连接，请稍后重试")
		return
	}
	id, now := randomToken(), s.now()
	if s.passwords.encryption.issue(w, r, id, key, now, now.Add(passwordChallengeTTL)) {
		writeOK(w, map[string]any{"id": id, "publicKey": key.PublicKey().Bytes()})
	}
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
	body := http.MaxBytesReader(w, r.Body, 16<<10)
	defer body.Close()
	var envelope passwordEnvelope
	dec := json.NewDecoder(body)
	dec.DisallowUnknownFields()
	if dec.Decode(&envelope) != nil || dec.Decode(new(any)) != io.EOF || !validToken(envelope.ChallengeID) {
		return false
	}
	key, ok := s.passwords.encryption.take(r, envelope.ChallengeID, s.now())
	if !ok {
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

// The admin's browser supplies a fresh reply key inside the authenticated
// request. Finish sealing the generated password before changing the account.
func (s *idpStore) prepareInitialPassword(w http.ResponseWriter, r *http.Request, replyKey []byte) (hash, sealed []byte, ok bool) {
	publicKey, err := hpke.DHKEM(ecdh.P384()).NewPublicKey(replyKey)
	if err != nil {
		writeError(w, http.StatusBadRequest, "INVALID_PASSWORD_REQUEST", "密码接收密钥无效，请刷新页面后重试")
		return nil, nil, false
	}
	password := generateInitialPassword()
	defer clear(password)
	info := "PhotolibIdp/initial-password/v1\n" + s.origin + "\n" + r.Method + " " + r.URL.Path
	sealed, err = hpke.Seal(publicKey, hpke.HKDFSHA384(), hpke.AES256GCM(), []byte(info), password)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "无法加密初始密码")
		return nil, nil, false
	}
	hash, err = bcrypt.GenerateFromPassword(password, bcrypt.DefaultCost)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "无法生成初始密码")
		return nil, nil, false
	}
	return hash, sealed, true
}
