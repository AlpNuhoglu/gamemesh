package player

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A guest renews with its player id and its secret, and gets a guest's token
// for the same account. A registered player may name itself by id too.
func TestLoginByPlayerID(t *testing.T) {
	f := newGuestFixture(WithGuests(testGuestTTL))
	ctx := context.Background()
	guest, err := f.svc.CreateGuest(ctx)
	require.NoError(t, err)
	member, err := f.svc.Register(ctx, RegisterInput{Username: "alice", Email: "alice@example.com", Password: "password123"})
	require.NoError(t, err)

	session, err := f.svc.Login(ctx, guest.Player.ID.String(), guest.Secret)
	require.NoError(t, err)
	assert.Equal(t, guest.Player.ID, session.Player.ID, "the login by id answered with another account")
	claims, err := f.tokens.Validate(session.Token)
	require.NoError(t, err)
	assert.Equal(t, guest.Player.ID.String(), claims.PlayerID)
	assert.True(t, claims.Guest)
	assert.Equal(t, testGuestTTL, f.sessions.ttls[claims.ID])

	session, err = f.svc.Login(ctx, member.ID.String(), "password123")
	require.NoError(t, err)
	assert.Equal(t, member.ID, session.Player.ID)

	// The id of one account with the secret of another opens neither.
	_, err = f.svc.Login(ctx, guest.Player.ID.String(), "password123")
	assert.ErrorIs(t, err, ErrInvalidCredentials)
	_, err = f.svc.Login(ctx, member.ID.String(), guest.Secret)
	assert.ErrorIs(t, err, ErrInvalidCredentials)
}

// The client that is live renews with the guest's name, and registered
// players log in with their name or their address: all of it still works.
func TestLoginByNameAndAddressStillWorks(t *testing.T) {
	f := newGuestFixture(WithGuests(testGuestTTL))
	ctx := context.Background()
	guest, err := f.svc.CreateGuest(ctx)
	require.NoError(t, err)
	member, err := f.svc.Register(ctx, RegisterInput{Username: "alice", Email: "alice@example.com", Password: "password123"})
	require.NoError(t, err)

	session, err := f.svc.Login(ctx, guest.Player.Username, guest.Secret)
	require.NoError(t, err)
	assert.Equal(t, guest.Player.ID, session.Player.ID)
	session, err = f.svc.Login(ctx, "alice", "password123")
	require.NoError(t, err)
	assert.Equal(t, member.ID, session.Player.ID)
	session, err = f.svc.Login(ctx, "alice@example.com", "password123")
	require.NoError(t, err)
	assert.Equal(t, member.ID, session.Player.ID)
}

// A login by id does not look at the name: it works whatever the account is
// called now. (The rename itself is tested with the profile.)
func TestLoginByPlayerIDDoesNotDependOnTheName(t *testing.T) {
	f := newGuestFixture(WithGuests(testGuestTTL))
	ctx := context.Background()
	guest, err := f.svc.CreateGuest(ctx)
	require.NoError(t, err)
	old := guest.Player.Username

	stored, err := f.repo.GetByID(ctx, guest.Player.ID)
	require.NoError(t, err)
	stored.Username = "Renamed"

	session, err := f.svc.Login(ctx, guest.Player.ID.String(), guest.Secret)
	require.NoError(t, err)
	claims, err := f.tokens.Validate(session.Token)
	require.NoError(t, err)
	assert.Equal(t, "Renamed", claims.Username, "the new token does not carry the new name")
	_, err = f.svc.Login(ctx, old, guest.Secret)
	assert.ErrorIs(t, err, ErrInvalidCredentials, "the old name still opens the account")
}

// Only the canonical 36-character form is an id. The other spellings of a
// UUID are not, and the one of them that is a possible username (32 hex
// digits) names the account that has that username, never the account with
// that id.
func TestOnlyTheCanonicalFormIsAPlayerID(t *testing.T) {
	f := newGuestFixture(WithGuests(testGuestTTL))
	ctx := context.Background()
	victim, err := f.svc.CreateGuest(ctx)
	require.NoError(t, err)
	id := victim.Player.ID.String()
	hex := strings.ReplaceAll(id, "-", "")

	for _, spelling := range []string{hex, "{" + id + "}", "urn:uuid:" + id, id + " ", " " + id, id[:35]} {
		_, err := f.svc.Login(ctx, spelling, victim.Secret)
		assert.ErrorIs(t, err, ErrInvalidCredentials, "%q was taken for the player id", spelling)
	}
	// Upper-case hex is the same id.
	_, err = f.svc.Login(ctx, strings.ToUpper(id), victim.Secret)
	assert.NoError(t, err)

	// Someone registers the victim's id, without hyphens, as a username.
	attacker, err := f.svc.Register(ctx, RegisterInput{Username: hex, Email: "attacker@example.com", Password: "attackerpw"})
	require.NoError(t, err)
	session, err := f.svc.Login(ctx, hex, "attackerpw")
	require.NoError(t, err)
	assert.Equal(t, attacker.ID, session.Player.ID, "the name opened another account")
	_, err = f.svc.Login(ctx, id, "attackerpw")
	assert.ErrorIs(t, err, ErrInvalidCredentials, "a name that looks like an id opened the account with that id")
	session, err = f.svc.Login(ctx, id, victim.Secret)
	require.NoError(t, err, "a name that looks like an id hid the account with that id")
	assert.Equal(t, victim.Player.ID, session.Player.ID)
}

// An id that names nobody and a wrong secret for an id that exists are
// answered alike, byte for byte: the login does not say which ids exist.
func TestLoginByPlayerIDDoesNotRevealWhichIDsExist(t *testing.T) {
	f := newGuestFixture(WithGuests(testGuestTTL))
	gin.SetMode(gin.TestMode)
	r := gin.New()
	h := NewHandler(f.svc)
	h.RegisterRoutes(r)
	guest, err := f.svc.CreateGuest(context.Background())
	require.NoError(t, err)

	login := func(identifier, password string) (int, string) {
		w := doReq(r, http.MethodPost, "/auth/login",
			`{"identifier":"`+identifier+`","password":"`+password+`"}`, nil)
		return w.Code, w.Body.String()
	}
	code, _ := login(guest.Player.ID.String(), guest.Secret)
	require.Equal(t, http.StatusOK, code)

	wrongCode, wrongBody := login(guest.Player.ID.String(), guest.Secret+"x")
	noneCode, noneBody := login(uuid.NewString(), guest.Secret)
	assert.Equal(t, http.StatusUnauthorized, wrongCode)
	assert.Equal(t, http.StatusUnauthorized, noneCode)
	assert.Equal(t, wrongBody, noneBody)
}
