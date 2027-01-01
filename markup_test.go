package telebot

import (
	"encoding/json"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBtn(t *testing.T) {
	r := &ReplyMarkup{}

	assert.Equal(t, &ReplyButton{Text: "T"}, r.Text("T").Reply())
	assert.Equal(t, &ReplyButton{Text: "T", Contact: true}, r.Contact("T").Reply())
	assert.Equal(t, &ReplyButton{Text: "T", Location: true}, r.Location("T").Reply())
	assert.Equal(t, &ReplyButton{Text: "T", Poll: PollAny}, r.Poll("T", PollAny).Reply())

	assert.Nil(t, r.Data("T", "u").Reply())
	assert.Equal(t, &InlineButton{Unique: "u", Text: "T"}, r.Data("T", "u").Inline())
	assert.Equal(t, &InlineButton{Unique: "u", Text: "T", Data: "1|2"}, r.Data("T", "u", "1", "2").Inline())
	assert.Equal(t, &InlineButton{Text: "T", URL: "url"}, r.URL("T", "url").Inline())
	assert.Equal(t, &InlineButton{Text: "T", InlineQuery: "q"}, r.Query("T", "q").Inline())
	assert.Equal(t, &InlineButton{Text: "T", InlineQueryChat: "q"}, r.QueryChat("T", "q").Inline())
	assert.Equal(t, &InlineButton{Text: "T", Login: &Login{Text: "T"}}, r.Login("T", &Login{Text: "T"}).Inline())
	assert.Equal(t, &InlineButton{Text: "T", WebApp: &WebApp{URL: "url"}}, r.WebApp("T", &WebApp{URL: "url"}).Inline())
}

func TestOptions(t *testing.T) {
	r := &ReplyMarkup{}
	r.Reply(
		r.Row(r.Text("Menu")),
		r.Row(r.Text("Settings")),
	)

	assert.Equal(t, [][]ReplyButton{
		{{Text: "Menu"}},
		{{Text: "Settings"}},
	}, r.ReplyKeyboard)

	i := &ReplyMarkup{}
	i.Inline(i.Row(
		i.Data("Previous", "prev"),
		i.Data("Next", "next"),
	))

	assert.Equal(t, [][]InlineButton{{
		{Unique: "prev", Text: "Previous"},
		{Unique: "next", Text: "Next"},
	}}, i.InlineKeyboard)

	assert.Panics(t, func() {
		r.Reply(r.Row(r.Data("T", "u")))
		i.Inline(i.Row(i.Text("T")))
	})

	assert.Equal(t, r.copy(), r)
	assert.Equal(t, i.copy(), i)

	o := &SendOptions{ReplyMarkup: r}
	assert.Equal(t, o.copy(), o)

	data, err := PollQuiz.MarshalJSON()
	require.NoError(t, err)
	assert.Equal(t, []byte(`{"type":"quiz"}`), data)
}

func TestDisabledInlineButton(t *testing.T) {
	data, err := json.Marshal(InlineButton{Text: "x", Disabled: &DisabledButton{}})
	require.NoError(t, err)
	assert.Contains(t, string(data), `"disabled":{}`)
}

func TestCopyTextButtonSendsNoInlineQuery(t *testing.T) {
	// Telegram ignores copy_text beside even an empty inline query.
	r := &ReplyMarkup{}
	r.Inline(r.Row(r.CopyText("Copy", "text"), r.QueryChat("Search", "")))

	data, err := json.Marshal(r)
	require.NoError(t, err)
	assert.JSONEq(t, `{"inline_keyboard":[[
		{"text":"Copy","copy_text":{"text":"text"}},
		{"text":"Search","switch_inline_query_current_chat":""}
	]]}`, string(data))
}

func TestRequestChatButtonSendsChatIsChannel(t *testing.T) {
	// chat_is_channel is required: false asks for a group.
	data, err := json.Marshal(ReplyButton{Text: "Group", Chat: &ReplyRecipient{ID: 1}})
	require.NoError(t, err)
	assert.JSONEq(t, `{"text":"Group","request_chat":{"request_id":1,"chat_is_channel":false}}`, string(data))

	data, err = json.Marshal(ReplyButton{Text: "Channel", Chat: &ReplyRecipient{ID: 2, Channel: true}})
	require.NoError(t, err)
	assert.JSONEq(t, `{"text":"Channel","request_chat":{"request_id":2,"chat_is_channel":true}}`, string(data))

	data, err = json.Marshal(ReplyButton{Text: "User", User: &ReplyRecipient{ID: 3}})
	require.NoError(t, err)
	assert.JSONEq(t, `{"text":"User","request_users":{"request_id":3}}`, string(data))
}

func TestReplyMarkupNotMutatedOnReuse(t *testing.T) {
	newSelector := func() *ReplyMarkup {
		m := &ReplyMarkup{}
		m.Inline(m.Row(
			m.Data("Next", "next", "page2"),
			m.Data("Reset", "reset"),
		))
		return m
	}

	assertMarkupButtons := func(t *testing.T, raw string) {
		t.Helper()
		var rm struct {
			InlineKeyboard [][]struct {
				CallbackData string `json:"callback_data"`
			} `json:"inline_keyboard"`
		}
		require.NoError(t, json.Unmarshal([]byte(raw), &rm))
		require.Len(t, rm.InlineKeyboard, 1)
		require.Len(t, rm.InlineKeyboard[0], 2)
		assert.Equal(t, "\fnext|page2", rm.InlineKeyboard[0][0].CallbackData)
		assert.Equal(t, "\freset", rm.InlineKeyboard[0][1].CallbackData)
	}

	t.Run("EditReplyMarkup", func(t *testing.T) {
		b, srv := newFakeBot(t)
		srv.Reply("editMessageReplyMarkup", map[string]interface{}{
			"message_id": 1,
			"chat":       map[string]interface{}{"id": 1},
		})
		sel := newSelector()
		msg := &Message{ID: 1, Chat: &Chat{ID: 1}}

		for i := 0; i < 2; i++ {
			_, err := b.Edit(msg, sel)
			require.NoError(t, err)
			assertMarkupButtons(t, srv.Last().Params["reply_markup"])
		}
		assert.Equal(t, "page2", sel.InlineKeyboard[0][0].Data)
		assert.Equal(t, "", sel.InlineKeyboard[0][1].Data)

		// Concurrent reuse must not race.
		var wg sync.WaitGroup
		for i := 0; i < 4; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				_, err := b.EditReplyMarkup(msg, sel)
				assert.NoError(t, err)
			}()
		}
		wg.Wait()
		assert.Equal(t, "page2", sel.InlineKeyboard[0][0].Data)
		assert.Equal(t, "", sel.InlineKeyboard[0][1].Data)
	})

	t.Run("EditEphemeralReplyMarkup", func(t *testing.T) {
		b, srv := newFakeBot(t)
		sel := newSelector()
		msg := ephemeralMessage(t)

		for i := 0; i < 2; i++ {
			require.NoError(t, b.EditEphemeralReplyMarkup(msg, sel))
			assertMarkupButtons(t, srv.Last().Params["reply_markup"])
		}
		assert.Equal(t, "page2", sel.InlineKeyboard[0][0].Data)
		assert.Equal(t, "", sel.InlineKeyboard[0][1].Data)
	})

	t.Run("Answer shared markup", func(t *testing.T) {
		b, srv := newFakeBot(t)
		sel := newSelector()

		for i := 0; i < 2; i++ {
			res := &ArticleResult{
				ResultBase: ResultBase{ID: "1", ReplyMarkup: sel},
				Title:      "Item",
				Text:       "Body",
			}
			require.NoError(t, b.Answer(&Query{ID: "q1"}, &QueryResponse{Results: Results{res}}))

			var results []struct {
				ReplyMarkup json.RawMessage `json:"reply_markup"`
			}
			require.NoError(t, json.Unmarshal([]byte(srv.Last().Params["results"]), &results))
			require.Len(t, results, 1)
			assertMarkupButtons(t, string(results[0].ReplyMarkup))
		}
		assert.Equal(t, "page2", sel.InlineKeyboard[0][0].Data)
		assert.Equal(t, "", sel.InlineKeyboard[0][1].Data)
	})

	t.Run("ForwardMany shared SendOptions", func(t *testing.T) {
		b, srv := newFakeBot(t)
		srv.Reply("forwardMessages", []map[string]interface{}{{"message_id": 2}})
		sel := newSelector()
		opt := &SendOptions{ReplyMarkup: sel}
		msg := &Message{ID: 1, Chat: &Chat{ID: 1}}

		for i := 0; i < 2; i++ {
			_, err := b.ForwardMany(&Chat{ID: 2}, []Editable{msg}, opt)
			require.NoError(t, err)
		}
		assert.Equal(t, "page2", sel.InlineKeyboard[0][0].Data)
		assert.Equal(t, "", sel.InlineKeyboard[0][1].Data)
	})
}
