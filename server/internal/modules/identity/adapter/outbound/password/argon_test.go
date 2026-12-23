package password

import (
	"context"
	"crypto/rand"
	"strings"
	"testing"
	"time"
)

func TestArgon2idSaltsAndQueue(t *testing.T) {
	input := rand.Text()
	h, err := New(1, 5*time.Millisecond, []string{input})
	if err != nil {
		t.Fatal(err)
	}
	if !h.Denied(input) || h.Normalize("e\u0301") != "é" {
		t.Fatal("normalization failed")
	}
	first, err := h.Hash(context.Background(), input)
	if err != nil {
		t.Fatal(err)
	}
	second, err := h.Hash(context.Background(), input)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(first, prefix) || first == second {
		t.Fatal("missing independent salts")
	}
	for _, v := range []struct {
		value, hash string
		ok          bool
	}{
		{input, first, true}, {input, second, true}, {rand.Text(), first, false}, {input, "", false}, {input, prefix + "malformed", false},
	} {
		matched, err := h.Verify(context.Background(), v.value, v.hash)
		if err != nil || matched != v.ok {
			t.Fatal("unexpected verification result")
		}
	}
	h.slots <- struct{}{}
	defer func() { <-h.slots }()
	if _, err = h.Hash(context.Background(), input); err == nil || err.Error() != "DEPENDENCY_UNAVAILABLE" {
		t.Fatal("unbounded hash queue")
	}
}
