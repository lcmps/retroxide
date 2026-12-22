package auth

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"strings"
)

// sealKey signs the claims of one kind of link. It is derived from the server's secret under a
// label of its own, so a link of one kind can never stand in for another, or for a JWT.
type sealKey []byte

func newSealKey(secret, label string) sealKey {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(label))
	return mac.Sum(nil)
}

// seal writes claims as JSON and signs them: base64url(payload) "." base64url(signature).
func (key sealKey) seal(claims any) (string, error) {
	payload, err := json.Marshal(claims)
	if err != nil {
		return "", err
	}
	encoded := base64.RawURLEncoding.EncodeToString(payload)
	return encoded + "." + base64.RawURLEncoding.EncodeToString(key.signature(encoded)), nil
}

// open reads a sealed token's claims into claims, reporting false when the token is malformed or
// was not signed with key.
func (key sealKey) open(token string, claims any) bool {
	encoded, signature, found := strings.Cut(token, ".")
	if !found {
		return false
	}
	provided, err := base64.RawURLEncoding.DecodeString(signature)
	if err != nil || !hmac.Equal(provided, key.signature(encoded)) {
		return false
	}
	payload, err := base64.RawURLEncoding.DecodeString(encoded)
	return err == nil && json.Unmarshal(payload, claims) == nil
}

func (key sealKey) signature(encoded string) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(encoded))
	return mac.Sum(nil)
}
