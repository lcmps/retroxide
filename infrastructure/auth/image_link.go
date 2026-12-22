package auth

import (
	"context"
	"time"

	"github.com/lcmps/retroxide/application/fault"
	"github.com/lcmps/retroxide/domain/identity"
)

// imageLinkKeyLabel separates the image-link key from the other keys derived from the secret.
const imageLinkKeyLabel = "retroxide/image-link/v1"

// ImageLinkSigner signs the image URLs the API hands out, so a browser can load covers with
// plain <img> tags instead of fetching them with a bearer token. A token binds a requester to one
// ROM; access is checked again when the image is served.
//
// Tokens expire on a schedule rather than a fixed time after signing: every token signed within
// one window of the clock (a day, say) is identical and lasts until the end of the window after
// it. Image URLs therefore stay the same for a whole window, which lets the browser's cache answer
// repeat requests, and a page open across a window boundary keeps working for one more window.
type ImageLinkSigner struct {
	key    sealKey
	window time.Duration
	now    func() time.Time
}

type imageLinkClaims struct {
	ROMID   string                 `json:"rom"`
	UserID  string                 `json:"sub"`
	Role    identity.RequesterRole `json:"role"`
	Expires int64                  `json:"exp"`
}

func NewImageLinkSigner(secret string, window time.Duration) *ImageLinkSigner {
	return &ImageLinkSigner{key: newSealKey(secret, imageLinkKeyLabel), window: window, now: time.Now}
}

// Sign returns the token letting requester load romID's images during the current window.
func (signer *ImageLinkSigner) Sign(requester identity.Requester, romID string) string {
	expiresAt := signer.now().Truncate(signer.window).Add(2 * signer.window)
	token, err := signer.key.seal(imageLinkClaims{ROMID: romID, UserID: requester.UserID, Role: requester.Role, Expires: expiresAt.Unix()})
	if err != nil {
		return "" // the claims are plain strings and integers; this cannot happen
	}
	return token
}

// Verify returns the requester and ROM a token was issued for, or unauthorized when the token is
// malformed, tampered with, or expired.
func (signer *ImageLinkSigner) Verify(token string) (identity.Requester, string, error) {
	var claims imageLinkClaims
	// A token lasts until the end of the window after the one it was signed in: not a second more.
	if !signer.key.open(token, &claims) || claims.ROMID == "" || claims.UserID == "" || signer.now().Unix() >= claims.Expires {
		return identity.Requester{}, "", fault.Unauthorized()
	}
	return identity.Requester{UserID: claims.UserID, Role: claims.Role}, claims.ROMID, nil
}

// SignImage is Sign under the name the ROM service expects of its ImageSigner.
func (signer *ImageLinkSigner) SignImage(requester identity.Requester, romID string) string {
	return signer.Sign(requester, romID)
}

// CurrentUsers resolves a requester named in a signed link against the user's record now.
type CurrentUsers interface {
	Current(ctx context.Context, requester identity.Requester) (identity.Requester, error)
}

// CheckedImageLinks verifies image tokens and then looks their user up, so a token signed before
// a demotion or deletion grants only what the user may see now.
type CheckedImageLinks struct {
	Signer *ImageLinkSigner
	Users  CurrentUsers
}

func (links CheckedImageLinks) Verify(ctx context.Context, token string) (identity.Requester, string, error) {
	signed, romID, err := links.Signer.Verify(token)
	if err != nil {
		return identity.Requester{}, "", err
	}
	current, err := links.Users.Current(ctx, signed)
	if err != nil {
		return identity.Requester{}, "", err
	}
	return current, romID, nil
}
