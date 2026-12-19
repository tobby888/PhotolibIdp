package main

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"time"

	altcha "github.com/altcha-org/altcha-lib-go/v2"
)

const altchaChallengeTTL = 2 * time.Minute

func (s *idpStore) handleAltchaChallenge(w http.ResponseWriter, r *http.Request) {
	pool := s.passwords.altcha
	if !pool.allowIssue(w, r) {
		return
	}
	now := s.now()
	expires := now.Add(altchaChallengeTTL)
	// Each nonce gets its own signing key, kept only until the first attempt.
	key := randomToken()
	challenge, err := altcha.CreateChallenge(altcha.CreateChallengeOptions{
		Algorithm:           "PBKDF2/SHA-256",
		Cost:                5000,
		ExpiresAt:           &expires,
		HMACSignatureSecret: key,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "无法生成登录验证，请稍后重试")
		return
	}
	if pool.issue(w, r, challenge.Parameters.Nonce, key, now, expires) {
		// The widget expects the ALTCHA challenge at the top level.
		writeJSON(w, http.StatusOK, challenge)
	}
}

func (s *idpStore) verifyLoginAltcha(r *http.Request, encoded string) bool {
	raw, err := base64.StdEncoding.DecodeString(encoded)
	var payload altcha.Payload
	if err != nil || json.Unmarshal(raw, &payload) != nil {
		return false
	}
	key, ok := s.passwords.altcha.take(r, payload.Challenge.Parameters.Nonce, s.now())
	if !ok {
		return false
	}
	result, err := altcha.VerifySolution(altcha.VerifySolutionOptions{
		Challenge:           payload.Challenge,
		Solution:            payload.Solution,
		HMACSignatureSecret: key,
		DeriveKey:           altcha.DeriveKeyPBKDF2(),
	})
	return err == nil && result.Verified
}
