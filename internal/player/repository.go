package player

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"gorm.io/gorm"

	"github.com/alpnuhoglu/gamemesh/internal/outbox"
	"github.com/alpnuhoglu/gamemesh/pkg/events"
)

// Domain errors. The service layer maps these to HTTP statuses; the
// repository never leaks driver-specific errors upward.
var (
	ErrNotFound  = errors.New("player not found")
	ErrDuplicate = errors.New("username or email already taken")
)

// Repository abstracts player persistence (repository pattern). The GORM
// implementation below is the only one in production; tests substitute mocks.
//
// The *WithOutbox methods are the transactional-outbox write path: they perform
// the business write AND insert the domain event into outbox_events inside a
// single Postgres transaction, so the event can never be lost once the write
// commits (and is never visible before it commits). The plain Create/Update are
// retained for callers that do not emit events.
type Repository interface {
	Create(ctx context.Context, p *Player) error
	CreateWithOutbox(ctx context.Context, p *Player, e events.Event, topic string) error
	GetByID(ctx context.Context, id uuid.UUID) (*Player, error)
	GetByUsername(ctx context.Context, username string) (*Player, error)
	GetByEmail(ctx context.Context, email string) (*Player, error)
	// UsernameTaken reports whether a player other than except has this
	// username in any letter case ("SwiftFox" takes "swiftfox" too).
	UsernameTaken(ctx context.Context, username string, except uuid.UUID) (bool, error)
	Update(ctx context.Context, p *Player) error
	UpdateWithOutbox(ctx context.Context, p *Player, e events.Event, topic string) error
	// PublishEvent writes an event to the outbox on its own, for events with no
	// accompanying row change (a logout).
	PublishEvent(ctx context.Context, e events.Event, topic string) error
	// TouchLastSeen records that the player took a token at the given time.
	TouchLastSeen(ctx context.Context, id uuid.UUID, at time.Time) error
	// ReplaceGuestSecretHash stores a new hash of a guest's secret in place
	// of the given one. It changes nothing unless the row is a guest's and
	// still holds oldHash, and that is not an error.
	ReplaceGuestSecretHash(ctx context.Context, id uuid.UUID, oldHash, newHash string) error
	// DeleteWithOutbox deletes the player, stats included, and writes the
	// event in the same transaction. ErrNotFound if there is no such player.
	DeleteWithOutbox(ctx context.Context, id uuid.UUID, e events.Event, topic string) error
	// DeleteSwept deletes at most limit accounts that rule selects as of
	// cutoff, oldest first, and writes event(id) to the outbox for each, all
	// in one transaction. It returns the ids it deleted. A limit of zero or
	// less deletes nothing.
	DeleteSwept(ctx context.Context, rule SweepRule, cutoff time.Time, limit int, topic string, event func(uuid.UUID) (events.Event, error)) ([]uuid.UUID, error)
}

// SweepRule names a set of accounts the sweep may delete. The rule is a
// fixed predicate in the repository, never a caller's condition: what the
// sweep can reach is readable in one place.
type SweepRule int

const (
	// SweepInactiveGuests selects guest accounts whose last token was taken before
	// the cutoff.
	SweepInactiveGuests SweepRule = iota + 1
	// SweepBenchAccounts selects accounts latencybench registered and left behind,
	// created before the cutoff. Both conditions of its own clean-up apply:
	// the e-mail is under latencybench.invalid (a reserved TLD, RFC 2606, so
	// no real player has one) and the username starts with "bench".
	SweepBenchAccounts
)

// sweepPredicates are the WHERE clauses of the rules; $1 is the cutoff.
var sweepPredicates = map[SweepRule]string{
	SweepInactiveGuests: `is_guest AND COALESCE(last_seen_at, created_at) < ?`,
	SweepBenchAccounts:  `NOT is_guest AND email LIKE '%@latencybench.invalid' AND username LIKE 'bench%' AND created_at < ?`,
}

type gormRepository struct {
	db  *gorm.DB
	out *outbox.Publisher
}

// NewRepository returns the PostgreSQL-backed repository. out may be nil for
// callers (e.g. tests) that never use the *WithOutbox methods.
func NewRepository(db *gorm.DB, out *outbox.Publisher) Repository {
	return &gormRepository{db: db, out: out}
}

func (r *gormRepository) Create(ctx context.Context, p *Player) error {
	return translate(r.db.WithContext(ctx).Create(p).Error)
}

// CreateWithOutbox inserts the player (and cascaded stats) and the outbox row in
// one transaction. The outbox.Publisher is rebound to the tx handle so its
// insert joins this transaction — if either write fails, both roll back.
func (r *gormRepository) CreateWithOutbox(ctx context.Context, p *Player, e events.Event, topic string) error {
	return translate(r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(p).Error; err != nil {
			return err
		}
		return r.out.WithTx(tx).Publish(ctx, topic, e)
	}))
}

// UpdateWithOutbox writes the player's profile and inserts the outbox row in
// one transaction. ErrNotFound if the row is gone.
//
// The profile is the username and the e-mail address, and those two columns
// are all it writes. It used to save the whole row as the caller had read
// it, which put back whatever had changed in between: a secret's hash that a
// login had just rewritten, the time of the last token. A rename has no
// business with either.
func (r *gormRepository) UpdateWithOutbox(ctx context.Context, p *Player, e events.Event, topic string) error {
	return translate(r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		res := tx.Model(p).Select("username", "email").Updates(p)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return gorm.ErrRecordNotFound
		}
		return r.out.WithTx(tx).Publish(ctx, topic, e)
	}))
}

func (r *gormRepository) PublishEvent(ctx context.Context, e events.Event, topic string) error {
	return r.out.Publish(ctx, topic, e)
}

func (r *gormRepository) GetByID(ctx context.Context, id uuid.UUID) (*Player, error) {
	var p Player
	err := r.db.WithContext(ctx).Preload("Stats").First(&p, "id = ?", id).Error
	if err != nil {
		return nil, translate(err)
	}
	return &p, nil
}

func (r *gormRepository) GetByUsername(ctx context.Context, username string) (*Player, error) {
	var p Player
	err := r.db.WithContext(ctx).Preload("Stats").First(&p, "username = ?", username).Error
	if err != nil {
		return nil, translate(err)
	}
	return &p, nil
}

func (r *gormRepository) GetByEmail(ctx context.Context, email string) (*Player, error) {
	var p Player
	err := r.db.WithContext(ctx).Preload("Stats").First(&p, "email = ?", email).Error
	if err != nil {
		return nil, translate(err)
	}
	return &p, nil
}

// UsernameTaken compares in lower case. Usernames are ASCII letters and
// digits, so lower() does the same in every database locale.
//
// This is a check before the write, not a constraint: the unique constraint
// on the column is case-sensitive, and two requests at the same moment can
// both pass here and take "SwiftFox" and "swiftfox". A unique index on
// lower(username) would close that, but creating it fails if the table
// already holds two such names, which cannot be known for production without
// looking into its database (design document, section 11). No index serves
// the comparison either; it reads the table, which is small.
func (r *gormRepository) UsernameTaken(ctx context.Context, username string, except uuid.UUID) (bool, error) {
	var n int64
	err := r.db.WithContext(ctx).Model(&Player{}).
		Where("lower(username) = lower(?) AND id <> ?", username, except).
		Limit(1).Count(&n).Error
	return n > 0, translate(err)
}

// TouchLastSeen sets last_seen_at alone: it is not a profile change, so
// updated_at stays what it was.
func (r *gormRepository) TouchLastSeen(ctx context.Context, id uuid.UUID, at time.Time) error {
	res := r.db.WithContext(ctx).Model(&Player{}).Where("id = ?", id).UpdateColumn("last_seen_at", at)
	if res.Error != nil {
		return translate(res.Error)
	}
	if res.RowsAffected == 0 {
		return ErrNotFound
	}
	return nil
}

// ReplaceGuestSecretHash is a compare-and-set on password_hash. The two
// conditions are the safety of the one place that writes a hash outside
// registration: "is_guest" means a registered player's password hash can
// never be replaced through it, and "password_hash = old" means the hash that
// is replaced is the one the caller verified the secret against. Like
// TouchLastSeen it is not a profile change, so updated_at stays.
func (r *gormRepository) ReplaceGuestSecretHash(ctx context.Context, id uuid.UUID, oldHash, newHash string) error {
	return translate(r.db.WithContext(ctx).Model(&Player{}).
		Where("id = ? AND is_guest AND password_hash = ?", id, oldHash).
		UpdateColumn("password_hash", newHash).Error)
}

func (r *gormRepository) DeleteWithOutbox(ctx context.Context, id uuid.UUID, e events.Event, topic string) error {
	return translate(r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// player_stats goes with the row: its foreign key cascades.
		res := tx.Where("id = ?", id).Delete(&Player{})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return gorm.ErrRecordNotFound
		}
		return r.out.WithTx(tx).Publish(ctx, topic, e)
	}))
}

// DeleteSwept selects and deletes in one statement, so an account is judged
// by the rule at the moment it is deleted (a guest who renews between a
// separate select and delete would otherwise lose the account), and the
// LIMIT is in the statement itself. SKIP LOCKED lets two replicas sweep at
// once without waiting on each other's rows.
func (r *gormRepository) DeleteSwept(ctx context.Context, rule SweepRule, cutoff time.Time, limit int, topic string, event func(uuid.UUID) (events.Event, error)) ([]uuid.UUID, error) {
	predicate, ok := sweepPredicates[rule]
	if !ok {
		return nil, fmt.Errorf("unknown sweep rule %d", rule)
	}
	if limit <= 0 {
		return nil, nil
	}
	var ids []uuid.UUID
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		query := `DELETE FROM players WHERE id IN (
			SELECT id FROM players WHERE ` + predicate + `
			ORDER BY created_at LIMIT ? FOR UPDATE SKIP LOCKED
		) RETURNING id`
		if err := tx.Raw(query, cutoff, limit).Scan(&ids).Error; err != nil {
			return err
		}
		for _, id := range ids {
			e, err := event(id)
			if err != nil {
				return err
			}
			if err := r.out.WithTx(tx).Publish(ctx, topic, e); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, translate(err)
	}
	return ids, nil
}

func (r *gormRepository) Update(ctx context.Context, p *Player) error {
	return translate(r.db.WithContext(ctx).Save(p).Error)
}

// translate maps driver errors to domain errors. 23505 is PostgreSQL's
// unique_violation code.
func translate(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return ErrNotFound
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		return ErrDuplicate
	}
	return err
}
