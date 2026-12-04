package v1

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/letya999/h-hub/shared/locale"
)

type FormText struct {
	EN string `json:"en" yaml:"en"`
	RU string `json:"ru" yaml:"ru"`
}

func CredentialFieldLabel(id string) FormText {
	return FormText{EN: locale.T(locale.EN, "form.credential.field", "field", id),
		RU: locale.T(locale.RU, "form.credential.field", "field", id)}
}

func (t FormText) In(lang locale.Lang) string {
	if lang == locale.RU {
		return t.RU
	}
	return t.EN
}

func ValidFormText(label, help FormText) bool {
	return boundedFormText(label.EN, 192) && boundedFormText(label.RU, 192) &&
		(help == (FormText{}) || boundedFormText(help.EN, 384) && boundedFormText(help.RU, 384))
}

func boundedFormText(value string, max int) bool {
	return value != "" && len(value) <= max && utf8.ValidString(value) && strings.TrimSpace(value) == value &&
		!strings.ContainsAny(value, "<>") && !strings.ContainsFunc(value, func(r rune) bool {
		return unicode.IsControl(r) || unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp)
	})
}
