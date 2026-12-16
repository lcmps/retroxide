package crypto

import (
	"bytes"
	"errors"
	"strings"
	"testing"
)

func TestSealedSecrets(t *testing.T) {
	sealer, err := NewSealer(strings.Repeat("a", 32))
	if err != nil {
		t.Fatal(err)
	}
	plain := []byte(`{"url":"https://hooks.example.com/abc?token=xyz"}`)
	sealed, err := sealer.Seal(plain)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(sealed, []byte("hooks.example.com")) {
		t.Fatal("sealed text shows the URL")
	}
	again, _ := sealer.Seal(plain)
	if bytes.Equal(sealed, again) {
		t.Error("sealing twice gave the same bytes")
	}
	opened, err := sealer.Open(sealed)
	if err != nil || !bytes.Equal(opened, plain) {
		t.Fatalf("round trip = %q, %v", opened, err)
	}

	other, _ := NewSealer(strings.Repeat("b", 32))
	for name, broken := range map[string][]byte{
		"tampered":        flip(sealed, len(sealed)-1),
		"tampered nonce":  flip(sealed, 3),
		"unknown version": append([]byte{2}, sealed[1:]...),
		"cut short":       sealed[:10],
		"empty":           nil,
	} {
		if _, err := sealer.Open(broken); !errors.Is(err, ErrUnreadable) {
			t.Errorf("%s: %v, want ErrUnreadable", name, err)
		}
	}
	if _, err := other.Open(sealed); !errors.Is(err, ErrUnreadable) {
		t.Errorf("another secret opened it: %v", err)
	}
}

func flip(data []byte, index int) []byte {
	copied := bytes.Clone(data)
	copied[index] ^= 0x01
	return copied
}
