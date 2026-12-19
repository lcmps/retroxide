package auth

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math"
	"strings"
	"sync"
	"time"

	"github.com/lcmps/retroxide/application/audit"
	"github.com/lcmps/retroxide/application/fault"
	auditdomain "github.com/lcmps/retroxide/domain/audit"
	authdomain "github.com/lcmps/retroxide/domain/auth"
	"github.com/lcmps/retroxide/domain/identity"
)

const dummyPassword = "retroxide-dummy-password"

// SessionService handles password login and the access/refresh token lifecycle.
type SessionService struct {
	users        UserRepository
	hasher       PasswordHasher
	tokens       TokenService
	refreshes    RefreshTokenRepository
	listener     UserChangeListener
	audit        audit.Recorder
	dummyOnce    sync.Once
	dummyHash    string
	dummyHashErr error
	version      string
}

func NewSessionService(
	users UserRepository,
	hasher PasswordHasher,
	tokens TokenService,
	refreshes RefreshTokenRepository,
) *SessionService {
	return &SessionService{users: users, hasher: hasher, tokens: tokens, refreshes: refreshes, audit: audit.Nop}
}

// WithVersion sets the release of the server, which profiles carry for the page footer.
func (service *SessionService) WithVersion(version string) *SessionService {
	service.version = version
	return service
}

// WithAudit records sign-ins, sign-outs, and account changes with recorder.
func (service *SessionService) WithAudit(recorder audit.Recorder) *SessionService {
	service.audit = audit.OrNop(recorder)
	return service
}

// WithUserChangeListener tells listener whenever a user's sessions are ended.
func (service *SessionService) WithUserChangeListener(listener UserChangeListener) *SessionService {
	service.listener = listener
	return service
}

func (service *SessionService) Login(ctx context.Context, input LoginRequest) (SessionResponse, error) {
	user, err := service.findByLogin(ctx, input.Identifier())
	if err != nil {
		return SessionResponse{}, err
	}
	if user == nil {
		dummyHash, err := service.dummyPasswordHash()
		if err != nil {
			return SessionResponse{}, fault.Internal(err)
		}
		_, _ = service.hasher.Verify(input.Password, dummyHash)
		service.recordLoginFailure(ctx, input)
		return SessionResponse{}, fault.Unauthorized()
	}
	valid, err := service.hasher.Verify(input.Password, user.PasswordHash)
	if err != nil {
		return SessionResponse{}, fault.Internal(err)
	}
	if !valid {
		service.recordLoginFailure(ctx, input)
		return SessionResponse{}, fault.Unauthorized()
	}
	session, err := service.issueSession(ctx, *user)
	if err != nil {
		return SessionResponse{}, err
	}
	service.audit.Record(ctx, auditdomain.Event{
		ActorKind: auditdomain.ActorUser, ActorID: user.ID, ActorName: user.Email, Action: auditdomain.ActionLogin,
	})
	return session, nil
}

// recordLoginFailure records a failed sign-in with only the email or username that was tried,
// never the password.
func (service *SessionService) recordLoginFailure(ctx context.Context, input LoginRequest) {
	service.audit.Record(ctx, auditdomain.Event{
		ActorKind: auditdomain.ActorAnonymous,
		Action:    auditdomain.ActionLoginFailed,
		Details:   map[string]any{"identifier": auditdomain.Truncate(input.Identifier())},
	})
}

func (service *SessionService) Refresh(ctx context.Context, refreshToken string) (SessionResponse, error) {
	claims, err := service.tokens.VerifyRefresh(refreshToken)
	if err != nil {
		return SessionResponse{}, err
	}
	if claims.JTI == nil {
		return SessionResponse{}, fault.Unauthorized()
	}
	record, err := service.refreshes.FindByJTI(ctx, *claims.JTI)
	if err != nil {
		return SessionResponse{}, err
	}
	if record == nil {
		return SessionResponse{}, fault.Unauthorized()
	}
	now, err := unixTimeNow()
	if err != nil {
		return SessionResponse{}, fault.Internal(err)
	}
	if record.ExpiresAt <= now {
		return SessionResponse{}, fault.Unauthorized()
	}
	if record.Revoked {
		// A consumed refresh token was replayed, so the session may be stolen: end every session.
		if err := service.endAllSessions(ctx, record.UserID); err != nil {
			return SessionResponse{}, err
		}
		service.audit.Record(ctx, auditdomain.Event{
			ActorKind: auditdomain.ActorSystem, Action: auditdomain.ActionSessionsEnded,
			TargetType: auditdomain.TargetUser, TargetID: record.UserID,
			Details: map[string]any{"reason": "refresh_token_reused"},
		})
		return SessionResponse{}, fault.Unauthorized()
	}
	user, err := service.users.FindByID(ctx, record.UserID)
	if err != nil {
		return SessionResponse{}, err
	}
	if user == nil || user.TokenVersion != claims.TokenVersion {
		return SessionResponse{}, fault.Unauthorized()
	}
	return service.rotateSession(ctx, *user, *claims.JTI, now)
}

// findByLogin resolves an email (anything with '@', which usernames cannot contain) or a username.
func (service *SessionService) findByLogin(ctx context.Context, login string) (*authdomain.User, error) {
	if strings.Contains(login, "@") {
		return service.users.FindByEmail(ctx, login)
	}
	return service.users.FindByUsername(ctx, NormalizeUsername(login))
}

// Logout ends every session of the requester: outstanding access tokens stop working immediately
// and refresh tokens can no longer be exchanged.
func (service *SessionService) Logout(ctx context.Context, requester identity.Requester) error {
	if err := service.endAllSessions(ctx, requester.UserID); err != nil {
		return err
	}
	service.audit.Record(ctx, audit.By(requester, auditdomain.Event{Action: auditdomain.ActionLogout}))
	return nil
}

// EndSessions signs userID out everywhere, for example after an administrator resets their
// password.
func (service *SessionService) EndSessions(ctx context.Context, userID string) error {
	return service.endAllSessions(ctx, userID)
}

func (service *SessionService) endAllSessions(ctx context.Context, userID string) error {
	// Bump the version first so access tokens die even if revoking refresh tokens fails.
	if err := service.users.IncrementTokenVersion(ctx, userID); err != nil {
		return err
	}
	if service.listener != nil {
		service.listener.UserChanged(userID)
	}
	return service.refreshes.RevokeAllForUser(ctx, userID)
}

func (service *SessionService) dummyPasswordHash() (string, error) {
	service.dummyOnce.Do(func() {
		service.dummyHash, service.dummyHashErr = service.hasher.Hash(dummyPassword)
	})
	return service.dummyHash, service.dummyHashErr
}

func (service *SessionService) issueSession(ctx context.Context, user authdomain.User) (SessionResponse, error) {
	now, err := unixTimeNow()
	if err != nil {
		return SessionResponse{}, fault.Internal(err)
	}
	tokens, err := service.issueTokens(user)
	if err != nil {
		return SessionResponse{}, err
	}
	record, err := refreshTokenRecord(user.ID, tokens, now)
	if err != nil {
		return SessionResponse{}, err
	}
	if err := service.refreshes.Store(ctx, record); err != nil {
		return SessionResponse{}, err
	}
	return sessionResponse(tokens), nil
}

func (service *SessionService) rotateSession(ctx context.Context, user authdomain.User, oldJTI string, now uint64) (SessionResponse, error) {
	tokens, err := service.issueTokens(user)
	if err != nil {
		return SessionResponse{}, err
	}
	replacement, err := refreshTokenRecord(user.ID, tokens, now)
	if err != nil {
		return SessionResponse{}, err
	}
	rotated, err := service.refreshes.Rotate(ctx, oldJTI, replacement)
	if err != nil {
		return SessionResponse{}, err
	}
	if !rotated {
		return SessionResponse{}, fault.Unauthorized()
	}
	return sessionResponse(tokens), nil
}

func (service *SessionService) issueTokens(user authdomain.User) (TokenPair, error) {
	role, err := roleString(user.Role)
	if err != nil {
		return TokenPair{}, err
	}
	return service.tokens.Issue(user.ID, role, user.TokenVersion)
}

func refreshTokenRecord(userID string, tokens TokenPair, now uint64) (authdomain.RefreshToken, error) {
	if tokens.RefreshExpiresIn > math.MaxUint64-now {
		return authdomain.RefreshToken{}, fault.Internal(fmt.Errorf("refresh token expiry overflows unix timestamp"))
	}
	refreshHash := sha256.Sum256([]byte(tokens.RefreshToken))
	return authdomain.RefreshToken{
		JTI:       tokens.RefreshJTI,
		UserID:    userID,
		TokenHash: hex.EncodeToString(refreshHash[:]),
		ExpiresAt: now + tokens.RefreshExpiresIn,
		CreatedAt: now,
	}, nil
}

func sessionResponse(tokens TokenPair) SessionResponse {
	return SessionResponse{
		AccessToken:  tokens.AccessToken,
		RefreshToken: tokens.RefreshToken,
		TokenType:    "Bearer",
		ExpiresIn:    tokens.ExpiresIn,
	}
}

func roleString(role identity.RequesterRole) (string, error) {
	switch role {
	case identity.RoleAdmin:
		return "admin", nil
	case identity.RoleUser:
		return "user", nil
	default:
		return "", fault.Internal(fmt.Errorf("unsupported user role %d", role))
	}
}

func unixTimeNow() (uint64, error) {
	seconds := time.Now().Unix()
	if seconds < 0 {
		return 0, fmt.Errorf("system time is before unix epoch")
	}
	return uint64(seconds), nil
}
