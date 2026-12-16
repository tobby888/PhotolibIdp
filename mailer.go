package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"
)

// Template codes PhotolibIdp sends through PhotolibMail. The PhotolibMail API token issued
// to PhotolibIdp should be restricted to "idp.*".
const (
	mailTemplateRegisterVerification = "idp.register.verification"
	mailTemplatePasswordReset        = "idp.password.reset"
)

var errMailNotConfigured = errors.New("mail service not configured")

type outgoingMail struct {
	To           string
	ToName       string
	TemplateCode string
	Variables    map[string]string
}

// mailSender delivers one templated e-mail. The production implementation calls PhotolibMail;
// tests substitute a recorder.
type mailSender interface {
	Send(ctx context.Context, msg outgoingMail) error
}

type photolibMailClient struct {
	baseURL string
	token   string
	client  *http.Client
}

func newPhotolibMailClient(baseURL, token string) *photolibMailClient {
	return &photolibMailClient{
		baseURL: baseURL,
		token:   token,
		client:  &http.Client{Timeout: 20 * time.Second},
	}
}

func (c *photolibMailClient) Send(ctx context.Context, msg outgoingMail) error {
	// Synchronous delivery with storeContent=false: PhotolibMail renders and sends the mail but
	// keeps only the subject and status in its log, so verification codes and reset links are
	// never readable by PhotolibMail administrators after the fact.
	payload, err := json.Marshal(map[string]any{
		"mode":         "sync",
		"to":           msg.To,
		"toName":       msg.ToName,
		"templateCode": msg.TemplateCode,
		"variables":    msg.Variables,
		"storeContent": false,
		"priority":     9,
	})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/api/v1/send", bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.token)
	resp, err := c.client.Do(req)
	if err != nil {
		return fmt.Errorf("call PhotolibMail: %w", err)
	}
	defer resp.Body.Close()
	var body struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	}
	_ = json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&body)
	if resp.StatusCode != http.StatusOK || body.Code != "OK" {
		return fmt.Errorf("PhotolibMail rejected %s: HTTP %d %s %s", msg.TemplateCode, resp.StatusCode, body.Code, body.Message)
	}
	return nil
}

func (s *idpStore) sendMail(ctx context.Context, msg outgoingMail) error {
	if s.mailer == nil {
		return errMailNotConfigured
	}
	return s.mailer.Send(ctx, msg)
}
