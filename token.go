package telebot

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"

	"gopkg.in/telebot.v4/internal/redact"
)

// Format values as well as pointers, including Go syntax and invalid verbs.
// Avoid walking live bot state, user callbacks or the webhook's bot pointer.
func (Bot) Format(s fmt.State, verb rune) { io.WriteString(s, "telebot.Bot{Token:<redacted>}") }
func (Settings) Format(s fmt.State, verb rune) {
	io.WriteString(s, "telebot.Settings{Token:<redacted>}")
}
func (Webhook) Format(s fmt.State, verb rune) {
	io.WriteString(s, "telebot.Webhook{SecretToken:<redacted>}")
}
func (WebhookEndpoint) Format(s fmt.State, verb rune) {
	io.WriteString(s, "telebot.WebhookEndpoint{PublicURL:<redacted>}")
}

// MarshalJSON omits the webhook secret. SetWebhook sends it via getParams.
func (h Webhook) MarshalJSON() ([]byte, error) {
	type public Webhook
	h.SecretToken = ""
	h.Listen = redact.Text(h.Listen, "")
	h.ErrorMessage = redact.Text(h.ErrorMessage, "")
	return json.Marshal(public(h))
}

func (e WebhookEndpoint) MarshalJSON() ([]byte, error) {
	type public WebhookEndpoint
	e.PublicURL = redact.Text(e.PublicURL, "")
	return json.Marshal(public(e))
}

// net/http uses the previous request URL as Referer on redirects. Install
// the policy on a copy so a shared client keeps its original behaviour.
func (b *Bot) httpClient() *http.Client {
	client := *b.client
	check := client.CheckRedirect
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		req.Header.Del("Referer")
		if check != nil {
			return check(req, via)
		}
		if len(via) >= 10 {
			return errors.New("stopped after 10 redirects")
		}
		return nil
	}
	return &client
}

type fileBody struct {
	body io.ReadCloser
	bot  *Bot
}

func (r *fileBody) Read(p []byte) (int, error) {
	n, err := r.body.Read(p)
	if err == nil || err == io.EOF {
		return n, err
	}
	return n, redact.Error(err, r.bot.Token)
}
func (r *fileBody) Close() error { return redact.Error(r.body.Close(), r.bot.Token) }
