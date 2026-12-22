package auth

import (
	"fmt"
	"time"

	"github.com/lcmps/retroxide/application/fault"
	"github.com/lcmps/retroxide/domain/identity"
)

// downloadLinkKeyLabel separates the download-link key from the JWT key derived from the same secret.
const downloadLinkKeyLabel = "retroxide/download-link/v1"

// DownloadLinkSigner issues short-lived, signed capabilities for downloading one ROM, so browsers
// can stream a download natively without attaching a bearer token.
type DownloadLinkSigner struct {
	key sealKey
	ttl time.Duration
	now func() time.Time
}

type downloadLinkClaims struct {
	ROMID   string                 `json:"rom"`
	UserID  string                 `json:"sub"`
	Role    identity.RequesterRole `json:"role"`
	Expires int64                  `json:"exp"`
}

func NewDownloadLinkSigner(secret string, ttl time.Duration) *DownloadLinkSigner {
	return &DownloadLinkSigner{key: newSealKey(secret, downloadLinkKeyLabel), ttl: ttl, now: time.Now}
}

// Sign returns a token letting requester download romID until the returned expiry.
func (signer *DownloadLinkSigner) Sign(requester identity.Requester, romID string) (string, time.Time, error) {
	expiresAt := signer.now().Add(signer.ttl)
	token, err := signer.key.seal(downloadLinkClaims{ROMID: romID, UserID: requester.UserID, Role: requester.Role, Expires: expiresAt.Unix()})
	if err != nil {
		return "", time.Time{}, fmt.Errorf("encoding download link: %w", err)
	}
	return token, expiresAt, nil
}

// Verify returns the requester and ROM a token was issued for, or unauthorized when the token is
// malformed, tampered with, or expired.
func (signer *DownloadLinkSigner) Verify(token string) (identity.Requester, string, error) {
	var claims downloadLinkClaims
	if !signer.key.open(token, &claims) || claims.ROMID == "" || claims.UserID == "" || signer.now().Unix() > claims.Expires {
		return identity.Requester{}, "", fault.Unauthorized()
	}
	return identity.Requester{UserID: claims.UserID, Role: claims.Role}, claims.ROMID, nil
}
