package player

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/alpnuhoglu/gamemesh/pkg/events"
	"github.com/alpnuhoglu/gamemesh/pkg/middleware"
)

const (
	renamer = "11111111-1111-1111-1111-111111111111"
	another = "22222222-2222-2222-2222-222222222222"
)

func newRedisRenameLimiter(t *testing.T, perHour int) (RenameLimiter, *miniredis.Miniredis) {
	t.Helper()
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	return NewRenameLimiter(rdb, perHour), mr
}

func take(t *testing.T, l RenameLimiter, playerID string, at time.Time) (string, bool) {
	t.Helper()
	ticket, ok, err := l.Take(context.Background(), playerID, at)
	require.NoError(t, err)
	return ticket, ok
}

// Three changes in an hour, the fourth is refused, and one account's count
// is not another's.
func TestRenameLimiterAllowsThreeAnHour(t *testing.T) {
	l, _ := newRedisRenameLimiter(t, 3)
	start := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)

	for i := 0; i < 3; i++ {
		_, ok := take(t, l, renamer, start.Add(time.Duration(i)*time.Minute))
		require.True(t, ok, "change %d of the hour", i+1)
	}
	_, ok := take(t, l, renamer, start.Add(3*time.Minute))
	assert.False(t, ok, "the fourth change of the hour")
	_, ok = take(t, l, renamer, start.Add(59*time.Minute))
	assert.False(t, ok, "still inside the hour of the first")

	_, ok = take(t, l, another, start.Add(3*time.Minute))
	assert.True(t, ok, "another account was held to this one's count")
}

// The hour slides: each change stops counting an hour after it was made, one
// at a time, not all together.
func TestRenameLimiterWindowSlides(t *testing.T) {
	l, _ := newRedisRenameLimiter(t, 3)
	start := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	for _, minute := range []int{0, 20, 40} {
		_, ok := take(t, l, renamer, start.Add(time.Duration(minute)*time.Minute))
		require.True(t, ok)
	}

	_, ok := take(t, l, renamer, start.Add(60*time.Minute-time.Millisecond))
	assert.False(t, ok, "a millisecond before the first change is an hour old")
	_, ok = take(t, l, renamer, start.Add(60*time.Minute))
	assert.True(t, ok, "the first change is an hour old")
	_, ok = take(t, l, renamer, start.Add(61*time.Minute))
	assert.False(t, ok, "only one change had aged out, and it was used")
	_, ok = take(t, l, renamer, start.Add(80*time.Minute))
	assert.True(t, ok, "the second change is an hour old")
}

// A change that did not happen is given back and leaves room for another.
func TestRenameLimiterGiveBack(t *testing.T) {
	l, _ := newRedisRenameLimiter(t, 3)
	ctx := context.Background()
	at := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	var tickets []string
	for i := 0; i < 3; i++ {
		ticket, ok := take(t, l, renamer, at)
		require.True(t, ok)
		tickets = append(tickets, ticket)
	}
	_, ok := take(t, l, renamer, at)
	require.False(t, ok)

	require.NoError(t, l.GiveBack(ctx, renamer, tickets[1]))
	_, ok = take(t, l, renamer, at)
	assert.True(t, ok, "the change given back still counted")
	_, ok = take(t, l, renamer, at)
	assert.False(t, ok, "giving one change back made room for two")

	// Giving back what is not there (twice, or another account's) is nothing.
	require.NoError(t, l.GiveBack(ctx, renamer, tickets[1]))
	require.NoError(t, l.GiveBack(ctx, another, tickets[0]))
	_, ok = take(t, l, renamer, at)
	assert.False(t, ok)
}

// The count does not stay in Redis for ever: it expires an hour after the
// account's last change.
func TestRenameLimiterKeyExpires(t *testing.T) {
	l, mr := newRedisRenameLimiter(t, 3)
	take(t, l, renamer, time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC))
	assert.Equal(t, time.Hour, mr.TTL(renameKey(renamer)))
	mr.FastForward(time.Hour)
	assert.False(t, mr.Exists(renameKey(renamer)))
}

func TestRenameLimiterWithNoAllowanceAllowsNone(t *testing.T) {
	for _, perHour := range []int{0, -1} {
		l, _ := newRedisRenameLimiter(t, perHour)
		_, ok := take(t, l, renamer, time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC))
		assert.False(t, ok, "an allowance of %d", perHour)
	}
}

func TestRenameLimiterReportsAFailure(t *testing.T) {
	l, mr := newRedisRenameLimiter(t, 3)
	mr.Close()
	_, ok, err := l.Take(context.Background(), renamer, time.Now())
	assert.Error(t, err)
	assert.False(t, ok)
	assert.Error(t, l.GiveBack(context.Background(), renamer, "ticket"))
}

// limitedFixture is the rename fixture with the Redis limiter on (three an
// hour) and the service's clock in the test's hand.
func limitedFixture(t *testing.T) (*guestFixture, *Player, *miniredis.Miniredis) {
	t.Helper()
	l, mr := newRedisRenameLimiter(t, 3)
	f := newGuestFixture(WithGuests(testGuestTTL), WithRenameLimit(l))
	alice, err := f.svc.Register(context.Background(), RegisterInput{Username: "alice", Email: "alice@example.com", Password: "password123"})
	require.NoError(t, err)
	return f, alice, mr
}

// The fourth name change of the hour is refused, for a guest and for a
// registered player alike; the name stays, nothing is announced, and it
// does not touch another account's allowance. An hour after the first
// change there is room again.
func TestTheFourthRenameOfTheHourIsRefused(t *testing.T) {
	f, alice, _ := limitedFixture(t)
	guest, err := f.svc.CreateGuest(context.Background())
	require.NoError(t, err)

	for _, who := range []*Player{guest.Player, alice} {
		prefix := "Guest"
		if who == alice {
			prefix = "Alice"
		}
		prefix += "Name"
		start := f.now
		for i, name := range []string{prefix + "1", prefix + "2", prefix + "3"} {
			_, err := rename(f, who, name)
			require.NoError(t, err, "change %d of the hour", i+1)
			f.now = f.now.Add(time.Minute)
		}
		before := len(f.repo.events)
		_, err := rename(f, who, prefix+"4")
		require.ErrorIs(t, err, ErrRenameLimit)
		assertNotRenamed(t, f, who, prefix+"3", before)

		f.now = start.Add(time.Hour)
		_, err = rename(f, who, prefix+"4")
		assert.NoError(t, err, "an hour after the first change")
		_, err = rename(f, who, prefix+"5")
		assert.ErrorIs(t, err, ErrRenameLimit, "only the first change had aged out")
	}
}

// Only a change that happens is counted. Refused names, the name one
// already has, and a new address use up nothing.
func TestOnlyRenamesThatHappenAreCounted(t *testing.T) {
	f, alice, _ := limitedFixture(t)
	ctx := context.Background()
	_, err := f.svc.Register(ctx, RegisterInput{Username: "bob", Email: "bob@example.com", Password: "password123"})
	require.NoError(t, err)

	for i := 0; i < 5; i++ {
		_, err := rename(f, alice, "ab") // not a name
		require.ErrorIs(t, err, ErrNameInvalid)
		_, err = rename(f, alice, "Admin") // not allowed
		require.ErrorIs(t, err, ErrNameNotAllowed)
		_, err = rename(f, alice, "BOB") // taken
		require.ErrorIs(t, err, ErrDuplicate)
		_, err = rename(f, alice, "alice") // no change
		require.NoError(t, err)
		address := "alice" + string(rune('a'+i)) + "@example.com"
		_, err = f.svc.UpdateProfile(ctx, alice.ID, UpdateInput{Email: &address}) // not a rename
		require.NoError(t, err)
	}
	for _, name := range []string{"Alice1", "Alice2", "Alice3"} {
		_, err := rename(f, alice, name)
		require.NoError(t, err, "a change that was not one used up the allowance")
	}
	_, err = rename(f, alice, "Alice4")
	assert.ErrorIs(t, err, ErrRenameLimit)
}

// failingUpdates is a repository whose profile write fails.
type failingUpdates struct {
	*mockRepository
	err error
}

func (r failingUpdates) UpdateWithOutbox(context.Context, *Player, events.Event, string) error {
	return r.err
}

// A rename whose write failed is not counted: the player can still make
// three.
func TestARenameThatFailedToWriteIsGivenBack(t *testing.T) {
	f, alice, _ := limitedFixture(t)
	working := f.svc.repo
	f.svc.repo = failingUpdates{mockRepository: f.repo, err: ErrDuplicate} // lost the race for the name
	before := len(f.repo.events)
	for i := 0; i < 5; i++ {
		_, err := rename(f, alice, "Alicia")
		require.ErrorIs(t, err, ErrDuplicate)
	}
	assertNotRenamed(t, f, alice, "alice", before)
	f.svc.repo = working
	for _, name := range []string{"Alice1", "Alice2", "Alice3"} {
		_, err := rename(f, alice, name)
		require.NoError(t, err, "a rename that never happened used up the allowance")
	}
}

// If the count cannot be kept, the name is not changed.
func TestRenameIsRefusedWhenItCannotBeCounted(t *testing.T) {
	f, alice, mr := limitedFixture(t)
	before := len(f.repo.events)
	mr.Close()

	_, err := rename(f, alice, "Alicia")
	require.ErrorIs(t, err, ErrRenameUnavailable)
	assertNotRenamed(t, f, alice, "alice", before)

	// What is not a rename does not need the count.
	address := "alicia@example.com"
	_, err = f.svc.UpdateProfile(context.Background(), alice.ID, UpdateInput{Email: &address})
	assert.NoError(t, err)
}

func TestRenameLimitEndpointAnswers(t *testing.T) {
	f, alice, mr := limitedFixture(t)
	gin.SetMode(gin.TestMode)
	r := gin.New()
	NewHandler(f.svc).RegisterRoutes(r)
	put := func(name string) int {
		return doReq(r, http.MethodPut, "/players/me", `{"username":"`+name+`"}`,
			map[string]string{middleware.HeaderUserID: alice.ID.String()}).Code
	}

	for _, name := range []string{"Alice1", "Alice2", "Alice3"} {
		require.Equal(t, http.StatusOK, put(name))
	}
	assert.Equal(t, http.StatusTooManyRequests, put("Alice4"))
	mr.Close()
	assert.Equal(t, http.StatusServiceUnavailable, put("Alice4"))
}
