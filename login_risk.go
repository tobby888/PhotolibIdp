package main

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"sync"
	"time"
)

const (
	deviceCookieName = "__Host-photolib-idp-device"
	deviceLifetime   = 30 * 24 * time.Hour
	failureWindow    = 15 * time.Minute
	maxRiskKeys      = 32768
	maxKnownDevices  = 16384
	normalCost       = 5000
	highCost         = 2 * normalCost
	failureStep      = 3
	browserStep      = 6
	maxPenalty       = 2
	maxFailures      = maxPenalty * max(failureStep, browserStep)
)

// Only decoded from an HPKE envelope, never headers or query parameters.
type fingerprints struct {
	Browser string `json:"browser"`
	Device  string `json:"device"`
}

// All identifiers are keyed digests local to this process. Client-provided
// fingerprints are risk hints only. They cannot establish trust on their own.
type riskSignals struct {
	ip, browser, device, cookie string
}

type knownDevice struct {
	userID              int64
	ip, browser, device string
	successes           int
	skipNext            bool
	expires             time.Time
}

func (d knownDevice) matches(c riskSignals, now time.Time) bool {
	return now.Before(d.expires) && d.browser == c.browser && d.device == c.device
}

type loginRisk struct {
	mu        sync.Mutex
	secret    []byte
	failures  map[string][]time.Time
	devices   map[string]knownDevice
	nextPrune time.Time
	policyIP  *keyRateLimiter
}

func newLoginRisk() *loginRisk {
	return &loginRisk{
		secret:   []byte(randomToken()),
		failures: make(map[string][]time.Time),
		devices:  make(map[string]knownDevice),
		policyIP: newKeyRateLimiter(time.Second, 60),
	}
}

func (p *loginRisk) digest(kind, value string) string {
	return keyedDigest(p.secret, kind, value)
}

func keyedDigest(key []byte, kind, value string) string {
	if value == "" {
		return ""
	}
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(kind + "\n" + value))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func (p *loginRisk) signals(r *http.Request, fp fingerprints) riskSignals {
	signals := riskSignals{ip: p.digest("ip", clientAddress(r))}
	if validToken(fp.Browser) {
		signals.browser = p.digest("browser", fp.Browser+"\n"+r.UserAgent())
	}
	if validToken(fp.Device) {
		signals.device = p.digest("device", fp.Device)
	}
	if c, err := r.Cookie(deviceCookieName); err == nil && validToken(c.Value) {
		signals.cookie = p.digest("cookie", c.Value)
	}
	return signals
}

func (p *loginRisk) pruneLocked(now time.Time) {
	if now.Before(p.nextPrune) {
		return
	}
	cutoff := now.Add(-failureWindow)
	for k, times := range p.failures {
		if !times[len(times)-1].After(cutoff) {
			delete(p.failures, k)
		}
	}
	for k, d := range p.devices {
		if !now.Before(d.expires) {
			delete(p.devices, k)
		}
	}
	p.nextPrune = now.Add(time.Minute)
}

func (p *loginRisk) failed(c riskSignals, now time.Time, weight int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.pruneLocked(now)
	delete(p.devices, c.cookie)
	for _, key := range []string{c.ip, c.browser, c.device} {
		times := p.failures[key]
		if key == "" || (len(times) == 0 && len(p.failures) >= maxRiskKeys) {
			continue
		}
		for range weight {
			times = append(times, now)
		}
		p.failures[key] = times[max(0, len(times)-maxFailures):]
	}
}

type verificationPolicy struct {
	cost int
	skip bool
}

func (p *loginRisk) policyLocked(c riskSignals, now time.Time, login bool) verificationPolicy {
	p.pruneLocked(now)
	cutoff := now.Add(-failureWindow)
	count := func(key string) int {
		n := 0
		for _, at := range p.failures[key] {
			if at.After(cutoff) {
				n++
			}
		}
		return n
	}
	ip, browser, device := count(c.ip), count(c.browser), count(c.device)
	// Shared browser profiles have a higher threshold. Taking the largest
	// penalty avoids counting a single attempt three times.
	level := min(maxPenalty, max(ip/failureStep, browser/browserStep, device/failureStep))
	if len(p.failures) >= maxRiskKeys {
		level = maxPenalty
	}
	base := highCost
	skip := false
	d, ok := p.devices[c.cookie]
	if login && ok && d.matches(c, now) {
		base = normalCost
		skip = d.skipNext && d.ip == c.ip && ip == 0 && device == 0 && level == 0
	}
	return verificationPolicy{cost: base + level*normalCost, skip: skip}
}

func (p *loginRisk) policy(c riskSignals, now time.Time, login bool) verificationPolicy {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.policyLocked(c, now, login)
}

// The policy response is only a UI hint. Recheck under the lock and consume
// the exemption before password comparison, even for concurrent submissions.
func (p *loginRisk) takeExemption(c riskSignals, now time.Time) int64 {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.policyLocked(c, now, true).skip {
		return 0
	}
	d := p.devices[c.cookie]
	d.skipNext = false
	p.devices[c.cookie] = d
	return d.userID
}

func skipNextLogin(successes int, draw byte) bool {
	if successes >= 5 {
		return draw%4 < 3
	}
	return successes >= 3 && draw%4 < 2
}

func (p *loginRisk) remember(w http.ResponseWriter, c riskSignals, now time.Time, user userAccount) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.pruneLocked(now)
	previous, ok := p.devices[c.cookie]
	delete(p.devices, c.cookie)
	if user.MustChangePassword || c.browser == "" || c.device == "" || len(p.devices) >= maxKnownDevices {
		return
	}
	successes := 1
	if ok && previous.userID == user.ID && previous.matches(c, now) {
		successes += previous.successes
	}
	// Draw once per successful login. Refreshing the page cannot reroll it.
	token := randomToken()
	var draw [1]byte
	_, _ = rand.Read(draw[:])
	p.devices[p.digest("cookie", token)] = knownDevice{
		userID: user.ID, ip: c.ip, browser: c.browser, device: c.device,
		successes: successes, skipNext: skipNextLogin(successes, draw[0]),
		expires: now.Add(deviceLifetime),
	}
	setCookie(w, deviceCookieName, token, int(deviceLifetime.Seconds()))
}

func (p *loginRisk) forgetUser(userID int64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for key, d := range p.devices {
		if d.userID == userID {
			delete(p.devices, key)
		}
	}
}

func (s *idpStore) handleLoginPolicy(w http.ResponseWriter, r *http.Request) {
	if !s.risk.policyIP.allow(clientAddress(r)) {
		writeError(w, http.StatusTooManyRequests, "RATE_LIMITED", "请求过于频繁，请稍后再试")
		return
	}
	var req struct {
		Fingerprints fingerprints `json:"fingerprints"`
	}
	if !s.readPasswordRequest(w, r, &req) {
		return
	}
	policy := s.risk.policy(s.risk.signals(r, req.Fingerprints), s.now(), true)
	writeOK(w, map[string]bool{"required": !policy.skip})
}
