package player

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/alpnuhoglu/gamemesh/pkg/events"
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

// A guest changes its name: the row, the answer and the announcement carry
// the new one, and the account is the same account.
func TestGuestChangesItsName(t *testing.T) {
	f, _ := renameFixture(t)
	ctx := context.Background()
	f.svc.guestName = func() (string, error) { return "SwiftFox4821", nil }
	guest, err := f.svc.CreateGuest(ctx)
	require.NoError(t, err)
	generated := guest.Player.Username
	before := len(f.repo.events)

	updated, err := rename(f, guest.Player, "Zeynep42")
	require.NoError(t, err)
	assert.Equal(t, "Zeynep42", updated.Username)
	assert.Equal(t, guest.Player.ID, updated.ID)
	assert.True(t, updated.IsGuest, "a renamed guest stopped being a guest")

	stored, err := f.repo.GetByID(ctx, guest.Player.ID)
	require.NoError(t, err)
	assert.Equal(t, "Zeynep42", stored.Username)
	assert.Equal(t, guest.Player.ID.String()+"@guest.invalid", stored.Email, "the rename touched the placeholder address")
	assert.True(t, stored.IsGuest)

	require.Len(t, f.repo.events, before+1)
	var payload events.PlayerUpdatedPayload
	e := f.repo.events[before]
	require.Equal(t, events.TypePlayerUpdated, e.Type)
	require.NoError(t, json.Unmarshal(e.Payload, &payload))
	assert.Equal(t, events.PlayerUpdatedPayload{PlayerID: guest.Player.ID.String(), Username: "Zeynep42"}, payload,
		"the announcement: the new name, and no address for a guest")

	// The rules hold for a guest as for anyone.
	_, err = rename(f, guest.Player, "Bot")
	assert.ErrorIs(t, err, ErrNameNotAllowed)
	_, err = rename(f, guest.Player, "PatientUrchin1234")
	assert.ErrorIs(t, err, ErrNameInvalid, "a generated name's length is not open to a chosen name")
	_, err = rename(f, guest.Player, generated)
	assert.NoError(t, err, "back to the generated name, which is short enough here")
}

// A guest cannot give itself an e-mail address, alone or together with a
// name: the request is refused whole and nothing changes.
func TestGuestCannotSetAnAddress(t *testing.T) {
	f, _ := renameFixture(t)
	ctx := context.Background()
	guest, err := f.svc.CreateGuest(ctx)
	require.NoError(t, err)
	generated := guest.Player.Username
	before := len(f.repo.events)
	address, name := "someone@example.com", "Zeynep42"

	_, err = f.svc.UpdateProfile(ctx, guest.Player.ID, UpdateInput{Email: &address})
	require.ErrorIs(t, err, ErrGuestProfile)
	_, err = f.svc.UpdateProfile(ctx, guest.Player.ID, UpdateInput{Username: &name, Email: &address})
	require.ErrorIs(t, err, ErrGuestProfile)
	placeholder := guest.Player.ID.String() + "@guest.invalid"
	_, err = f.svc.UpdateProfile(ctx, guest.Player.ID, UpdateInput{Email: &placeholder})
	require.ErrorIs(t, err, ErrGuestProfile, "even its own placeholder is not the guest's to send")

	stored, err := f.repo.GetByID(ctx, guest.Player.ID)
	require.NoError(t, err)
	assert.Equal(t, placeholder, stored.Email)
	assertNotRenamed(t, f, guest.Player, generated, before)
}

// The trap this step exists to avoid: after a rename the guest renews with
// its player id and gets a token that carries the new name. The name it had
// no longer opens the account.
func TestGuestRenewsAfterARename(t *testing.T) {
	f, _ := renameFixture(t)
	ctx := context.Background()
	guest, err := f.svc.CreateGuest(ctx)
	require.NoError(t, err)
	generated := guest.Player.Username

	_, err = rename(f, guest.Player, "Zeynep42")
	require.NoError(t, err)

	session, err := f.svc.Login(ctx, guest.Player.ID.String(), guest.Secret)
	require.NoError(t, err, "the guest lost its account by renaming")
	assert.Equal(t, guest.Player.ID, session.Player.ID)
	claims, err := f.tokens.Validate(session.Token)
	require.NoError(t, err)
	assert.Equal(t, "Zeynep42", claims.Username, "the renewed token carries the old name")
	assert.True(t, claims.Guest)

	_, err = f.svc.Login(ctx, generated, guest.Secret)
	assert.ErrorIs(t, err, ErrInvalidCredentials)
	session, err = f.svc.Login(ctx, "Zeynep42", guest.Secret)
	require.NoError(t, err, "the new name does not open the account")
	assert.Equal(t, guest.Player.ID, session.Player.ID)
}

// Over HTTP: a guest's rename is a 200 that shows no address, an address is
// a 403, and another player's profile stays closed.
func TestGuestRenameEndpoint(t *testing.T) {
	f, alice := renameFixture(t)
	gin.SetMode(gin.TestMode)
	r := gin.New()
	NewHandler(f.svc).RegisterRoutes(r)
	guest, err := f.svc.CreateGuest(context.Background())
	require.NoError(t, err)
	id := guest.Player.ID.String()
	as := map[string]string{middleware.HeaderUserID: id}

	w := doReq(r, http.MethodPut, "/players/me", `{"username":"Zeynep42"}`, as)
	require.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), `"username":"Zeynep42"`)
	assert.NotContains(t, w.Body.String(), "guest.invalid", "the placeholder address was shown")

	assert.Equal(t, http.StatusForbidden, doReq(r, http.MethodPut, "/players/"+id, `{"email":"someone@example.com"}`, as).Code)
	assert.Equal(t, http.StatusForbidden, doReq(r, http.MethodPut, "/players/"+id, `{"username":"Other1","email":"someone@example.com"}`, as).Code)
	assert.Equal(t, http.StatusForbidden, doReq(r, http.MethodPut, "/players/"+alice.ID.String(), `{"username":"Other1"}`, as).Code)

	stored, err := f.repo.GetByID(context.Background(), alice.ID)
	require.NoError(t, err)
	assert.Equal(t, "alice", stored.Username)
}

// A name someone has is taken in every letter case; one's own name is not in
// one's own way.
func TestRenameToATakenName(t *testing.T) {
	f, alice := renameFixture(t)
	ctx := context.Background()
	guest, err := f.svc.CreateGuest(ctx)
	require.NoError(t, err)
	_, err = rename(f, guest.Player, "SwiftFox")
	require.NoError(t, err)
	before := len(f.repo.events)

	for _, name := range []string{"SwiftFox", "swiftfox", "SWIFTFOX", "sWiFtFoX"} {
		_, err := rename(f, alice, name)
		assert.ErrorIs(t, err, ErrDuplicate, name)
	}
	for _, name := range []string{"alice", "Alice", "ALICE"} {
		_, err := rename(f, guest.Player, name)
		assert.ErrorIs(t, err, ErrDuplicate, name)
	}
	assertNotRenamed(t, f, alice, "alice", before)
	assertNotRenamed(t, f, guest.Player, "SwiftFox", before)

	// Changing the case of one's own name is a rename like any other.
	updated, err := rename(f, alice, "Alice")
	require.NoError(t, err)
	assert.Equal(t, "Alice", updated.Username)
	// A name that was given up is free again.
	_, err = rename(f, alice, "Alicia")
	require.NoError(t, err)
	_, err = rename(f, guest.Player, "aLiCe")
	assert.NoError(t, err)
}

// If the check itself fails, the name is not taken to be free.
func TestRenameIsRefusedWhenTheNameCannotBeChecked(t *testing.T) {
	f, alice := renameFixture(t)
	before := len(f.repo.events)
	f.repo.takenErr = errors.New("database down")

	_, err := rename(f, alice, "Alicia")
	require.Error(t, err)
	assert.NotErrorIs(t, err, ErrDuplicate)
	assertNotRenamed(t, f, alice, "alice", before)

	_, err = f.svc.Register(context.Background(), RegisterInput{Username: "bob", Email: "bob@example.com", Password: "password123"})
	assert.Error(t, err)
	_, err = f.repo.GetByUsername(context.Background(), "bob")
	assert.ErrorIs(t, err, ErrNotFound, "an account was registered though its name could not be checked")
}

// Registration shares the lists and the case-insensitive uniqueness with a
// rename, and keeps its own shape: a name of 17 to 32 characters is still a
// name there.
func TestRegistrationRefusesBlockedReservedAndTakenNames(t *testing.T) {
	f, _ := renameFixture(t)
	ctx := context.Background()
	register := func(name string) error {
		_, err := f.svc.Register(ctx, RegisterInput{Username: name, Email: name + "@example.com", Password: "password123"})
		return err
	}
	players := len(f.repo.players)
	events := len(f.repo.events)

	for _, name := range []string{"Bot", "bot1", "Player", "you", "Admin", "TheAdmin2", "fuck", "sh1t", "orospu", "amk"} {
		assert.ErrorIs(t, register(name), ErrNameNotAllowed, name)
	}
	for _, name := range []string{"alice", "Alice", "ALICE"} {
		assert.ErrorIs(t, register(name), ErrDuplicate, name)
	}
	assert.Len(t, f.repo.players, players, "a refused registration made an account")
	assert.Len(t, f.repo.events, events, "a refused registration was announced")

	for _, name := range []string{"bob", "deploysmoke", "benchab12cd0", "TwentyCharactersLong1", "abcdefghijklmnopqrstuvwxyz012345"} {
		assert.NoError(t, register(name), name)
	}
}

func TestRegistrationEndpointAnswersForRefusedNames(t *testing.T) {
	r, _ := newHandlerRouter()
	register := func(name string) int {
		return doReq(r, http.MethodPost, "/auth/register",
			`{"username":"`+name+`","email":"`+name+`@example.com","password":"password123"}`, nil).Code
	}
	require.Equal(t, http.StatusCreated, register("alice"))
	assert.Equal(t, http.StatusConflict, register("ALICE"))
	assert.Equal(t, http.StatusBadRequest, register("Admin"))
	assert.Equal(t, http.StatusBadRequest, register("Bot"))
	assert.Equal(t, http.StatusCreated, register("abcdefghijklmnopqrstuvwxyz012345"))
}
