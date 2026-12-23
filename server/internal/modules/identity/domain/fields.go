package domain

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

var (
	usernamePattern = regexp.MustCompile("^[a-z][a-z0-9._-]{2,31}$")
	emailLocal      = regexp.MustCompile("^[a-zA-Z0-9._%+-]{1,64}$")
	labelPattern    = regexp.MustCompile("^[a-zA-Z0-9-]{1,63}$")
	phonePattern    = regexp.MustCompile("^[+]?[0-9]{7,15}$")
	uuidPattern     = regexp.MustCompile("^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$")
)

func ValidID(s string) bool {
	return uuidPattern.MatchString(s) && s != "00000000-0000-0000-0000-000000000000"
}

func ValidText(s string) bool {
	return utf8.ValidString(s) && strings.IndexFunc(s, func(r rune) bool {
		return unicode.IsControl(r) || r == '\u2028' || r == '\u2029'
	}) < 0
}

func Username(s string) (string, error) {
	trimmed := strings.TrimSpace(s)
	if !ValidText(s) || len(trimmed) != utf8.RuneCountInString(trimmed) {
		return "", Invalid("username")
	}
	lower := strings.ToLower(trimmed)
	if !usernamePattern.MatchString(lower) {
		return "", Invalid("username")
	}
	return lower, nil
}

// Unicode marks may extend a visible character but do not form one alone.
// Hangul fillers and the braille blank are classified as letters/symbols.
func visibleNameRune(r rune) bool {
	switch r {
	case '\u115f', '\u1160', '\u3164', '\uffa0', '\u2800':
		return false
	}
	return unicode.IsLetter(r) || unicode.IsNumber(r) || unicode.IsPunct(r) || unicode.IsSymbol(r)
}

func DisplayName(s string) (string, error) {
	name := strings.TrimSpace(s)
	if !ValidText(s) || utf8.RuneCountInString(name) > 64 || strings.IndexFunc(name, visibleNameRune) < 0 {
		return "", Invalid("displayName")
	}
	return name, nil
}

func Email(s string) (string, error) {
	address := strings.TrimSpace(s)
	if !ValidText(s) || len(address) > 254 {
		return "", Invalid("email")
	}
	if address == "" {
		return "", nil
	}
	local, host, ok := strings.Cut(address, "@")
	if !ok || !emailLocal.MatchString(local) || local[0] == '.' || local[len(local)-1] == '.' ||
		strings.Contains(local, "..") || !strings.Contains(host, ".") {
		return "", Invalid("email")
	}
	for _, label := range strings.Split(host, ".") {
		if !labelPattern.MatchString(label) || label[0] == '-' || label[len(label)-1] == '-' {
			return "", Invalid("email")
		}
	}
	return local + "@" + strings.ToLower(host), nil
}

func Phone(s string) (string, error) {
	phone := strings.TrimSpace(s)
	if !ValidText(s) || (phone != "" && !phonePattern.MatchString(phone)) {
		return "", Invalid("phone")
	}
	return phone, nil
}

// Passwords must be NFC-normalized before applying these domain rules.
func Password(s, field string) error {
	if s == "" || !ValidText(s) || utf8.RuneCountInString(s) > 128 {
		return Invalid(field)
	}
	return nil
}
func NewPassword(s, username string, denied bool) error {
	if Password(s, "newPassword") != nil || utf8.RuneCountInString(s) < 15 ||
		strings.TrimSpace(s) == "" || strings.EqualFold(s, username) || denied {
		return &Error{Reason: "PASSWORD_POLICY", Field: "newPassword"}
	}
	return nil
}
