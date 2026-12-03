package leaderboard

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/alpnuhoglu/gamemesh/pkg/events"
)

const (
	renamed  = "11111111-1111-1111-1111-111111111111"
	bystand  = "22222222-2222-2222-2222-222222222222"
	unranked = "33333333-3333-3333-3333-333333333333"
)

// newRenamer seeds the all-time board with two players who have played a
// ranked match (a score and a stats hash with a name). The third player has
// played none: no score, no stats.
func newRenamer(t *testing.T) (*PlayerRenamer, *GhostTagStore, *miniredis.Miniredis, *redis.Client) {
	t.Helper()
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	_, err := mr.ZAdd(GhostTagAllTimeKey, 120, renamed)
	require.NoError(t, err)
	_, err = mr.ZAdd(GhostTagAllTimeKey, 80, bystand)
	require.NoError(t, err)
	mr.HSet(GhostTagStatsKey(renamed), "name", "SwiftFox4821", "wins", "3", "win_streak", "2")
	mr.HSet(GhostTagStatsKey(bystand), "name", "QuietOwl0007", "wins", "1")
	return NewPlayerRenamer(rdb, zap.NewNop()), NewGhostTagStore(rdb), mr, rdb
}

// updatedEvent is the event as the player service makes it.
func updatedEvent(t *testing.T, playerID, name string) events.Event {
	t.Helper()
	e, err := events.New(events.TypePlayerUpdated, events.PlayerUpdatedPayload{PlayerID: playerID, Username: name})
	require.NoError(t, err)
	return e
}

func boardNames(t *testing.T, store *GhostTagStore) []string {
	t.Helper()
	rows, err := store.GhostTagTop(context.Background(), false, time.Time{}, 10)
	require.NoError(t, err)
	names := make([]string, len(rows))
	for i, row := range rows {
		names[i] = row.Name
	}
	return names
}

// The board row of a player who changed their name shows the new one, and
// nothing else about them or anyone else changes.
func TestRenameReachesTheBoard(t *testing.T) {
	r, store, mr, _ := newRenamer(t)
	ctx := context.Background()
	require.Equal(t, []string{"SwiftFox4821", "QuietOwl0007"}, boardNames(t, store))

	require.NoError(t, r.Handle(ctx, updatedEvent(t, renamed, "Zeynep42")))
	assert.Equal(t, []string{"Zeynep42", "QuietOwl0007"}, boardNames(t, store))
	assert.Equal(t, "3", mr.HGet(GhostTagStatsKey(renamed), "wins"), "the rename touched the stats")
	assert.Equal(t, "2", mr.HGet(GhostTagStatsKey(renamed), "win_streak"))
	score, err := mr.ZScore(GhostTagAllTimeKey, renamed)
	require.NoError(t, err)
	assert.Equal(t, 120.0, score, "the rename touched the score")

	// The same event again (at-least-once delivery) changes nothing.
	require.NoError(t, r.Handle(ctx, updatedEvent(t, renamed, "Zeynep42")))
	assert.Equal(t, []string{"Zeynep42", "QuietOwl0007"}, boardNames(t, store))
}

// A player who has not finished a ranked match has no stats, and a rename
// does not make any: a hash that holds only a name would be left behind.
func TestRenameMakesNoStatsForAPlayerWithoutAny(t *testing.T) {
	r, store, mr, _ := newRenamer(t)
	keys := len(mr.Keys())

	require.NoError(t, r.Handle(context.Background(), updatedEvent(t, unranked, "Zeynep42")))
	assert.False(t, mr.Exists(GhostTagStatsKey(unranked)), "stats were made for a player who has none")
	assert.Len(t, mr.Keys(), keys, "the rename made a key")
	assert.Equal(t, []string{"SwiftFox4821", "QuietOwl0007"}, boardNames(t, store))
}

func TestRenameIgnoresOtherEventsAndWhatItCannotRead(t *testing.T) {
	r, store, _, _ := newRenamer(t)
	ctx := context.Background()
	payload := json.RawMessage(`{"player_id":"` + renamed + `","username":"Zeynep42"}`)

	// Other events that name the player and carry a name are not a rename.
	for _, kind := range []string{events.TypePlayerRegistered, events.TypePlayerDeleted, events.TypeSessionRevoked} {
		require.NoError(t, r.Handle(ctx, events.Event{Type: kind, Payload: payload}), kind)
	}
	// An update that names nobody, has no name, or cannot be read is dropped,
	// not retried; and an empty name never blanks the one on the board.
	for _, bad := range []string{`{}`, `not json`, `{"username":"Zeynep42"}`, `{"player_id":"` + renamed + `"}`, `{"player_id":"` + renamed + `","username":""}`} {
		require.NoError(t, r.Handle(ctx, events.Event{Type: events.TypePlayerUpdated, Payload: json.RawMessage(bad)}), bad)
	}
	assert.Equal(t, []string{"SwiftFox4821", "QuietOwl0007"}, boardNames(t, store))
}

// A rename that could not reach Redis must be reported, so the event is
// delivered again instead of the board keeping the old name.
func TestRenameReportsAFailure(t *testing.T) {
	r, _, mr, _ := newRenamer(t)
	mr.Close()
	assert.Error(t, r.Handle(context.Background(), updatedEvent(t, renamed, "Zeynep42")))
}

// The service's one handler does both jobs, and a rename that arrives after
// the account was deleted does not bring the player's stats back.
func TestPlayerEventsHandlesDeletionAndRename(t *testing.T) {
	r, store, mr, rdb := newRenamer(t)
	ctx := context.Background()
	handle := PlayerEvents(NewPlayerRemover(rdb, zap.NewNop()), r)

	require.NoError(t, handle(ctx, updatedEvent(t, renamed, "Zeynep42")))
	assert.Equal(t, []string{"Zeynep42", "QuietOwl0007"}, boardNames(t, store))

	gone, err := events.New(events.TypePlayerDeleted, events.PlayerDeletedPayload{PlayerID: renamed})
	require.NoError(t, err)
	require.NoError(t, handle(ctx, gone))
	assert.Equal(t, []string{"QuietOwl0007"}, boardNames(t, store))

	require.NoError(t, handle(ctx, updatedEvent(t, renamed, "BackAgain1")))
	assert.False(t, mr.Exists(GhostTagStatsKey(renamed)), "a late rename brought a deleted player's stats back")

	// Either job's failure is the handler's failure.
	mr.Close()
	assert.Error(t, handle(ctx, gone))
	assert.Error(t, handle(ctx, updatedEvent(t, bystand, "Other1")))
}
