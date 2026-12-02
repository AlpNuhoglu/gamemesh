package player

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/alpnuhoglu/gamemesh/pkg/auth"
	"github.com/alpnuhoglu/gamemesh/pkg/events"
)

// ErrInvalidCredentials is returned on any login failure. It is deliberately
// identical for "no such user" and "wrong password" to prevent user
// enumeration.
var ErrInvalidCredentials = errors.New("invalid credentials")

// Service implements player business logic on top of the repository and
// session store (service layer pattern; dependencies injected via the
// constructor).
type Service struct {
	repo     Repository
	sessions SessionStore
	tokens   *auth.TokenManager
	log      *zap.Logger

	// guestTTL is the lifetime of a guest's token; zero means guest accounts
	// are off (see WithGuests).
	guestTTL time.Duration
	// renames limits name changes per account; nil means no limit (see
	// WithRenameLimit).
	renames RenameLimiter
	// now and guestName are replaced in tests.
	now       func() time.Time
	guestName func() (string, error)
}

// NewService wires the service's dependencies.
func NewService(repo Repository, sessions SessionStore, tokens *auth.TokenManager, log *zap.Logger, opts ...Option) *Service {
	s := &Service{
		repo: repo, sessions: sessions, tokens: tokens, log: log,
		now: time.Now, guestName: newGuestName,
	}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// RegisterInput is validated at the handler; the service trusts its shape but
// still owns hashing and uniqueness handling.
type RegisterInput struct {
	Username string
	Email    string
	Password string
}

// Register creates a player with default stats and a bcrypt-hashed password.
//
// A registered name is a name a person chose, and registration is open, so
// the blocklist, the reserved names and the case-insensitive uniqueness of
// chosen names apply here too: otherwise whoever was refused a name on a
// rename would register it instead. The shape stays registration's own (3 to
// 32, the handler's binding).
func (s *Service) Register(ctx context.Context, in RegisterInput) (*Player, error) {
	if err := checkNameAllowed(in.Username); err != nil {
		return nil, err
	}
	if err := s.nameIsFree(ctx, in.Username, uuid.Nil); err != nil {
		return nil, err
	}
	hash, err := auth.HashPassword(in.Password)
	if err != nil {
		return nil, err
	}
	p := &Player{
		Username:     in.Username,
		Email:        in.Email,
		PasswordHash: hash,
		Stats:        &Stats{Rank: 1000},
	}
	// Assign the ID up front (the model's BeforeCreate also would) so the event
	// payload can reference it before the INSERT round-trip.
	if p.ID == uuid.Nil {
		p.ID = uuid.New()
	}
	e, err := events.New(events.TypePlayerRegistered, events.PlayerRegisteredPayload{
		PlayerID: p.ID.String(),
		Username: p.Username,
		Email:    p.Email,
	})
	if err != nil {
		return nil, err
	}
	// Business row + outbox event commit atomically: the PlayerRegistered event
	// can never be lost once registration succeeds (no dual-write).
	if err := s.repo.CreateWithOutbox(ctx, p, e, events.TopicPlayer); err != nil {
		return nil, err
	}
	s.log.Info("player registered", zap.String("player_id", p.ID.String()), zap.String("username", p.Username))
	return p, nil
}

// Login verifies credentials, issues a JWT and caches the session in Redis so
// it can be revoked before natural expiry.
//
// A guest account logs in here too, with its generated name and secret; that
// is how it renews its token. What it gets back is again a guest's token:
// the short lifetime and the guest claim follow the account, not the route.
// With guest accounts off, a guest account cannot log in.
//
// The identifier is a username, an e-mail address or a player id. A guest
// renews by its id: its name can change, and a renewal that named the account
// by a name it no longer has would be refused, which the client could only
// read as "the account is gone".
func (s *Service) Login(ctx context.Context, identifier, password string) (*Session, error) {
	p, err := s.findForLogin(ctx, identifier)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return nil, ErrInvalidCredentials
		}
		return nil, err
	}
	if !auth.CheckPassword(p.PasswordHash, password) {
		return nil, ErrInvalidCredentials
	}
	if p.IsGuest {
		if s.guestTTL <= 0 {
			return nil, ErrInvalidCredentials
		}
		s.cheapenGuestHash(ctx, p, password)
		return s.guestSession(ctx, p, true)
	}

	issued, err := s.tokens.Issue(p.ID, p.Username)
	if err != nil {
		return nil, err
	}
	if err := s.sessions.Save(ctx, issued.JTI, p.ID.String(), s.tokens.Expiry()); err != nil {
		// Session caching is best-effort: a Redis blip must not block logins.
		s.log.Warn("failed to cache session", zap.Error(err), zap.String("player_id", p.ID.String()))
	}
	s.log.Info("player logged in", zap.String("player_id", p.ID.String()))
	return &Session{Token: issued.Token, ExpiresAt: issued.ExpiresAt, Player: p}, nil
}

// findForLogin is the account an identifier names, or ErrNotFound.
//
// A player id is accepted in its canonical form only: 36 characters, with
// the hyphens. A string of that form cannot be a username (longer than a
// username may be, and a username has no hyphen) nor an e-mail address (no
// "@"), so it names an account by id and nothing else; no account can be
// reached, or hidden, by registering a name that looks like someone's id.
// The other spellings uuid.Parse accepts are not ids here: 32 hex digits
// without hyphens is a possible username.
func (s *Service) findForLogin(ctx context.Context, identifier string) (*Player, error) {
	if len(identifier) == canonicalUUIDLen {
		if id, err := uuid.Parse(identifier); err == nil {
			return s.repo.GetByID(ctx, id)
		}
	}
	p, err := s.repo.GetByUsername(ctx, identifier)
	if errors.Is(err, ErrNotFound) {
		p, err = s.repo.GetByEmail(ctx, identifier)
	}
	return p, err
}

// canonicalUUIDLen is the length of "xxxxxxxx-xxxx-xxxx-xxxx-xxxxxxxxxxxx".
const canonicalUUIDLen = 36

// Logout revokes the session for the given JTI.
// Logout revokes the session and announces it so open WebSocket connections
// opened with it are closed at once. The revocation is the Redis delete; if
// the announcement fails, the WebSocket service's periodic session sweep
// still closes those connections, so the logout itself succeeds.
func (s *Service) Logout(ctx context.Context, jti string) error {
	if err := s.sessions.Delete(ctx, jti); err != nil {
		return err
	}
	s.announceRevoked(ctx, jti)
	return nil
}

// announceRevoked tells the WebSocket service to close the connections
// opened with the session now. Best effort: its periodic session sweep closes
// them within seconds anyway.
func (s *Service) announceRevoked(ctx context.Context, jti string) {
	e, err := events.New(events.TypeSessionRevoked, events.SessionRevokedPayload{JTI: jti})
	if err == nil {
		err = s.repo.PublishEvent(ctx, e, events.TopicPlayer)
	}
	if err != nil {
		s.log.Warn("failed to announce session revocation", zap.Error(err))
	}
}

// DeleteAccount deletes the player for good: the row with its stats, every
// session, and (through the PlayerDeleted event, written in the row's own
// transaction) its entries on the leaderboards.
//
// The sessions are revoked even when the row is already gone, and a failure
// to revoke is returned: an attempt that deleted the row and then lost Redis
// is finished by repeating it, which answers ErrNotFound once the sessions
// are gone too.
func (s *Service) DeleteAccount(ctx context.Context, id uuid.UUID) error {
	e, err := deletedEvent(id)
	if err != nil {
		return err
	}
	deleteErr := s.repo.DeleteWithOutbox(ctx, id, e, events.TopicPlayer)
	if deleteErr != nil && !errors.Is(deleteErr, ErrNotFound) {
		return deleteErr
	}
	if err := s.revokeAll(ctx, id); err != nil {
		return err
	}
	if deleteErr != nil {
		return deleteErr
	}
	s.log.Info("account deleted", zap.String("player_id", id.String()))
	return nil
}

func deletedEvent(id uuid.UUID) (events.Event, error) {
	return events.New(events.TypePlayerDeleted, events.PlayerDeletedPayload{PlayerID: id.String()})
}

// revokeAll ends every session of the player.
func (s *Service) revokeAll(ctx context.Context, id uuid.UUID) error {
	jtis, err := s.sessions.DeleteAll(ctx, id.String())
	if err != nil {
		return err
	}
	for _, jti := range jtis {
		s.announceRevoked(ctx, jti)
	}
	return nil
}

// GetProfile fetches a player with stats.
func (s *Service) GetProfile(ctx context.Context, id uuid.UUID) (*Player, error) {
	return s.repo.GetByID(ctx, id)
}

// UpdateInput carries optional profile changes.
type UpdateInput struct {
	Username *string
	Email    *string
}

// UpdateProfile applies partial updates to a player's own profile.
//
// A new username follows the rules for chosen names (namepolicy.go), must
// not be another player's in any letter case, and counts against the
// account's name changes of the hour. Only a change that happens counts: a
// refused name does not, and neither does a request that changes nothing
// (the name the player already has, or no field at all), which is answered
// with the profile as it is; nothing is written and no event is sent.
func (s *Service) UpdateProfile(ctx context.Context, id uuid.UUID, in UpdateInput) (*Player, error) {
	p, err := s.repo.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	// A guest may change its name and nothing else. It has no e-mail address
	// (the one in its row is a placeholder) and cannot give itself one: a
	// request that carries one is refused whole, even if it also carries a
	// name. The row decides who is a guest, whatever the caller's token says.
	if p.IsGuest && in.Email != nil {
		return nil, ErrGuestProfile
	}
	rename := in.Username != nil && *in.Username != p.Username
	readdress := in.Email != nil && *in.Email != p.Email
	if !rename && !readdress {
		return p, nil
	}
	// The row is changed on a copy: a refused change leaves p as it was read.
	updated := *p
	if rename {
		if err := checkChosenName(*in.Username); err != nil {
			return nil, err
		}
		if err := s.nameIsFree(ctx, *in.Username, p.ID); err != nil {
			return nil, err
		}
		updated.Username = *in.Username
	}
	if readdress {
		updated.Email = *in.Email
	}
	payload := events.PlayerUpdatedPayload{PlayerID: updated.ID.String(), Username: updated.Username}
	if !updated.IsGuest {
		payload.Email = updated.Email // a guest has none; its placeholder is not announced
	}
	e, err := events.New(events.TypePlayerUpdated, payload)
	if err != nil {
		return nil, err
	}
	// The change is counted last, when nothing but the write can still
	// refuse it, and uncounted if the write does.
	ticket := ""
	if rename && s.renames != nil {
		var ok bool
		ticket, ok, err = s.renames.Take(ctx, p.ID.String(), s.now())
		if err != nil {
			s.log.Warn("failed to count a name change", zap.Error(err), zap.String("player_id", p.ID.String()))
			return nil, ErrRenameUnavailable
		}
		if !ok {
			return nil, ErrRenameLimit
		}
	}
	if err := s.repo.UpdateWithOutbox(ctx, &updated, e, events.TopicPlayer); err != nil {
		if ticket != "" {
			if backErr := s.renames.GiveBack(ctx, p.ID.String(), ticket); backErr != nil {
				// The player is one change short for an hour.
				s.log.Warn("failed to uncount a name change that did not happen", zap.Error(backErr), zap.String("player_id", p.ID.String()))
			}
		}
		return nil, err
	}
	if rename {
		s.log.Info("player renamed", zap.String("player_id", p.ID.String()), zap.String("username", updated.Username))
	}
	return &updated, nil
}

// nameIsFree answers ErrDuplicate when another player has the name in any
// letter case. A player's own name does not stand in their way: changing
// only its case is a rename like any other.
func (s *Service) nameIsFree(ctx context.Context, name string, self uuid.UUID) error {
	taken, err := s.repo.UsernameTaken(ctx, name, self)
	if err != nil {
		return err
	}
	if taken {
		return ErrDuplicate
	}
	return nil
}
