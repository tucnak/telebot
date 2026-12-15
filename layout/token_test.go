package layout

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"testing"
	"text/template"

	"github.com/stretchr/testify/require"
)

func TestTokenSettings(t *testing.T) {
	const token = "123456:AAexampleexampleexampleexampleexample"
	pref := Settings{Token: token}
	data, err := json.Marshal(pref)
	require.NoError(t, err)
	require.NotContains(t, string(data), token)
	require.NotContains(t, fmt.Sprintf("%+v %#v", pref, &pref), token)
	var decoded Settings
	require.NoError(t, json.Unmarshal([]byte(`{"Token":"test"}`), &decoded))
	require.Equal(t, "test", decoded.Token)
}

func TestTokenLayoutLog(t *testing.T) {
	const token = "123456:AAexampleexampleexampleexampleexample"
	var logs bytes.Buffer
	defer log.SetOutput(log.Writer())
	log.SetOutput(&logs)
	lt, err := rawNew([]byte("settings: {}\ncommands:\n  start: '{{fail}}'"), template.FuncMap{"fail": func() (string, error) { return "", errors.New(token) }})
	require.NoError(t, err)
	lt.CommandsLocale("en")
	require.NotEmpty(t, logs.String())
	require.NotContains(t, logs.String(), token)
}
