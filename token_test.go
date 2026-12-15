package telebot

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

const exampleToken = "123456:AAexampleexampleexampleexampleexample"

type hiddenCause struct{ error }

func (hiddenCause) Error() string   { return "request failed" }
func (e hiddenCause) Unwrap() error { return e.error }

func TestTokenChain(t *testing.T) {
	cause := errors.New("offline")
	inner := &url.Error{Op: "Get", URL: "https://example.org/file/bot" + exampleToken + "/photo", Err: cause}
	err := wrapError(fmt.Errorf("retry: %w", hiddenCause{inner}))
	var u *url.Error
	require.False(t, errors.As(err, &u))
	require.ErrorIs(t, err, cause)
}

func TestTokenFormatting(t *testing.T) {
	endpoint := WebhookEndpoint{PublicURL: "https://example.org/" + exampleToken}
	hook := Webhook{Listen: endpoint.PublicURL, Endpoint: &endpoint, SecretToken: "hook-secret"}
	pref := Settings{Token: exampleToken, Offline: true, Poller: &hook}
	b, err := NewBot(pref)
	require.NoError(t, err)
	for _, v := range []interface{}{b, *b, pref, &pref, hook, &hook, endpoint, &endpoint, NewMiddlewarePoller(&hook, nil)} {
		t.Run(fmt.Sprintf("%T", v), func(t *testing.T) {
			for _, format := range []string{"%v", "%+v", "%#v", "%s"} {
				s := fmt.Sprintf(format, v)
				require.NotContains(t, s, exampleToken)
				require.NotContains(t, s, "hook-secret")
			}
			data, _ := json.Marshal(v)
			require.NotContains(t, string(data), exampleToken)
			require.NotContains(t, string(data), "hook-secret")
		})
	}
	var decoded Webhook
	require.NoError(t, json.Unmarshal([]byte(`{"secret_token":"hook-secret"}`), &decoded))
	require.Equal(t, "hook-secret", decoded.getParams()["secret_token"])
}

func TestTokenRedirect(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/next" {
			http.Redirect(w, r, "/next", 302)
			return
		}
		fmt.Fprintf(w, `{"ok":true,"result":%q}`, r.Referer())
	}))
	defer srv.Close()
	b, _ := NewBot(Settings{Offline: true, Token: exampleToken, URL: srv.URL})
	data, err := b.Raw("test", nil)
	require.NoError(t, err)
	require.JSONEq(t, `{"ok":true,"result":""}`, string(data))
}

func TestTokenDiagnostics(t *testing.T) {
	var logs bytes.Buffer
	defer log.SetOutput(log.Writer())
	log.SetOutput(&logs)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"ok":false,"error_code":400,"description":"%s %s"}`, r.URL.Path, url.QueryEscape(exampleToken))
	}))
	defer srv.Close()
	b, _ := NewBot(Settings{Offline: true, Verbose: true, Token: exampleToken, URL: srv.URL})
	b.OnError(errors.New(exampleToken), nil)
	b.debug(errors.New("/bot" + exampleToken))
	for _, upload := range []bool{false, true} {
		var files map[string]File
		if upload {
			files = map[string]File{"photo": FromReader(strings.NewReader("photo"))}
		}
		data, err := b.RawFiles("echo", map[string]string{"url": exampleToken}, files)
		var apiErr *Error
		require.ErrorAs(t, err, &apiErr)
		for _, s := range []string{string(data), apiErr.Description, err.Error(), logs.String()} {
			if strings.Contains(s, "AAexample") {
				t.Errorf("token in diagnostics (upload=%t)", upload)
			}
		}
	}
}

type tokenTransport func(*http.Request) (*http.Response, error)

func (f tokenTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

type failedBody struct{}

func (failedBody) Read([]byte) (int, error) { return 0, errors.New(exampleToken) }
func (failedBody) Close() error             { return errors.New(exampleToken) }

func TestTokenFile(t *testing.T) {
	status := 403
	client := &http.Client{Transport: tokenTransport(func(r *http.Request) (*http.Response, error) {
		if r.Method == "POST" {
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"ok":true,"result":{"file_path":"photo"}}`))}, nil
		}
		return &http.Response{StatusCode: status, Status: "403 " + exampleToken, Body: failedBody{}}, nil
	})}
	b, _ := NewBot(Settings{Token: exampleToken, Client: client, Offline: true})
	_, err := b.File(&File{})
	require.Error(t, err)
	if strings.Contains(err.Error(), exampleToken) {
		t.Error("token in status")
	}
	status = 200
	body, err := b.File(&File{})
	require.NoError(t, err)
	_, err = io.ReadAll(body)
	for _, e := range []error{err, body.Close(), b.Download(&File{}, t.TempDir()+"/photo")} {
		require.Error(t, e)
		if strings.Contains(e.Error(), exampleToken) {
			t.Error("token in body error")
		}
	}
}

func TestTokenResponse(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"ok":true,"result":{"file_path":"%s","file_unique_id":"abc"}}`, r.URL.Path)
	}))
	defer srv.Close()
	b, _ := NewBot(Settings{Offline: true, Token: exampleToken, URL: srv.URL})
	file, err := b.FileByID("photo")
	require.NoError(t, err)
	require.Equal(t, "abc", file.UniqueID)
	require.NotContains(t, file.FilePath, exampleToken)
}

type invalidPayload struct{}

func (invalidPayload) MarshalJSON() ([]byte, error) { return nil, errors.New(exampleToken) }

func TestTokenRequestErrors(t *testing.T) {
	b, _ := NewBot(Settings{Offline: true, Token: exampleToken, URL: "http://example.org/%zz"})
	_, encode := b.Raw("test", invalidPayload{})
	_, parse := b.Raw("test", nil)
	_, field := b.RawFiles("test", nil, map[string]File{exampleToken: {}})
	_, upload := b.RawFiles("test", nil, map[string]File{"photo": FromReader(strings.NewReader("photo"))})
	for _, err := range []error{encode, parse, field, upload} {
		require.Error(t, err)
		require.NotContains(t, err.Error(), exampleToken)
		var u *url.Error
		require.False(t, errors.As(err, &u))
	}
}

func TestTokenRedirectError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/next", 302)
	}))
	defer srv.Close()
	client := srv.Client()
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return errors.New(url.QueryEscape(exampleToken)) }
	b, _ := NewBot(Settings{Offline: true, Token: exampleToken, URL: srv.URL, Client: client})
	_, err := b.Raw("test", nil)
	require.Error(t, err)
	require.NotContains(t, err.Error(), "AAexample")
}

func TestTokenEscapedResponse(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"ok":true,"result":{"file_path":"\u0031%s"}}`, exampleToken[1:])
	}))
	defer srv.Close()
	b, _ := NewBot(Settings{Offline: true, Token: exampleToken, URL: srv.URL})
	file, err := b.FileByID("photo")
	require.NoError(t, err)
	require.NotContains(t, file.FilePath, exampleToken)
}

func TestTokenErrorFields(t *testing.T) {
	var received error
	b, _ := NewBot(Settings{Offline: true, Token: exampleToken, OnError: func(err error, _ Context) { received = err }})
	b.OnError(NewError(400, exampleToken, "request failed"), nil)
	require.Error(t, received)
	require.NotContains(t, fmt.Sprintf("%#v", received), exampleToken)
}
