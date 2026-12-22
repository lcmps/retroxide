package auth

import (
	"fmt"
	"time"

	"github.com/lcmps/retroxide/application/fault"
	"github.com/lcmps/retroxide/domain/identity"
)

// bulkDownloadKeyLabel keeps bulk download tokens apart from download links and JWTs signed
// from the same secret, so none can stand in for another.
const bulkDownloadKeyLabel = "retroxide/bulk-download/v1"

// BulkDownloadSigner issues short-lived tokens letting a browser submit a form that downloads a
// zip of many ROMs, which cannot carry a bearer token. A token names only who may download: the
// ROMs come with the form, and each is checked as the zip is written.
type BulkDownloadSigner struct {
	key sealKey
	ttl time.Duration
	now func() time.Time
}

type bulkDownloadClaims struct {
	UserID  string                 `json:"sub"`
	Role    identity.RequesterRole `json:"role"`
	Expires int64                  `json:"exp"`
}

func NewBulkDownloadSigner(secret string, ttl time.Duration) *BulkDownloadSigner {
	return &BulkDownloadSigner{key: newSealKey(secret, bulkDownloadKeyLabel), ttl: ttl, now: time.Now}
}

// Sign returns a token letting requester download zips until the returned expiry.
func (signer *BulkDownloadSigner) Sign(requester identity.Requester) (string, time.Time, error) {
	expiresAt := signer.now().Add(signer.ttl)
	token, err := signer.key.seal(bulkDownloadClaims{UserID: requester.UserID, Role: requester.Role, Expires: expiresAt.Unix()})
	if err != nil {
		return "", time.Time{}, fmt.Errorf("encoding bulk download token: %w", err)
	}
	return token, expiresAt, nil
}

// Verify returns the requester a token was issued for, or unauthorized when it is malformed,
// tampered with, signed for something else, or expired.
func (signer *BulkDownloadSigner) Verify(token string) (identity.Requester, error) {
	var claims bulkDownloadClaims
	if !signer.key.open(token, &claims) || claims.UserID == "" || signer.now().Unix() > claims.Expires {
		return identity.Requester{}, fault.Unauthorized()
	}
	return identity.Requester{UserID: claims.UserID, Role: claims.Role}, nil
}
