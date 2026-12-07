//go:build hhube2e

package channel

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/letya999/h-hub/shared/httpapi"
	"github.com/letya999/h-hub/shared/testkit"
)

const formBotToken = "fixture-form-bot"

type publicTelegram struct {
	mu       sync.Mutex
	chat     int64
	firstID  int64
	updates  []map[string]any
	messages []botMessage
}

type botMessage struct {
	Chat int64  `json:"chat_id"`
	ID   int64  `json:"message_id"`
	Text string `json:"text"`
	Keys struct {
		Rows [][]struct {
			Text string `json:"text"`
			URL  string `json:"url"`
			Data string `json:"callback_data"`
		} `json:"inline_keyboard"`
	} `json:"reply_markup"`
}

func (b *publicTelegram) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	method, ok := strings.CutPrefix(r.URL.Path, "/bot"+formBotToken+"/")
	if r.Method != http.MethodPost || !ok {
		http.NotFound(w, r)
		return
	}
	switch method {
	case "getUpdates":
		var q struct{ Offset int64 }
		if json.NewDecoder(r.Body).Decode(&q) != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		b.mu.Lock()
		start := int(min(max(0, q.Offset-b.firstID), int64(len(b.updates))))
		pending := append([]map[string]any{}, b.updates[start:]...)
		b.mu.Unlock()
		tick := time.NewTimer(100 * time.Millisecond)
		defer tick.Stop()
		select {
		case <-tick.C:
			botResult(w, pending)
		case <-r.Context().Done():
		}
	case "sendMessage", "editMessageText":
		b.captureMessage(w, r)
	case "answerCallbackQuery", "editMessageReplyMarkup":
		botResult(w, true)
	default:
		http.NotFound(w, r)
	}
}

func (b *publicTelegram) captureMessage(w http.ResponseWriter, r *http.Request) {
	var message botMessage
	if json.NewDecoder(r.Body).Decode(&message) != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	b.mu.Lock()
	if message.ID == 0 {
		message.ID = int64(100 + len(b.messages))
	}
	b.messages = append(b.messages, message)
	b.mu.Unlock()
	botResult(w, map[string]int64{"message_id": message.ID})
}

func botResult(w http.ResponseWriter, result any) {
	httpapi.WriteJSON(w, map[string]any{"ok": true, "result": result})
}

func (b *publicTelegram) text(text string) {
	b.addUpdate("message", map[string]any{"text": text, "from": b.sender(), "chat": b.privateChat()})
}

func (b *publicTelegram) approve(t *testing.T, message botMessage) {
	t.Helper()
	b.choose(t, message, 0)
}

func (b *publicTelegram) choose(t *testing.T, message botMessage, index int) {
	t.Helper()
	if len(message.Keys.Rows) <= index || len(message.Keys.Rows[index]) == 0 || message.Keys.Rows[index][0].Data == "" {
		t.Fatal("Telegram choice has no callback")
	}
	b.addUpdate("callback_query", map[string]any{"id": fmt.Sprint(message.ID), "from": b.sender(),
		"data": message.Keys.Rows[index][0].Data, "message": map[string]any{"message_id": message.ID, "chat": b.privateChat()}})
}

func (b *publicTelegram) addUpdate(kind string, value map[string]any) {
	b.mu.Lock()
	defer b.mu.Unlock()
	next := len(b.updates) + 1
	if kind == "message" {
		value["message_id"] = next
	}
	b.updates = append(b.updates, map[string]any{"update_id": b.firstID + int64(next-1), kind: value})
}

func (b *publicTelegram) sender() map[string]any {
	return map[string]any{"id": b.chat, "language_code": "en"}
}

func (b *publicTelegram) privateChat() map[string]any {
	return map[string]any{"id": b.chat, "type": "private"}
}

func (b *publicTelegram) wait(t *testing.T, want string) botMessage {
	t.Helper()
	var found botMessage
	testkit.Poll(t, 90*time.Second, 200*time.Millisecond, func() bool {
		b.mu.Lock()
		defer b.mu.Unlock()
		for _, message := range b.messages {
			if message.Chat == b.chat && strings.Contains(message.Text, want) {
				found = message
				return true
			}
		}
		return false
	})
	return found
}
