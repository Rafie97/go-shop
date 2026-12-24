package auth

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/rafa/go-shop/internal/keys"
)

// LoginChallengeLifetime is how long the second login step stays valid after
// the password was accepted.
const LoginChallengeLifetime = 5 * time.Minute

var ErrChallengeInvalid = errors.New("login challenge is invalid or expired")

// LoginChallenge is the signed content of the second login step.
type LoginChallenge struct {
	UserID      uuid.UUID
	Username    string
	DeviceEpoch int
	ExpiresAt   time.Time
}

func challengeKey(appKey []byte) []byte {
	return keys.DeriveKey(appKey, keys.PurposeLoginChallenge)
}

func (a *Auth) challengeMAC(payload string) string {
	m := hmac.New(sha256.New, challengeKey(a.appKey))
	m.Write([]byte("login-challenge|"))
	m.Write([]byte(payload))
	return hex.EncodeToString(m.Sum(nil))
}

// NewLoginChallenge signs a short-lived token for the second login step
// (password already checked; the authenticator code is next).
func (a *Auth) NewLoginChallenge(userID uuid.UUID, username string, epoch int) (string, error) {
	if len(a.appKey) == 0 {
		return "", errMissingAppKey
	}
	expires := a.currentTime().Add(LoginChallengeLifetime)
	payload := strings.Join([]string{
		"lc1", userID.String(), strconv.Itoa(epoch), strconv.FormatInt(expires.Unix(), 10),
		base64.RawURLEncoding.EncodeToString([]byte(username)),
	}, ".")
	return payload + "." + a.challengeMAC(payload), nil
}

// VerifyLoginChallenge checks the signature and expiry and returns the token.
func (a *Auth) VerifyLoginChallenge(token string) (*LoginChallenge, error) {
	if len(a.appKey) == 0 {
		return nil, ErrChallengeInvalid
	}
	parts := strings.Split(token, ".")
	if len(parts) != 6 || parts[0] != "lc1" {
		return nil, ErrChallengeInvalid
	}
	payload := strings.Join(parts[:5], ".")
	if !hmac.Equal([]byte(parts[5]), []byte(a.challengeMAC(payload))) {
		return nil, ErrChallengeInvalid
	}
	userID, err := uuid.Parse(parts[1])
	if err != nil {
		return nil, ErrChallengeInvalid
	}
	epoch, err := strconv.Atoi(parts[2])
	if err != nil || epoch < 0 {
		return nil, ErrChallengeInvalid
	}
	expUnix, err := strconv.ParseInt(parts[3], 10, 64)
	if err != nil {
		return nil, ErrChallengeInvalid
	}
	expires := time.Unix(expUnix, 0)
	if !expires.After(a.currentTime()) {
		return nil, ErrChallengeInvalid
	}
	username, err := base64.RawURLEncoding.DecodeString(parts[4])
	if err != nil {
		return nil, ErrChallengeInvalid
	}
	return &LoginChallenge{
		UserID: userID, Username: string(username), DeviceEpoch: epoch, ExpiresAt: expires,
	}, nil
}

// CompleteLoginChallenge finishes a login from an unknown device: it checks
// the authenticator (or recovery) code and creates the session.
func (a *Auth) CompleteLoginChallenge(ctx context.Context, ch *LoginChallenge, code string) (*SessionData, error) {
	if ch == nil {
		return nil, ErrChallengeInvalid
	}
	var username string
	var disabled bool
	var epoch int
	var hasAuthenticator bool
	err := a.pool.QueryRow(ctx, `
		SELECT username, disabled, device_epoch,
		       EXISTS (SELECT 1 FROM user_authenticators WHERE user_id = $2 AND secret IS NOT NULL)
		FROM users WHERE id = $1`, ch.UserID, ch.UserID,
	).Scan(&username, &disabled, &epoch, &hasAuthenticator)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrChallengeInvalid
	}
	if err != nil {
		return nil, err
	}
	if username != ch.Username || disabled || epoch != ch.DeviceEpoch || !hasAuthenticator {
		return nil, ErrChallengeInvalid
	}
	if err := a.VerifySecondFactor(ctx, ch.UserID, code, a.currentTime()); err != nil {
		if errors.Is(err, ErrInvalidCode) {
			return nil, ErrInvalidCode
		}
		return nil, err
	}
	session, err := a.Sessions.CreateIfUnchanged(ctx, ch.UserID, epoch)
	if err != nil {
		if errors.Is(err, ErrSessionStale) {
			return nil, ErrChallengeInvalid
		}
		return nil, err
	}
	session.DeviceEpoch = epoch
	return session, nil
}
