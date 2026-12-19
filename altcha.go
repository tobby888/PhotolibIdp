package main

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"time"

	altcha "github.com/altcha-org/altcha-lib-go/v2"
)

const altchaChallengeTTL = 2 * time.Minute

type altchaTicket struct {
	secret  string
	signals riskSignals
}

type verificationFields struct {
	Altcha       string       `json:"altcha"`
	Fingerprints fingerprints `json:"fingerprints"`
}

func (s *idpStore) handleAltchaChallenge(w http.ResponseWriter, r *http.Request) {
	pool := s.passwords.altcha
	if !pool.allowIssue(w, r) {
		return
	}
	var req struct {
		Purpose      string       `json:"purpose"`
		Fingerprints fingerprints `json:"fingerprints"`
	}
	if !s.readPasswordRequest(w, r, &req) {
		return
	}
	switch req.Purpose {
	case "login", "initial", "reset-request", "reset", "admin-reset":
	default:
		writeError(w, http.StatusBadRequest, "VALIDATION_ERROR", "无效的验证用途")
		return
	}
	now := s.now()
	expires := now.Add(altchaChallengeTTL)
	// Each nonce gets its own signing key, kept only until the first attempt.
	ticket := altchaTicket{secret: randomToken(), signals: s.risk.signals(r, req.Fingerprints)}
	challenge, err := altcha.CreateChallenge(altcha.CreateChallengeOptions{
		Algorithm:           "PBKDF2/SHA-256",
		Cost:                s.risk.policy(ticket.signals, now, req.Purpose == "login").cost,
		Data:                map[string]any{"purpose": req.Purpose},
		ExpiresAt:           &expires,
		HMACSignatureSecret: ticket.secret,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "无法生成安全验证，请稍后重试")
		return
	}
	if pool.issue(w, r, challenge.Parameters.Nonce, ticket, now, expires) {
		// The widget expects the ALTCHA challenge at the top level.
		writeJSON(w, http.StatusOK, challenge)
	}
}

func invalidAltcha(w http.ResponseWriter) {
	writeError(w, http.StatusBadRequest, "INVALID_ALTCHA", "安全验证无效或已过期，请重新验证")
}

func (s *idpStore) requireAltcha(w http.ResponseWriter, r *http.Request, purpose string, fields verificationFields) bool {
	if !s.verifyAltcha(r, purpose, fields) {
		invalidAltcha(w)
		return false
	}
	return true
}

func (s *idpStore) verifyAltcha(r *http.Request, purpose string, fields verificationFields) bool {
	raw, err := base64.StdEncoding.DecodeString(fields.Altcha)
	var payload altcha.Payload
	if err != nil || json.Unmarshal(raw, &payload) != nil {
		return false
	}
	params := payload.Challenge.Parameters
	now := s.now()
	ticket, ok := s.passwords.altcha.take(r, params.Nonce, now)
	if !ok || params.Data["purpose"] != purpose || ticket.signals != s.risk.signals(r, fields.Fingerprints) {
		return false
	}
	// Re-evaluate the signed cost in case failures accumulated after issuance.
	if params.Cost < s.risk.policy(ticket.signals, now, purpose == "login").cost {
		return false
	}
	result, err := altcha.VerifySolution(altcha.VerifySolutionOptions{
		Challenge:           payload.Challenge,
		Solution:            payload.Solution,
		HMACSignatureSecret: ticket.secret,
		DeriveKey:           altcha.DeriveKeyPBKDF2(),
	})
	return err == nil && result.Verified
}
