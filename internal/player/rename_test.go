package player

import (
	"context"
	"net/http"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/alpnuhoglu/gamemesh/pkg/middleware"
)

// renameFixture is a service with guest accounts on and one registered
// player, alice.
func renameFixture(t *testing.T) (*guestFixture, *Player) {
	t.Helper()
	f := newGuestFixture(WithGuests(testGuestTTL))
	alice, err := f.svc.Register(context.Background(), RegisterInput{Username: "alice", Email: "alice@example.com", Password: "password123"})
	require.NoError(t, err)
	return f, alice
}

func rename(f *guestFixture, p *Player, name string) (*Player, error) {
	return f.svc.UpdateProfile(context.Background(), p.ID, UpdateInput{Username: &name})
}

// A refused rename changes nothing and announces nothing.
func assertNotRenamed(t *testing.T, f *guestFixture, p *Player, name string, events int) {
	t.Helper()
	stored, err := f.repo.GetByID(context.Background(), p.ID)
	require.NoError(t, err)
	assert.Equal(t, name, stored.Username, "a refused rename changed the name")
	assert.Len(t, f.repo.events, events, "a refused rename announced an update")
}

func TestRenameFollowsTheRulesForChosenNames(t *testing.T) {
	f, alice := renameFixture(t)
	before := len(f.repo.events)

	for _, name := range []string{"", "ab", "0123456789abcdefg", "has space", "Çağrı", "under_score"} {
		_, err := rename(f, alice, name)
		assert.ErrorIs(t, err, ErrNameInvalid, "%q", name)
	}
	for _, name := range []string{"Bot", "player", "Admin1", "fuck", "s1kt1r", "you"} {
		_, err := rename(f, alice, name)
		assert.ErrorIs(t, err, ErrNameNotAllowed, "%q", name)
	}
	assertNotRenamed(t, f, alice, "alice", before)

	// The limits themselves are names.
	for _, name := range []string{"abc", "0123456789abcdef"} {
		updated, err := rename(f, alice, name)
		require.NoError(t, err, name)
		assert.Equal(t, name, updated.Username)
	}
}

// Sending the name one already has, or nothing, is not a change: the profile
// comes back, nothing is written and nothing is announced.
func TestAnUpdateThatChangesNothingWritesNothing(t *testing.T) {
	f, alice := renameFixture(t)
	before := len(f.repo.events)
	same, address := "alice", "alice@example.com"

	for _, in := range []UpdateInput{{}, {Username: &same}, {Email: &address}, {Username: &same, Email: &address}} {
		p, err := f.svc.UpdateProfile(context.Background(), alice.ID, in)
		require.NoError(t, err)
		assert.Equal(t, "alice", p.Username)
	}
	assert.Len(t, f.repo.events, before)
}

func TestRenameEndpointAnswers(t *testing.T) {
	f, alice := renameFixture(t)
	gin.SetMode(gin.TestMode)
	r := gin.New()
	NewHandler(f.svc).RegisterRoutes(r)
	put := func(body string) int {
		return doReq(r, http.MethodPut, "/players/"+alice.ID.String(), body,
			map[string]string{middleware.HeaderUserID: alice.ID.String()}).Code
	}

	for _, body := range []string{
		`{"username":""}`, `{"username":"ab"}`, `{"username":"0123456789abcdefg"}`, `{"username":"has space"}`,
		`{"username":"Bot"}`, `{"username":"Admin"}`, `{"username":"fuck"}`, `{"username":42}`, `not json`,
	} {
		assert.Equal(t, http.StatusBadRequest, put(body), body)
	}
	assert.Equal(t, http.StatusOK, put(`{"username":"Alicia"}`))
	assert.Equal(t, http.StatusOK, put(`{"username":"Alicia"}`), "the name one already has")
	assert.Equal(t, http.StatusOK, put(`{}`))
}
