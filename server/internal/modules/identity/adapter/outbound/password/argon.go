// Package password owns all normalization, deny-list and Argon2id details.
package password

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/crypto/argon2"
	"golang.org/x/text/unicode/norm"

	"stone-links/server/internal/modules/identity/domain"
)

// Accept only known parameter sets. A malformed stored value cannot increase
// the resources used for verification or bypass the expensive calculation.
const prefix = "$argon2id$v=19$m=19456,t=2,p=1$"
const saltBytes = 16
const keyBytes = 32

type Hasher struct {
	slots               chan struct{}
	timeout             time.Duration
	deny                map[string]struct{}
	dummySalt, dummyKey []byte
}

func New(limit int, timeout time.Duration, denyList []string) (*Hasher, error) {
	if limit < 1 || timeout <= 0 {
		return nil, errors.New("invalid hashing policy")
	}
	h := &Hasher{slots: make(chan struct{}, limit), timeout: timeout, deny: make(map[string]struct{}), dummySalt: make([]byte, saltBytes), dummyKey: make([]byte, keyBytes)}
	for _, p := range denyList {
		if strings.TrimSpace(p) != "" {
			h.deny[strings.ToLower(h.Normalize(p))] = struct{}{}
		}
	}
	if len(h.deny) == 0 {
		return nil, errors.New("empty password deny list")
	}
	rand.Read(h.dummySalt)
	rand.Read(h.dummyKey)
	return h, nil
}

func (h *Hasher) Normalize(s string) string {
	if !utf8.ValidString(s) {
		return s
	}
	return norm.NFC.String(s)
}
func (h *Hasher) Denied(s string) bool {
	_, ok := h.deny[strings.ToLower(s)]
	return ok
}

func (h *Hasher) derive(ctx context.Context, s string, salt []byte) ([]byte, error) {
	limit, cancel := context.WithTimeout(ctx, h.timeout)
	defer cancel()
	select {
	case h.slots <- struct{}{}:
		defer func() { <-h.slots }()
	case <-limit.Done():
		return nil, domain.Fail("DEPENDENCY_UNAVAILABLE")
	}
	if ctx.Err() != nil {
		return nil, domain.Fail("DEPENDENCY_UNAVAILABLE")
	}
	return argon2.IDKey([]byte(s), salt, 2, 19*1024, 1, keyBytes), nil
}

func (h *Hasher) Hash(ctx context.Context, s string) (string, error) {
	salt := make([]byte, saltBytes)
	rand.Read(salt)
	key, err := h.derive(ctx, s, salt)
	if err != nil {
		return "", err
	}
	return prefix + base64.RawStdEncoding.EncodeToString(salt) + "$" + base64.RawStdEncoding.EncodeToString(key), nil
}

func (h *Hasher) Verify(ctx context.Context, s, hash string) (bool, error) {
	rest, known := strings.CutPrefix(hash, prefix)
	left, right, ok := strings.Cut(rest, "$")
	salt, saltErr := base64.RawStdEncoding.Strict().DecodeString(left)
	expected, keyErr := base64.RawStdEncoding.Strict().DecodeString(right)
	valid := known && ok && saltErr == nil && keyErr == nil && len(salt) == saltBytes && len(expected) == keyBytes
	if !valid {
		salt, expected = h.dummySalt, h.dummyKey
	}
	key, err := h.derive(ctx, s, salt)
	if err != nil {
		return false, err
	}
	return subtle.ConstantTimeCompare(key, expected) == 1 && valid, nil
}
