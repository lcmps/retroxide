package auth

import (
	"testing"
	"time"

	"github.com/lcmps/retroxide/application/fault"
	"github.com/lcmps/retroxide/domain/identity"
)

func TestBulkDownloadToken(t *testing.T) {
	signer := NewBulkDownloadSigner("secret", 10*time.Minute)
	now := time.Unix(1_800_000_000, 0)
	signer.now = func() time.Time { return now }
	user := identity.Requester{UserID: "user-1", Role: identity.RoleUser}
	token, expiresAt, err := signer.Sign(user)
	if err != nil || !expiresAt.Equal(now.Add(10*time.Minute)) {
		t.Fatalf("Sign = %v, %v", expiresAt, err)
	}
	if got, err := signer.Verify(token); err != nil || got != user {
		t.Errorf("Verify = %+v, %v", got, err)
	}

	link := NewDownloadLinkSigner("secret", time.Minute)
	linkToken, _, _ := link.Sign(user, "rom-1")
	other := NewBulkDownloadSigner("another secret", time.Minute)
	otherToken, _, _ := other.Sign(user)
	for name, bad := range map[string]string{
		"empty":            "",
		"no signature":     token[:len(token)-10],
		"tampered":         "x" + token[1:],
		"a download link":  linkToken,
		"another server's": otherToken,
	} {
		if _, err := signer.Verify(bad); !fault.IsCode(err, fault.CodeUnauthorized) {
			t.Errorf("%s: err = %v, want unauthorized", name, err)
		}
	}
	now = now.Add(10*time.Minute + time.Second)
	if _, err := signer.Verify(token); !fault.IsCode(err, fault.CodeUnauthorized) {
		t.Errorf("expired: err = %v, want unauthorized", err)
	}
}
