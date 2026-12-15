package telebot

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"mime/multipart"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"gopkg.in/telebot.v4/internal/redact"
)

// Raw lets you call any method of Bot API manually.
// It also handles API errors, so you only need to unwrap
// result field from json data. Successful managed bot token calls return
// credentials. Keep their results private.
func (b *Bot) Raw(method string, payload interface{}) ([]byte, error) {
	url := b.URL + "/bot" + b.Token + "/" + method

	var buf bytes.Buffer
	if err := json.NewEncoder(&buf).Encode(payload); err != nil {
		return nil, redact.Error(err, b.Token)
	}

	// Cancel the request immediately without waiting for the timeout
	// when bot is about to stop.
	// This may become important if doing long polling with long timeout.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go func() {
		b.stopMu.RLock()
		stopCh := b.stopClient
		b.stopMu.RUnlock()

		select {
		case <-stopCh:
			cancel()
		case <-ctx.Done():
		}
	}()

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, &buf)
	if err != nil {
		return nil, b.wrapError(err)
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := b.httpClient().Do(req)
	if err != nil {
		return nil, b.wrapError(err)
	}
	resp.Close = true
	defer resp.Body.Close()

	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, b.wrapError(err)
	}

	if b.verbose {
		b.verboseLog(method, payload, data)
	}

	return b.response(method, data)
}

// RawFiles calls any Bot API method like Raw, uploading files with it. Each
// file is sent under its key: a file ID or URL as that parameter's value, a
// local file or reader as a multipart upload. To reference an upload from a
// JSON parameter, as InputMedia does, give it the key you name in
// "attach://<key>". The request is plain JSON when nothing is uploaded.
//
//	b.RawFiles("setChatPhoto", map[string]string{"chat_id": "-100123"},
//		map[string]tele.File{"photo": tele.FromDisk("logo.jpg")})
//
// Errors never contain the bot token.
func (b *Bot) RawFiles(method string, params map[string]string, files map[string]File) ([]byte, error) {
	if params == nil {
		params = make(map[string]string)
	}
	return b.sendFiles(method, files, params)
}

func (b *Bot) sendFiles(method string, files map[string]File, params map[string]string) ([]byte, error) {
	rawFiles := make(map[string]interface{})
	for name, f := range files {
		switch {
		case f.InCloud():
			params[name] = f.FileID
		case f.FileURL != "":
			params[name] = f.FileURL
		case f.OnDisk():
			rawFiles[name] = f.FileLocal
		case f.FileReader != nil:
			rawFiles[name] = f.FileReader
		default:
			return nil, fmt.Errorf("telebot: file for field %s doesn't exist", redact.Text(name, b.Token))
		}
	}

	if len(rawFiles) == 0 {
		return b.Raw(method, params)
	}

	pipeReader, pipeWriter := io.Pipe()
	writer := multipart.NewWriter(pipeWriter)

	go func() {
		defer pipeWriter.Close()

		for field, file := range rawFiles {
			if err := addFileToWriter(writer, files[field].fileName, field, file); err != nil {
				pipeWriter.CloseWithError(err)
				return
			}
		}
		for field, value := range params {
			if err := writer.WriteField(field, value); err != nil {
				pipeWriter.CloseWithError(err)
				return
			}
		}
		if err := writer.Close(); err != nil {
			pipeWriter.CloseWithError(err)
			return
		}
	}()

	url := b.URL + "/bot" + b.Token + "/" + method

	resp, err := b.httpClient().Post(url, writer.FormDataContentType(), pipeReader)
	if err != nil {
		err = b.wrapError(err)
		pipeReader.CloseWithError(err)
		return nil, err
	}
	resp.Close = true
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusInternalServerError {
		return nil, ErrInternal
	}

	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, b.wrapError(err)
	}

	return b.response(method, data)
}

func addFileToWriter(writer *multipart.Writer, filename, field string, file interface{}) error {
	var reader io.Reader
	if r, ok := file.(io.Reader); ok {
		reader = r
	} else if path, ok := file.(string); ok {
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		defer f.Close()
		reader = f
	} else {
		return fmt.Errorf("telebot: file for field %v should be io.ReadCloser or string", field)
	}

	part, err := writer.CreateFormFile(field, filename)
	if err != nil {
		return err
	}

	_, err = io.Copy(part, reader)
	return err
}

func (f *File) process(name string, files map[string]File) string {
	switch {
	case f.InCloud():
		return f.FileID
	case f.FileURL != "":
		return f.FileURL
	case f.OnDisk() || f.FileReader != nil:
		files[name] = *f
		return "attach://" + name
	}
	return ""
}

func (b *Bot) sendText(to Recipient, text string, opt *SendOptions) (*Message, error) {
	params := map[string]string{
		"chat_id": to.Recipient(),
		"text":    text,
	}
	b.embedSendOptions(params, opt)

	data, err := b.Raw("sendMessage", params)
	if err != nil {
		return nil, err
	}

	return extractMessage(data)
}

func (b *Bot) sendMedia(media Media, params map[string]string, files map[string]File) (*Message, error) {
	kind := media.MediaType()
	what := "send" + strings.Title(kind)

	if kind == "videoNote" {
		kind = "video_note"
	}

	sendFiles := map[string]File{kind: *media.MediaFile()}
	for k, v := range files {
		sendFiles[k] = v
	}

	data, err := b.sendFiles(what, sendFiles, params)
	if err != nil {
		return nil, err
	}

	return extractMessage(data)
}

func (b *Bot) getMe() (*User, error) {
	data, err := b.Raw("getMe", nil)
	if err != nil {
		return nil, err
	}

	var resp struct {
		Result *User
	}
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, wrapError(err)
	}
	return resp.Result, nil
}

func (b *Bot) getUpdates(offset, limit int, timeout time.Duration, allowed []string) ([]Update, error) {
	params := map[string]string{
		"offset":  strconv.Itoa(offset),
		"timeout": strconv.Itoa(int(timeout / time.Second)),
	}

	data, _ := json.Marshal(allowed)
	params["allowed_updates"] = string(data)

	if limit != 0 {
		params["limit"] = strconv.Itoa(limit)
	}

	data, err := b.Raw("getUpdates", params)
	if err != nil {
		return nil, err
	}

	var resp struct {
		Result []Update
	}
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, wrapError(err)
	}
	return resp.Result, nil
}

func (b *Bot) forwardCopyMany(to Recipient, msgs []Editable, key string, opts ...*SendOptions) ([]Message, error) {
	params := map[string]string{
		"chat_id": to.Recipient(),
	}

	if err := embedMessages(params, "from_chat_id", msgs); err != nil {
		return nil, err
	}

	if len(opts) > 0 {
		b.embedSendOptions(params, opts[0])
	}

	data, err := b.Raw(key, params)
	if err != nil {
		return nil, err
	}

	var resp struct {
		Result []Message
	}
	if err := json.Unmarshal(data, &resp); err != nil {
		var resp struct {
			Result bool
		}
		if err := json.Unmarshal(data, &resp); err != nil {
			return nil, wrapError(err)
		}
		return nil, wrapError(err)
	}
	return resp.Result, nil
}

// extractOk checks given result for error. If result is ok returns nil.
// In other cases it extracts API error. If error is not presented
// in errors.go, it will be prefixed with `unknown` keyword.
func extractOk(data []byte) error {
	var e struct {
		Ok          bool                   `json:"ok"`
		Code        int                    `json:"error_code"`
		Description string                 `json:"description"`
		Parameters  map[string]interface{} `json:"parameters"`
	}
	if json.NewDecoder(bytes.NewReader(data)).Decode(&e) != nil {
		return nil // FIXME
	}
	if e.Ok {
		return nil
	}

	e.Description = redact.Text(e.Description, "")
	err := Err(e.Description)
	switch err {
	case nil:
	case ErrGroupMigrated:
		migratedTo, ok := e.Parameters["migrate_to_chat_id"]
		if !ok {
			return NewError(e.Code, e.Description)
		}

		return GroupError{
			err:        err.(*Error),
			MigratedTo: int64(migratedTo.(float64)),
		}
	default:
		return err
	}

	switch e.Code {
	case http.StatusTooManyRequests:
		retryAfter, ok := e.Parameters["retry_after"]
		if !ok {
			return NewError(e.Code, e.Description)
		}

		err = FloodError{
			err:        NewError(e.Code, e.Description),
			RetryAfter: int(retryAfter.(float64)),
		}
	default:
		// The message keeps the whole description in the error's text.
		err = NewError(e.Code, e.Description, e.Description)
	}

	return err
}

// extractMessage extracts common Message result from given data.
// Should be called after extractOk or b.Raw() to handle possible errors.
func extractMessage(data []byte) (*Message, error) {
	var resp struct {
		Result *Message
	}
	if err := json.Unmarshal(data, &resp); err != nil {
		var resp struct {
			Result bool
		}
		if err := json.Unmarshal(data, &resp); err != nil {
			return nil, wrapError(err)
		}
		if resp.Result {
			return nil, ErrTrueResult
		}
		return nil, wrapError(err)
	}
	return resp.Result, nil
}

// secretParamRe matches the parameters that carry a secret: the webhook's
// secret token and the token of a payment provider.
var secretParamRe = regexp.MustCompile(`"(secret_token|provider_token)":\s*"[^"]*"`)

func (b *Bot) verboseLog(method string, payload interface{}, data []byte) {
	// The result of these methods is the token of a managed bot.
	if tokenMethod(method) {
		data = []byte(`"<redacted>"`)
	}

	body, _ := json.Marshal(payload)
	body = bytes.ReplaceAll(body, []byte(`\"`), []byte(`"`))
	body = bytes.ReplaceAll(body, []byte(`"{`), []byte(`{`))
	body = bytes.ReplaceAll(body, []byte(`}"`), []byte(`}`))
	body = secretParamRe.ReplaceAll(body, []byte(`"$1":"<redacted>"`))
	data = secretParamRe.ReplaceAll(redact.Credential(data, b.Token), []byte(`"$1":"<redacted>"`))

	indent := func(b []byte) string {
		var buf bytes.Buffer
		json.Indent(&buf, b, "", "  ")
		return buf.String()
	}

	log.Printf(
		"[verbose] telebot: sent request\nMethod: %v\nParams: %v\nResponse: %v",
		redact.Text(method, b.Token), redact.Text(indent(body), b.Token), redact.Text(indent(data), b.Token),
	)
}

func tokenMethod(method string) bool {
	return strings.EqualFold(method, "getManagedBotToken") || strings.EqualFold(method, "replaceManagedBotToken")
}

// A proxy can echo the authenticated request URL even in a successful
// response. Only mask our own credential in results, never other bots'
// tokens or unrelated message text.
func (b *Bot) response(method string, data []byte) ([]byte, error) {
	err := extractOk(data)
	if err != nil {
		data = []byte(redact.Text(string(redact.Credential(data, b.Token)), b.Token))
		return data, extractOk(data)
	}
	if !tokenMethod(method) {
		data = redact.Credential(data, b.Token)
	}
	return data, nil
}
