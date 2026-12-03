package leaderboard

import (
	"context"
	"encoding/json"

	"github.com/redis/go-redis/v9"
	"go.uber.org/zap"

	"github.com/alpnuhoglu/gamemesh/pkg/events"
)

// PlayerRenamer brings a player's new name to the Ghost Tag boards.
//
// A board row shows the name in the player's stats hash, and that name is
// written when a ranked match is settled, from the name in the player's
// token. A rename would otherwise show on the board only after the player's
// next ranked match. The player service announces every profile change with
// a PlayerUpdated event, written in the transaction that changes the row;
// this is the consumer of it.
type PlayerRenamer struct {
	rdb *redis.Client
	log *zap.Logger
}

// NewPlayerRenamer wires the renamer.
func NewPlayerRenamer(rdb *redis.Client, log *zap.Logger) *PlayerRenamer {
	return &PlayerRenamer{rdb: rdb, log: log}
}

// renameStats sets the name in a stats hash that exists, and only then, in
// one step:
//
//	KEYS[1] the player's stats hash    ARGV[1] the name field    ARGV[2] the name
//
// A player who has not finished a ranked match has no stats hash and is on
// no board; making one here would leave a hash that holds nothing but a
// name. And were the check and the write two steps, an account deleted in
// between would get its hash back, for good: nothing deletes it twice.
var renameStats = redis.NewScript(`
if redis.call('EXISTS', KEYS[1]) == 0 then
  return 0
end
redis.call('HSET', KEYS[1], ARGV[1], ARGV[2])
return 1
`)

// Rename sets the player's name on the boards and reports whether there was
// anything to set it on.
func (r *PlayerRenamer) Rename(ctx context.Context, playerID, name string) (bool, error) {
	n, err := renameStats.Run(ctx, r.rdb, []string{GhostTagStatsKey(playerID)}, statName, name).Int()
	return n == 1, err
}

// Handle is the events.Handler for PlayerUpdated; it ignores every other
// event. An update is sent for a new e-mail address too, and then carries
// the name the player already has: setting it again changes nothing, as does
// an event delivered twice. A payload that cannot be read, or names no
// player or no name, is dropped (nil, so it is not redelivered for ever); a
// Redis failure is returned, so the event comes again.
func (r *PlayerRenamer) Handle(ctx context.Context, e events.Event) error {
	if e.Type != events.TypePlayerUpdated {
		return nil
	}
	var payload events.PlayerUpdatedPayload
	if err := json.Unmarshal(e.Payload, &payload); err != nil || payload.PlayerID == "" || payload.Username == "" {
		r.log.Warn("malformed PlayerUpdated payload", zap.Error(err))
		return nil
	}
	renamed, err := r.Rename(ctx, payload.PlayerID, payload.Username)
	if err != nil {
		r.log.Warn("failed to bring a player's name to the leaderboards", zap.Error(err), zap.String("player_id", payload.PlayerID))
		return err
	}
	if renamed {
		r.log.Info("player's name updated on the leaderboards", zap.String("player_id", payload.PlayerID))
	}
	return nil
}

// PlayerEvents is the handler of the player topic for this service: a
// deleted player is taken off the boards, an updated one gets their name
// there. Each of the two ignores what is not its own.
func PlayerEvents(remover *PlayerRemover, renamer *PlayerRenamer) events.Handler {
	return func(ctx context.Context, e events.Event) error {
		if err := remover.Handle(ctx, e); err != nil {
			return err
		}
		return renamer.Handle(ctx, e)
	}
}
