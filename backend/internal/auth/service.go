// Package auth implements sign-up, sign-in, email verification, JWT issuing and
// the request middleware used by the rest of the API.
package auth

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"math/big"
	"net/mail"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/crypto/bcrypt"

	"github.com/danielliu30/dating-coach/backend/internal/account"
	"github.com/danielliu30/dating-coach/backend/internal/notify"
	"github.com/danielliu30/dating-coach/backend/internal/store/db"
)

// Sentinel errors the handler maps onto HTTP status codes.
var (
	ErrEmailTaken         = errors.New("email already registered")
	ErrInvalidCredentials = errors.New("invalid email or password")
	ErrInvalidInput       = errors.New("invalid input")
	ErrInvalidCode        = errors.New("invalid or expired verification code")
	ErrEmailNotVerified   = errors.New("email address is not verified")
	// ErrGoogleAuthDisabled is returned by SignInWithGoogle when no verifier is
	// configured, i.e. GOOGLE_CLIENT_ID is unset.
	ErrGoogleAuthDisabled = errors.New("google sign-in is not configured")
)

// NoPasswordHash is the password_hash stored for accounts created by an
// external identity provider (Google). It is not a bcrypt hash, so no password
// can ever match it, and SignIn refuses such accounts outright rather than
// handing the empty string to bcrypt.
const NoPasswordHash = ""

const (
	// VerificationCodeTTL is how long an emailed verification code stays valid.
	VerificationCodeTTL = 3 * time.Minute
	// maxVerificationAttempts is the number of wrong codes accepted before the
	// code is discarded and a new one has to be requested.
	maxVerificationAttempts = 3
	codeSpace               = 1000000 // 6-digit numeric codes
)

// Service holds the account business rules: it validates credentials, hashes
// passwords, mints sessions through the TokenIssuer and drives the email
// verification flow. Handler is its only caller.
type Service struct {
	pool           *pgxpool.Pool
	queries        *db.Queries
	issuer         *TokenIssuer
	notifier       notify.Notifier
	bcryptCost     int
	appURL         string
	codes          *VerificationCache
	resetCodes     *VerificationCache
	denylist       *Denylist
	deletions      DeletionPublisher
	sessionTTL     time.Duration
	verifyTokenTTL time.Duration
	refreshTTL     time.Duration
	google         GoogleTokenVerifier
	loginThrottle  *LoginThrottle
	reuseGrace     time.Duration
}

// defaultReuseGrace is how long after a refresh token is spent its
// re-presentation is treated as a concurrent-rotation artifact rather than
// theft. A client refreshing from parallel tabs or retried requests can only
// repeat the token it was given — only one exchange mints the replacement —
// so a replay inside the window is not evidence the token leaked.
const defaultReuseGrace = 30 * time.Second

// DeletionPublisher queues the row removal that follows a revoked account.
// Service depends on the interface so cmd/api owns the broker connection.
type DeletionPublisher interface {
	Publish(ctx context.Context, job account.Job) error
}

// NewService wires the service dependencies; called once from cmd/api. pool is
// needed for the one operation that spans statements, refresh-token rotation.
// sessionTTL is the lifetime of the access token issued at sign-in and is kept
// short, verifyTokenTTL that of the verify-scoped token issued at sign-up, and
// refreshTTL that of the refresh token clients trade in for new access tokens.
// codes holds the emailed verification codes and their failed-attempt counters.
// denylist is the record open chat sockets re-check, which deletion writes to so
// a live socket is closed at once rather than at its access token's expiry; it
// may be nil when no Redis is wired, in which case deletion skips that step.
func NewService(
	pool *pgxpool.Pool,
	queries *db.Queries,
	issuer *TokenIssuer,
	notifier notify.Notifier,
	bcryptCost int,
	appURL string,
	codes *VerificationCache,
	resetCodes *VerificationCache,
	denylist *Denylist,
	deletions DeletionPublisher,
	sessionTTL time.Duration,
	verifyTokenTTL time.Duration,
	refreshTTL time.Duration,
) *Service {
	return &Service{
		pool:           pool,
		queries:        queries,
		issuer:         issuer,
		notifier:       notifier,
		bcryptCost:     bcryptCost,
		appURL:         appURL,
		codes:          codes,
		resetCodes:     resetCodes,
		denylist:       denylist,
		deletions:      deletions,
		sessionTTL:     sessionTTL,
		verifyTokenTTL: verifyTokenTTL,
		refreshTTL:     refreshTTL,
		reuseGrace:     defaultReuseGrace,
	}
}

// SetGoogleVerifier enables SignInWithGoogle with the given verifier. Until it
// is called (or when called with nil) Google sign-in answers
// ErrGoogleAuthDisabled; password sign-in is unaffected either way.
func (s *Service) SetGoogleVerifier(v GoogleTokenVerifier) {
	s.google = v
}

// DeleteAccount marks userID's account deleted, so no new session can be handed
// out for it, and records the removal of its rows in the deletion outbox. Both
// happen in one statement, and it is the only failure a caller is told about:
// once it has committed, the deletion is certain, because the relay queues every
// recorded deletion whether or not this request manages to.
//
// The mark and the outbox row are what have to be atomic. A mark without the
// record is an account its owner can no longer use and nothing is going to
// delete; a record without the mark is an account that can mint one more token
// while it waits. Neither is reachable through a single statement: a broker or
// Redis that is down cannot separate them, and a database that is down leaves
// the account exactly as it was for the caller to retry.
//
// The steps that follow are optimisations, so they only log. Deleting the
// refresh tokens and revoking the sessions end the account's access in
// milliseconds rather than whenever the worker gets to the job; the mark alone
// already stops both, since a rotation reads the account row and a socket
// re-checks it, and the worker revokes before it deletes anything. The access
// token in the caller's hand keeps working until it expires, which is minutes
// away.
func (s *Service) DeleteAccount(ctx context.Context, userID uuid.UUID) error {
	rows, err := s.queries.RequestUserDeletion(ctx, userID)
	if err != nil {
		return fmt.Errorf("record account deletion: %w", err)
	}
	if rows == 0 {
		// The row is already gone, so there is nothing left to delete or revoke.
		return nil
	}
	if _, err := s.queries.RevokeUserRefreshTokens(ctx, userID); err != nil {
		slog.Error("revoke refresh tokens of a deleted account", "error", err, "user_id", userID)
	}
	if s.denylist != nil {
		if err := s.denylist.Revoke(ctx, userID); err != nil {
			slog.Error("revoke sessions of a deleted account", "error", err, "user_id", userID)
		}
	}
	if err := s.deletions.Publish(ctx, account.Job{UserID: userID.String()}); err != nil {
		slog.Warn("leaving a recorded deletion to the relay", "error", err, "user_id", userID)
		return nil
	}
	if _, err := s.queries.MarkDeletionPublished(ctx, userID); err != nil {
		slog.Error("mark a queued deletion published", "error", err, "user_id", userID)
	}
	return nil
}

// ErrRevocationUnavailable means a sign-out could not be made effective
// because the denylist is unreachable; the caller should retry.
var ErrRevocationUnavailable = errors.New("session revocation unavailable")

var ErrSessionRevoked = errors.New("session revoked")

// SignOutRequest names the session a sign-out comes from and when it happened.
type SignOutRequest struct {
	// IssuedAt is the presented access token's issue time.
	IssuedAt time.Time
	// RefreshToken is the signing-out session's refresh token, current or spent.
	RefreshToken string
	// TokenAge is how long the client had held the access token when the user
	// signed out, on the client's clock; negative for a token it obtained after.
	TokenAge *time.Duration
}

// SignOut ends userID's sessions on every device.
// The worker replays the Postgres cutoff after a Redis outage or flush.
//
// The cutoff is when the user signed out, not when the request lands, so one
// delayed past a fresh sign-in cannot end that session. It is placed on the
// server's clock as the access token's issue time plus req.TokenAge, which
// needs no agreement between the two clocks, and it is honoured only with the
// session's refresh token, whose whole family is ended regardless of when its
// tokens were issued. Without both, or for a time still ahead, it is now.
func (s *Service) SignOut(ctx context.Context, userID uuid.UUID, req SignOutRequest) error {
	at := time.Now()
	family := uuid.Nil
	if req.RefreshToken != "" && req.TokenAge != nil && !req.IssuedAt.IsZero() {
		row, err := s.queries.GetRefreshToken(ctx, hashRefreshToken(req.RefreshToken))
		switch {
		case err == nil && row.UserID == userID:
			family = row.FamilyID
			if signedOut := req.IssuedAt.Add(*req.TokenAge); signedOut.Before(at) {
				at = signedOut
			}
		case err != nil && !errors.Is(err, pgx.ErrNoRows):
			return fmt.Errorf("lookup refresh token: %w", err)
		}
	}
	// Match Postgres precision so replay preserves the cutoff exactly.
	at = at.Truncate(time.Microsecond)
	if family == uuid.Nil {
		if _, err := s.queries.RevokeUserRefreshTokens(ctx, userID); err != nil {
			return fmt.Errorf("revoke refresh tokens: %w", err)
		}
	} else if _, err := s.queries.RevokeUserRefreshTokensIssuedBy(ctx, db.RevokeUserRefreshTokensIssuedByParams{UserID: userID, Cutoff: at, FamilyID: family}); err != nil {
		return fmt.Errorf("revoke refresh tokens: %w", err)
	}
	if err := s.queries.RecordSessionRevocation(ctx, db.RecordSessionRevocationParams{ID: userID, RevokedAt: at}); err != nil {
		return fmt.Errorf("record session revocation: %w", err)
	}
	if s.denylist == nil {
		return ErrRevocationUnavailable
	}
	if err := s.denylist.RevokeSessionsAt(ctx, userID, at); err != nil {
		return fmt.Errorf("%w: %w", ErrRevocationUnavailable, err)
	}
	return nil
}

// SignUpInput is the decoded POST /auth/signup body.
type SignUpInput struct {
	Email       string `json:"email"`
	Password    string `json:"password"`
	DisplayName string `json:"display_name"`
	Role        string `json:"role"`
}

// Session is the sign-up/sign-in response: a bearer token plus the profile the
// clients render right away.
//
// RefreshToken is empty on responses that do not open a full session (sign-up,
// and verifying an address the caller does not hold a token for): only a caller
// given a session-scoped access token also gets the means to renew it.
type Session struct {
	Token        string  `json:"token"`
	RefreshToken string  `json:"refresh_token,omitempty"`
	ExpiresAt    string  `json:"expires_at"`
	User         Profile `json:"user"`
}

// Profile is the public view of a user row, also returned by GET /auth/me.
type Profile struct {
	ID              string   `json:"id"`
	Email           string   `json:"email"`
	DisplayName     string   `json:"display_name"`
	Role            string   `json:"role"`
	EmailVerified   bool     `json:"email_verified"`
	DatingStyles    []string `json:"dating_styles"`
	PhasesStrong    []string `json:"phases_strong"`
	PhasesWorkingOn []string `json:"phases_working_on"`
	// DatingPreferences is what the user is looking for, in their own words.
	DatingPreferences string `json:"dating_preferences"`
	// CoachingGoals are the coaching-brain pillars the user wants to improve
	// on; each message analysis scores them.
	CoachingGoals []string `json:"coaching_goals"`
	// CrewOptIn opts the user into peer accountability matching (crews).
	CrewOptIn bool `json:"crew_opt_in"`
}

// MaxDatingPreferencesLen caps users.dating_preferences; the ML analyzer
// accepts at most this many characters in its preferences field.
const MaxDatingPreferencesLen = 2000

// DatingStyles is the vocabulary of where a user meets people, as stored in
// users.dating_styles and accepted by PATCH /auth/me.
var DatingStyles = []string{
	"in_person", "tinder", "hinge", "bumble", "coffee_meets_bagel",
	"match", "okcupid", "feeld", "speed_dating", "friends_intro",
}

// DatingPhases is the vocabulary of stages in a dating flow, in the order they
// happen; each may be listed as a strength or as being worked on, not both.
var DatingPhases = []string{
	"opening", "first_messages", "building_rapport", "flirting",
	"asking_out", "first_date", "follow_up", "defining_relationship",
}

// CoachingGoals is the vocabulary of coaching-brain pillars a user can choose to
// improve on, as stored in users.coaching_goals. It mirrors the ML analyzer's
// PILLAR_KEYS, which rejects any other focus area.
var CoachingGoals = []string{"agency", "feedback", "support"}

// DatingProfileInput is the decoded PATCH /auth/me body. Nil CoachingGoals
// preserves saved goals; other lists and DatingPreferences replace stored values.
type DatingProfileInput struct {
	DatingStyles      []string `json:"dating_styles"`
	PhasesStrong      []string `json:"phases_strong"`
	PhasesWorkingOn   []string `json:"phases_working_on"`
	DatingPreferences string   `json:"dating_preferences"`
	CoachingGoals     []string `json:"coaching_goals"`
	// CrewOptIn is tri-state like CoachingGoals: nil preserves the stored
	// value, non-nil sets it.
	CrewOptIn *bool `json:"crew_opt_in"`
}

// profileOf projects a database row onto the API shape, keeping the password
// hash and verification token out of responses.
func profileOf(u db.User) Profile {
	return Profile{
		ID:                u.ID.String(),
		Email:             u.Email,
		DisplayName:       u.DisplayName,
		Role:              u.Role,
		EmailVerified:     u.EmailVerified,
		DatingStyles:      nonNil(u.DatingStyles),
		PhasesStrong:      nonNil(u.PhasesStrong),
		PhasesWorkingOn:   nonNil(u.PhasesWorkingOn),
		DatingPreferences: u.DatingPreferences,
		CoachingGoals:     nonNil(u.CoachingGoals),
		CrewOptIn:         u.CrewOptIn,
	}
}

// nonNil returns an empty slice in place of nil so lists serialise as [] rather
// than null.
func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// normaliseChoices lowercases and trims values, drops blanks and duplicates,
// and returns them in vocabulary order. It fails with ErrInvalidInput, naming
// field, when a value is not in the vocabulary.
func normaliseChoices(field string, values, vocabulary []string) ([]string, error) {
	chosen := make(map[string]bool, len(values))
	for _, v := range values {
		v = strings.ToLower(strings.TrimSpace(v))
		if v == "" {
			continue
		}
		if !slices.Contains(vocabulary, v) {
			return nil, fmt.Errorf("%w: %s contains unknown value %q", ErrInvalidInput, field, v)
		}
		chosen[v] = true
	}
	out := make([]string, 0, len(chosen))
	for _, v := range vocabulary {
		if chosen[v] {
			out = append(out, v)
		}
	}
	return out, nil
}

// UpdateDatingProfile validates in against the vocabularies and replaces the
// caller's dating styles, phases, preferences and coaching goals, returning the updated profile. A phase
// listed both as a strength and as being worked on is rejected with
// ErrInvalidInput rather than resolved silently.
func (s *Service) UpdateDatingProfile(ctx context.Context, principal Principal, in DatingProfileInput) (Profile, error) {
	styles, err := normaliseChoices("dating_styles", in.DatingStyles, DatingStyles)
	if err != nil {
		return Profile{}, err
	}
	strong, err := normaliseChoices("phases_strong", in.PhasesStrong, DatingPhases)
	if err != nil {
		return Profile{}, err
	}
	working, err := normaliseChoices("phases_working_on", in.PhasesWorkingOn, DatingPhases)
	if err != nil {
		return Profile{}, err
	}
	for _, p := range strong {
		if slices.Contains(working, p) {
			return Profile{}, fmt.Errorf("%w: phase %q cannot be both a strength and being worked on", ErrInvalidInput, p)
		}
	}
	goals, err := normaliseChoices("coaching_goals", in.CoachingGoals, CoachingGoals)
	if err != nil {
		return Profile{}, err
	}
	if in.CoachingGoals == nil {
		goals = nil
	}
	preferences := strings.TrimSpace(in.DatingPreferences)
	if utf8.RuneCountInString(preferences) > MaxDatingPreferencesLen {
		previous, err := s.queries.GetUserByID(ctx, principal.UserID)
		if err != nil {
			return Profile{}, fmt.Errorf("get existing dating profile: %w", err)
		}
		if preferences != strings.TrimSpace(previous.DatingPreferences) {
			return Profile{}, fmt.Errorf("%w: dating_preferences exceeds %d characters", ErrInvalidInput, MaxDatingPreferencesLen)
		}
	}
	user, err := s.queries.UpdateUserDatingProfile(ctx, db.UpdateUserDatingProfileParams{
		ID:                principal.UserID,
		DatingStyles:      styles,
		PhasesStrong:      strong,
		PhasesWorkingOn:   working,
		DatingPreferences: preferences,
		CoachingGoals:     goals,
		CrewOptIn:         in.CrewOptIn,
	})
	if err != nil {
		return Profile{}, fmt.Errorf("update dating profile: %w", err)
	}
	return profileOf(user), nil
}

const (
	// MinPasswordLen is the shortest password SignUp accepts, in characters.
	MinPasswordLen = 8
	// MaxPasswordLen is the longest password SignUp accepts, in bytes. It is
	// bcrypt's hard input limit: GenerateFromPassword fails above it.
	MaxPasswordLen = 72
)

// validatePassword reports whether password is acceptable for a new account.
// It returns an ErrInvalidInput-wrapped error when the password is shorter than
// MinPasswordLen characters, longer than MaxPasswordLen bytes, or made up entirely
// of whitespace; the password itself is never included in the error.
func validatePassword(password string) error {
	switch {
	case utf8.RuneCountInString(password) < MinPasswordLen:
		return fmt.Errorf("%w: password must be at least %d characters", ErrInvalidInput, MinPasswordLen)
	case len(password) > MaxPasswordLen:
		return fmt.Errorf("%w: password must be at most %d bytes", ErrInvalidInput, MaxPasswordLen)
	case strings.TrimSpace(password) == "":
		return fmt.Errorf("%w: password cannot be only whitespace", ErrInvalidInput)
	}
	return nil
}

// SignUp creates the account and returns a verify-scoped session: the token it
// carries reaches the /auth endpoints only, so a brand new account can finish
// verification but cannot touch coaching, chat or analysis until it trades the
// token in for a session-scoped one.
func (s *Service) SignUp(ctx context.Context, in SignUpInput) (Session, error) {
	email := strings.ToLower(strings.TrimSpace(in.Email))
	if _, err := mail.ParseAddress(email); err != nil {
		return Session{}, fmt.Errorf("%w: email is not valid", ErrInvalidInput)
	}
	if err := validatePassword(in.Password); err != nil {
		return Session{}, err
	}
	displayName := strings.TrimSpace(in.DisplayName)
	if err := validateIdentityLengths(email, displayName); err != nil {
		return Session{}, err
	}
	if displayName == "" {
		return Session{}, fmt.Errorf("%w: display_name is required", ErrInvalidInput)
	}
	role := in.Role
	if role == "" {
		role = RoleUser
	}
	if role != RoleUser && role != RoleCoach {
		return Session{}, fmt.Errorf("%w: role must be user or coach", ErrInvalidInput)
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(in.Password), s.bcryptCost)
	if err != nil {
		return Session{}, fmt.Errorf("hash password: %w", err)
	}

	code, err := randomCode()
	if err != nil {
		return Session{}, err
	}

	user, err := s.queries.CreateUser(ctx, db.CreateUserParams{
		Email:        email,
		PasswordHash: string(hash),
		DisplayName:  displayName,
		Role:         role,
	})
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return Session{}, ErrEmailTaken
		}
		return Session{}, fmt.Errorf("create user: %w", err)
	}

	// The row and the code have to exist together: a registered address with no
	// code cannot be verified and blocks every retry with ErrEmailTaken, so a
	// failed store takes the row back out and lets the caller sign up again.
	if err := s.issueVerificationCode(ctx, user, code); err != nil {
		if _, delErr := s.queries.DeleteUser(ctx, user.ID); delErr != nil {
			slog.Error("roll back sign-up after failed code store", "error", delErr, "user_id", user.ID)
		}
		return Session{}, fmt.Errorf("store verification code: %w", err)
	}

	jwtToken, expiresAt, err := s.issuer.Issue(user.ID, user.Email, user.Role, ScopeVerify, s.verifyTokenTTL)
	if err != nil {
		return Session{}, err
	}
	return Session{
		Token:     jwtToken,
		ExpiresAt: expiresAt.UTC().Format(time.RFC3339),
		User:      profileOf(user),
	}, nil
}

// GoogleSignInInput is the decoded POST /auth/google body. Role is only
// consulted when the token's address has no account yet.
type GoogleSignInInput struct {
	IDToken string `json:"id_token"`
	Role    string `json:"role"`
}

// SignInWithGoogle verifies a Google ID token and opens a session for the
// account owning its email address, creating that account when it does not
// exist. Google has already confirmed the address, so a new account is created
// verified (skipping the emailed code) with NoPasswordHash, and an existing
// unverified account has its password and existing sessions revoked. The role in
// `in` (user or coach, default user) applies to new accounts only; an existing
// account keeps its role, and a coach created this way still starts unapproved.
//
// Errors: ErrGoogleAuthDisabled when no verifier is configured,
// ErrInvalidGoogleToken (wrapped) for a token Google would not stand behind,
// ErrInvalidInput for an unknown role, ErrInvalidCredentials for an account
// pending deletion, and the verifier's own error when Google's keys could not
// be fetched.
func (s *Service) SignInWithGoogle(ctx context.Context, in GoogleSignInInput) (Session, error) {
	if s.google == nil {
		return Session{}, ErrGoogleAuthDisabled
	}
	role := in.Role
	if role == "" {
		role = RoleUser
	}
	if role != RoleUser && role != RoleCoach {
		return Session{}, fmt.Errorf("%w: role must be user or coach", ErrInvalidInput)
	}
	identity, err := s.google.Verify(ctx, in.IDToken)
	if err != nil {
		return Session{}, err
	}

	user, err := s.queries.GetUserByEmail(ctx, identity.Email)
	switch {
	case err == nil:
		user, err = s.claimGoogleUser(ctx, user.ID)
		if err != nil {
			return Session{}, err
		}
	case errors.Is(err, pgx.ErrNoRows):
		user, err = s.createGoogleUser(ctx, identity, role)
		if err != nil {
			return Session{}, err
		}
	default:
		return Session{}, fmt.Errorf("lookup user: %w", err)
	}

	session, err := s.openSession(ctx, s.queries, user, uuid.Nil)
	if err != nil {
		return Session{}, err
	}
	slog.Info("session issued", "user_id", user.ID, "reason", "google sign in",
		"expires_at", session.ExpiresAt)
	return session, nil
}

// createGoogleUser inserts the verified, password-less account for identity
// with the given role. The display name is Google's profile name, or the
// address's local part when Google supplied none. A unique-violation on the
// email (a first sign-in racing another, or a password sign-up) resolves to
// the row the other call made, marked verified if it was not, since Google has
// confirmed the address; a row that exists but is marked deleted is reported as
// ErrInvalidCredentials, matching SignIn.
func (s *Service) createGoogleUser(ctx context.Context, identity GoogleIdentity, role string) (db.User, error) {
	displayName := strings.TrimSpace(identity.Name)
	if displayName == "" {
		displayName, _, _ = strings.Cut(identity.Email, "@")
	}
	if err := validateIdentityLengths(identity.Email, displayName); err != nil {
		return db.User{}, err
	}
	user, err := s.queries.CreateVerifiedUser(ctx, db.CreateVerifiedUserParams{
		Email:        identity.Email,
		PasswordHash: NoPasswordHash,
		DisplayName:  displayName,
		Role:         role,
	})
	if err == nil {
		return user, nil
	}
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "23505" {
		return db.User{}, fmt.Errorf("create google user: %w", err)
	}
	user, err = s.queries.GetUserByEmail(ctx, identity.Email)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return db.User{}, ErrInvalidCredentials
		}
		return db.User{}, fmt.Errorf("lookup user: %w", err)
	}
	return s.claimGoogleUser(ctx, user.ID)
}

func (s *Service) claimGoogleUser(ctx context.Context, userID uuid.UUID) (db.User, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return db.User{}, fmt.Errorf("begin google claim: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := s.queries.WithTx(tx)
	user, err := q.LockUserForRefresh(ctx, userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return db.User{}, ErrInvalidCredentials
	}
	if err != nil {
		return db.User{}, fmt.Errorf("lock google account: %w", err)
	}
	if user.EmailVerified {
		return user, nil
	}
	at := time.Now().Truncate(time.Microsecond)
	if _, err := tx.Exec(ctx, "UPDATE users SET password_hash = $2 WHERE id = $1", userID, NoPasswordHash); err != nil {
		return db.User{}, fmt.Errorf("clear unverified password: %w", err)
	}
	if err := q.RecordSessionRevocation(ctx, db.RecordSessionRevocationParams{ID: userID, RevokedAt: at}); err != nil {
		return db.User{}, fmt.Errorf("record google claim revocation: %w", err)
	}
	if _, err := q.RevokeUserRefreshTokens(ctx, userID); err != nil {
		return db.User{}, fmt.Errorf("revoke unverified refresh tokens: %w", err)
	}
	user, err = q.VerifyUserEmail(ctx, userID)
	if err != nil {
		return db.User{}, fmt.Errorf("mark google account verified: %w", err)
	}
	if s.denylist != nil {
		if err := s.denylist.RevokeSessionsAt(ctx, userID, at); err != nil {
			return db.User{}, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return db.User{}, fmt.Errorf("commit google claim: %w", err)
	}
	return user, nil
}

func (s *Service) SetLoginThrottle(throttle *LoginThrottle) {
	s.loginThrottle = throttle
}

// SetRefreshReuseGrace overrides the window in which a spent refresh token's
// re-presentation is answered with a plain invalid rather than the family
// revocation reserved for theft. Zero restores the strict behaviour: every
// replay revokes.
func (s *Service) SetRefreshReuseGrace(grace time.Duration) {
	s.reuseGrace = grace
}

// SignIn verifies the password and opens a session. Unknown emails, wrong
// passwords and accounts that have no password at all (NoPasswordHash, i.e.
// created through Google) return ErrInvalidCredentials; an unverified account
// returns ErrEmailNotVerified, only after the password has been checked.
//
// An account awaiting the deletion worker is indistinguishable from an unknown
// one: the lookup skips rows marked deleted, so no session is ever minted for
// an account whose data is on its way out, however long the removal takes.
func (s *Service) SignIn(ctx context.Context, email, password string) (Session, error) {
	var reservation string
	if s.loginThrottle != nil {
		var err error
		reservation, err = s.loginThrottle.reserve(ctx, email)
		if err != nil {
			return Session{}, err
		}
	}
	session, err := s.signIn(ctx, email, password)
	if s.loginThrottle != nil {
		var throttleErr error
		if err == nil {
			throttleErr = s.loginThrottle.clear(ctx, email)
		} else if !errors.Is(err, ErrInvalidCredentials) {
			throttleErr = s.loginThrottle.release(ctx, email, reservation)
		}
		if throttleErr != nil {
			return Session{}, throttleErr
		}
	}
	return session, err
}

func (s *Service) signIn(ctx context.Context, email, password string) (Session, error) {
	user, err := s.queries.GetUserByEmail(ctx, strings.ToLower(strings.TrimSpace(email)))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Session{}, ErrInvalidCredentials
		}
		return Session{}, fmt.Errorf("lookup user: %w", err)
	}
	if user.PasswordHash == NoPasswordHash {
		return Session{}, ErrInvalidCredentials
	}
	if err := bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(password)); err != nil {
		return Session{}, ErrInvalidCredentials
	}
	if !user.EmailVerified {
		return Session{}, ErrEmailNotVerified
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Session{}, fmt.Errorf("begin sign in: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := s.queries.WithTx(tx)
	locked, err := q.LockUserForRefresh(ctx, user.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return Session{}, ErrInvalidCredentials
	}
	if err != nil {
		return Session{}, fmt.Errorf("lock sign-in account: %w", err)
	}
	if locked.PasswordHash != user.PasswordHash {
		return Session{}, ErrInvalidCredentials
	}
	session, err := s.openSession(ctx, q, locked, uuid.Nil)
	if err != nil {
		return Session{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Session{}, fmt.Errorf("commit sign in: %w", err)
	}
	slog.Info("session issued", "user_id", user.ID, "reason", "sign in",
		"expires_at", session.ExpiresAt)
	return session, nil
}

// VerifyEmail checks the emailed code for email, marks the address confirmed
// and returns the updated profile. A wrong code counts as a failed attempt and
// the code is discarded after maxVerificationAttempts of them; an unknown
// address, a missing or expired code and a wrong code all return
// ErrInvalidCode. An already verified address requires its own valid bearer.
//
// The code is only removed once the account row has been updated, so a database
// failure leaves it in place for the caller to retry with the same code.
//
// bearer is the caller's current JWT, or "" when the request is
// unauthenticated. When it is the verify-scoped token this very account was
// given at sign-up, the returned Session also carries a session-scoped access
// token and a refresh token, so the caller leaves verification with credentials
// that reach the private API instead of one every private route rejects. A
// bearer belonging to another account, an expired one, or none at all can
// confirm an unverified address with its code, but yields no profile or session.
func (s *Service) VerifyEmail(ctx context.Context, email, code, bearer string) (Session, error) {
	user, err := s.queries.GetUserByEmail(ctx, strings.ToLower(strings.TrimSpace(email)))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Session{}, ErrInvalidCode
		}
		return Session{}, fmt.Errorf("lookup user: %w", err)
	}
	alreadyVerified := user.EmailVerified
	if !alreadyVerified {
		userID := user.ID.String()
		stored, _, err := s.codes.Get(ctx, userID)
		if err != nil {
			return Session{}, fmt.Errorf("read verification code: %w", err)
		}
		if stored == "" || stored != strings.TrimSpace(code) {
			if err := s.recordFailedAttempt(ctx, userID); err != nil {
				return Session{}, err
			}
			return Session{}, ErrInvalidCode
		}
		user, err = s.queries.VerifyUserEmail(ctx, user.ID)
		if err != nil {
			return Session{}, fmt.Errorf("verify email: %w", err)
		}
		if err := s.codes.Invalidate(ctx, userID); err != nil {
			slog.Error("discard consumed verification code", "error", err, "user_id", user.ID)
		}
	}
	owns, err := s.ownsBearer(ctx, user.ID, bearer)
	if err != nil {
		return Session{}, err
	}
	if !owns {
		if alreadyVerified {
			return Session{}, ErrInvalidCode
		}
		return Session{}, nil
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Session{}, fmt.Errorf("begin verification: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := s.queries.WithTx(tx)
	user, err = q.LockUserForRefresh(ctx, user.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return Session{}, ErrSessionRevoked
	}
	if err != nil {
		return Session{}, fmt.Errorf("lock verification user: %w", err)
	}
	claims, err := s.issuer.Parse(bearer)
	if err != nil {
		return Session{}, ErrSessionRevoked
	}
	if user.SessionsRevokedAt != nil && (claims.IssuedAt == nil || !claims.IssuedAt.After(*user.SessionsRevokedAt)) {
		return Session{}, ErrSessionRevoked
	}
	session, err := s.openSession(ctx, q, user, uuid.Nil)
	if err != nil {
		return Session{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Session{}, fmt.Errorf("commit verification: %w", err)
	}
	slog.Info("session issued", "user_id", user.ID, "reason", "verify email",
		"expires_at", session.ExpiresAt)
	return session, nil
}

// recordFailedAttempt counts one wrong code for userID and discards the code
// once maxVerificationAttempts is reached, so the caller has to request a new
// one. The returned error is a Redis failure, not a verdict on the code.
func (s *Service) recordFailedAttempt(ctx context.Context, userID string) error {
	count, err := s.codes.IncrementAttempts(ctx, userID)
	if err != nil {
		return fmt.Errorf("increment verification attempts: %w", err)
	}
	if count >= maxVerificationAttempts {
		if err := s.codes.Invalidate(ctx, userID); err != nil {
			return fmt.Errorf("invalidate verification code after %d attempts: %w", count, err)
		}
	}
	return nil
}

// ownsBearer reports whether bearer is a currently valid, unrevoked token for
// userID. This route sits outside Middleware, so it applies the same
// revocation check itself; a Redis failure is returned so callers fail closed.
func (s *Service) ownsBearer(ctx context.Context, userID uuid.UUID, bearer string) (bool, error) {
	if bearer == "" {
		return false, nil
	}
	claims, err := s.issuer.Parse(bearer)
	if err != nil {
		return false, nil
	}
	subject, err := claims.UserID()
	if err != nil || subject != userID {
		return false, nil
	}
	if s.denylist == nil {
		return true, nil
	}
	since, err := s.denylist.RevokedSince(ctx, userID)
	if err != nil {
		return false, err
	}
	var issuedAt time.Time
	if claims.IssuedAt != nil {
		issuedAt = claims.IssuedAt.Time
	}
	if !since.IsZero() && !issuedAt.After(since) {
		return false, ErrSessionRevoked
	}
	return true, nil
}

// ResendVerification issues a fresh code outside the per-account cooldown.
// It succeeds for unknown, verified and cooling-down addresses alike.
func (s *Service) ResendVerification(ctx context.Context, email string) error {
	user, err := s.queries.GetUserByEmail(ctx, strings.ToLower(strings.TrimSpace(email)))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil // Do not leak which emails exist.
		}
		return fmt.Errorf("lookup user: %w", err)
	}
	if user.EmailVerified {
		return nil
	}
	code, err := randomCode()
	if err != nil {
		return err
	}
	return s.issueVerificationCode(ctx, user, code)
}

func (s *Service) issueVerificationCode(ctx context.Context, user db.User, code string) error {
	allowed, err := s.codes.AllowSend(ctx, user.ID.String())
	if err != nil {
		return fmt.Errorf("claim verification cooldown: %w", err)
	}
	if !allowed {
		return nil
	}
	if err := s.codes.Store(ctx, user.ID.String(), code); err != nil {
		return fmt.Errorf("store verification code: %w", err)
	}
	s.sendVerificationEmail(ctx, user.Email, code)
	return nil
}

// Profile reloads the authenticated caller from the database, so clients see
// changes made since the token was issued.
func (s *Service) Profile(ctx context.Context, principal Principal) (Profile, error) {
	user, err := s.queries.GetUserByID(ctx, principal.UserID)
	if err != nil {
		return Profile{}, fmt.Errorf("get user: %w", err)
	}
	return profileOf(user), nil
}

// sendVerificationEmail delivers the code to the address. A delivery failure is
// logged, not returned: sign-up itself already succeeded.
func (s *Service) sendVerificationEmail(ctx context.Context, email, code string) {
	body := fmt.Sprintf("Welcome to Dating Coach!\n\nYour verification code is: %s\n\nThis code expires in %d minutes and is discarded after %d wrong attempts.",
		code, int(VerificationCodeTTL.Minutes()), maxVerificationAttempts)
	if err := s.notifier.Email(ctx, email, "Verify your Dating Coach email", body); err != nil {
		slog.Error("send verification email", "error", err, "email", email)
	}
}

// randomToken returns a 256-bit hex string used as a refresh token.
func randomToken() (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("generate token: %w", err)
	}
	return hex.EncodeToString(buf), nil
}

// randomCode returns a uniformly random, zero-padded 6-digit verification code.
func randomCode() (string, error) {
	n, err := rand.Int(rand.Reader, big.NewInt(codeSpace))
	if err != nil {
		return "", fmt.Errorf("generate code: %w", err)
	}
	return fmt.Sprintf("%06d", n.Int64()), nil
}
