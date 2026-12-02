package svc

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

const telegramFormKey = "e7bf03a2fa4602af4580703d88dda5bb59f32ed8b02a56c187fe7d34caed242d"

func verifyTelegramForm(raw string, form connectorForm, now time.Time, key ed25519.PublicKey) bool {
	values, err := url.ParseQuery(raw)
	if err != nil || len(raw) > 8192 {
		return false
	}
	authDate, err := strconv.ParseInt(values.Get("auth_date"), 10, 64)
	if err != nil || authDate > now.Add(30*time.Second).Unix() || authDate < now.Add(-5*time.Minute).Unix() {
		return false
	}
	var user struct{ ID int64 }
	if json.Unmarshal([]byte(values.Get("user")), &user) != nil || user.ID != form.user {
		return false
	}
	sig, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(values.Get("signature"), "="))
	if err != nil || len(sig) != ed25519.SignatureSize {
		return false
	}
	data, ok := telegramFormPayload(values, form.bot)
	return ok && ed25519.Verify(key, data, sig)
}

func telegramFormPayload(values url.Values, bot int64) ([]byte, bool) {
	lines := []string{fmt.Sprintf("%d:WebAppData", bot)}
	for _, name := range slices.Sorted(maps.Keys(values)) {
		if len(values[name]) != 1 || strings.ContainsAny(name, "\r\n=") || strings.ContainsAny(values.Get(name), "\r\n") {
			return nil, false
		}
		if name != "hash" && name != "signature" {
			lines = append(lines, name+"="+values.Get(name))
		}
	}
	return []byte(strings.Join(lines, "\n")), true
}

func telegramPublicKey() ed25519.PublicKey {
	key, err := hex.DecodeString(telegramFormKey)
	if err != nil {
		panic("invalid Telegram public verification key")
	}
	return key
}
