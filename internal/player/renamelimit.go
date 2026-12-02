package player

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

// A name can be changed a few times an hour and no more. Without a limit a
// name is a way to write on the leaderboard: each change shows there at
// once, to everyone.

var (
	// ErrRenameLimit means the account has used up its name changes of the
	// hour.
	ErrRenameLimit = errors.New("too many name changes, try again later")
	// ErrRenameUnavailable means the count of name changes could not be read
	// or written, so the change was not made.
	ErrRenameUnavailable = errors.New("name changes are unavailable right now")
)

// renameWindow is the hour of "changes an hour". It slides: at any moment
// the changes of the sixty minutes before it are the ones that count.
const renameWindow = time.Hour

// RenameLimiter counts an account's name changes.
type RenameLimiter interface {
	// Take records a name change of the player at now, if the allowance has
	// room for it, and reports whether it did. The ticket names the record.
	Take(ctx context.Context, playerID string, now time.Time) (ticket string, ok bool, err error)
	// GiveBack takes a record out again: the change it stood for did not
	// happen.
	GiveBack(ctx context.Context, playerID, ticket string) error
}

// WithRenameLimit makes the service ask l before every name change. Without
// it name changes are not limited.
func WithRenameLimit(l RenameLimiter) Option {
	return func(s *Service) { s.renames = l }
}

type redisRenameLimiter struct {
	rdb     *redis.Client
	perHour int
}

// NewRenameLimiter returns a limiter that keeps its count in Redis: perHour
// changes in any hour, for each account. Zero or less allows none.
//
// The count is in Redis, not in the process, so that it holds across this
// service's replicas and restarts. If Redis cannot be reached the limiter
// reports the failure and the change is refused: a rename can wait, and a
// limit that stops counting whenever Redis is away is not one.
func NewRenameLimiter(rdb *redis.Client, perHour int) RenameLimiter {
	return &redisRenameLimiter{rdb: rdb, perHour: perHour}
}

func renameKey(playerID string) string { return "renames:" + playerID }

// takeRename is the whole decision in one step, so two requests of the same
// account cannot both see room for the last change. The key is a sorted set
// of tickets scored by the millisecond of the change:
//
//	KEYS[1] the account's set
//	ARGV[1] now, ms    ARGV[2] the window, ms    ARGV[3] the allowance
//	ARGV[4] the ticket
//
// Changes that are a window old or older are dropped, then the rest are
// counted. The set expires a window after the last change recorded.
var takeRename = redis.NewScript(`
local now, window = tonumber(ARGV[1]), tonumber(ARGV[2])
redis.call('ZREMRANGEBYSCORE', KEYS[1], '-inf', now - window)
if redis.call('ZCARD', KEYS[1]) >= tonumber(ARGV[3]) then
  return 0
end
redis.call('ZADD', KEYS[1], now, ARGV[4])
redis.call('PEXPIRE', KEYS[1], window)
return 1
`)

func (l *redisRenameLimiter) Take(ctx context.Context, playerID string, now time.Time) (string, bool, error) {
	ticket := uuid.NewString()
	took, err := takeRename.Run(ctx, l.rdb, []string{renameKey(playerID)},
		now.UnixMilli(), renameWindow.Milliseconds(), l.perHour, ticket).Int()
	if err != nil {
		return "", false, err
	}
	return ticket, took == 1, nil
}

func (l *redisRenameLimiter) GiveBack(ctx context.Context, playerID, ticket string) error {
	return l.rdb.ZRem(ctx, renameKey(playerID), ticket).Err()
}
