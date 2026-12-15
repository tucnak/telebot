// Package redact keeps credentials out of telebot diagnostics.
package redact

import (
	"bytes"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
)

// Match short test credentials in API paths, but avoid treating ordinary
// times and port numbers as standalone tokens.
var pattern = regexp.MustCompile(`(/bot[0-9]+(:|%3[Aa]|\\u003[Aa])[A-Za-z0-9_-]+)|[0-9]+(:|%3[Aa]|\\u003[Aa])[A-Za-z0-9_-]{20,}`)

func Text(s, token string) string {
	if token != "" {
		s = credential(s, token)
	}
	if !strings.ContainsAny(s, `:%\`) {
		return s
	}
	return pattern.ReplaceAllStringFunc(s, func(match string) string {
		if strings.HasPrefix(match, "/bot") {
			return "/bot<token>"
		}
		return "<token>"
	})
}

// Error checks every cause, even when a wrapper omits it from Error().
// Keep only a clean suffix so As and Unwrap cannot recover a hidden URL.
func Error(err error, token string) error {
	if err == nil {
		return nil
	}
	if safe, changed := clean(err, token); changed {
		msg := Text(err.Error(), token)
		if safe == nil {
			return errors.New(msg)
		}
		return &sanitized{msg, safe}
	}
	return err
}

type sanitized struct {
	msg   string
	cause error
}

func (e *sanitized) Error() string { return e.msg }
func (e *sanitized) Unwrap() error { return e.cause }

func clean(err error, token string) (error, bool) {
	if e, ok := err.(interface{ Unwrap() []error }); ok {
		for _, child := range e.Unwrap() {
			if child != nil {
				if _, changed := clean(child, token); changed {
					return nil, true
				}
			}
		}
	}
	var cause error
	if e, ok := err.(interface{ Unwrap() error }); ok {
		cause = e.Unwrap()
		if cause != nil {
			if safe, changed := clean(cause, token); changed {
				return safe, true
			}
		}
	}
	if msg := err.Error(); Text(msg, token) != msg {
		return cause, true
	}
	return err, false
}

var quoted = regexp.MustCompile(`"([^"\\]|\\.)*"`)

// Credential masks only the configured token in a raw response. Decode
// escaped strings individually to preserve numbers and untouched fields.
func Credential(data []byte, token string) []byte {
	if !strings.Contains(token, ":") {
		return data
	}
	if bytes.Contains(data, []byte(`\u`)) {
		return quoted.ReplaceAllFunc(data, func(field []byte) []byte {
			var value string
			if json.Unmarshal(field, &value) != nil {
				return field
			}
			clean := credential(value, token)
			if clean == value {
				return field
			}
			out, _ := json.Marshal(clean)
			return out
		})
	}
	if !bytes.Contains(data, []byte(token[:strings.IndexByte(token, ':')])) {
		return data
	}
	return []byte(credential(string(data), token))
}

func credential(s, token string) string {
	s = strings.ReplaceAll(s, token, "<token>")
	if strings.Contains(s, "%3") {
		s = strings.ReplaceAll(s, strings.ReplaceAll(token, ":", "%3A"), "<token>")
		s = strings.ReplaceAll(s, strings.ReplaceAll(token, ":", "%3a"), "<token>")
	}
	return s
}
