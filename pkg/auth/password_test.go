package auth

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestHashAndCheckPassword(t *testing.T) {
	hash, err := HashPassword("correct horse battery staple")
	require.NoError(t, err)
	assert.NotEqual(t, "correct horse battery staple", hash)

	assert.True(t, CheckPassword(hash, "correct horse battery staple"))
	assert.False(t, CheckPassword(hash, "wrong password"))
	assert.False(t, CheckPassword("not-a-hash", "anything"))
}

func TestHashIsSalted(t *testing.T) {
	h1, err := HashPassword("same-password")
	require.NoError(t, err)
	h2, err := HashPassword("same-password")
	require.NoError(t, err)
	assert.NotEqual(t, h1, h2, "bcrypt must salt: identical inputs produce distinct hashes")
}

// A password keeps the expensive cost, a generated secret gets the cheapest
// one, and each is read back out of its own hash: that is what lets one
// CheckPassword serve both.
func TestCostsOfPasswordsAndSecrets(t *testing.T) {
	password, err := HashPassword("correct horse battery staple")
	require.NoError(t, err)
	cost, err := HashCost(password)
	require.NoError(t, err)
	assert.Equal(t, 12, cost, "a password's hash")

	generated := testSecret()
	secret, err := HashSecret(generated)
	require.NoError(t, err)
	cost, err = HashCost(secret)
	require.NoError(t, err)
	assert.Equal(t, 4, cost, "a generated secret's hash")
	assert.Equal(t, SecretCost, cost)

	assert.True(t, CheckPassword(secret, generated))
	assert.False(t, CheckPassword(secret, generated[:len(generated)-1]+"x"))

	_, err = HashCost("not-a-hash")
	assert.Error(t, err)
}

// testSecret has the length of a guest's secret (43 characters). It is built
// here and not written out: a literal that looks like a secret is what the
// repository's secret scan exists to stop, and what the value is makes no
// difference to bcrypt's cost.
func testSecret() string { return strings.Repeat("ab", 21) + "c" }

// The numbers behind SecretCost. Run:
//
//	go test -run '^$' -bench . -benchtime 20x ./pkg/auth/
var benchSecret = testSecret()

func BenchmarkHashAtPasswordCost(b *testing.B) {
	for i := 0; i < b.N; i++ {
		if _, err := HashPassword(benchSecret); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkHashAtSecretCost(b *testing.B) {
	for i := 0; i < b.N; i++ {
		if _, err := HashSecret(benchSecret); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkCheckAtPasswordCost(b *testing.B) {
	hash, err := HashPassword(benchSecret)
	if err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if !CheckPassword(hash, benchSecret) {
			b.Fatal("the hash does not verify")
		}
	}
}

func BenchmarkCheckAtSecretCost(b *testing.B) {
	hash, err := HashSecret(benchSecret)
	if err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if !CheckPassword(hash, benchSecret) {
			b.Fatal("the hash does not verify")
		}
	}
}
