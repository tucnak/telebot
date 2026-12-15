package middleware

import (
	"bytes"
	"errors"
	"log"
	"testing"

	"github.com/stretchr/testify/require"
	tele "gopkg.in/telebot.v4"
)

func TestTokenMiddleware(t *testing.T) {
	const token = "123456:AAexampleexampleexampleexampleexample"
	bot, _ := tele.NewBot(tele.Settings{Offline: true, Token: token})
	c := bot.NewContext(tele.Update{Message: &tele.Message{Text: token}})
	var out bytes.Buffer
	report := func(err error, _ tele.Context) { out.WriteString(err.Error()) }
	for _, v := range []interface{}{token, errors.New(token)} {
		h := Recover(report)(func(tele.Context) error { panic(v) })
		require.NoError(t, Logger(log.New(&out, "", 0))(h)(c))
	}
	require.NotContains(t, out.String(), token)
}
