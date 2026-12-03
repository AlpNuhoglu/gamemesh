package auth

import "golang.org/x/crypto/bcrypt"

// bcryptCost 12 is a deliberate step above the library default (10): login is
// rare relative to gameplay traffic, so we can afford ~250ms of hashing for
// materially better resistance to offline cracking.
const bcryptCost = 12

// SecretCost is the bcrypt cost of a secret the server generated itself (a
// guest account's renewal secret): the lowest there is.
//
// The cost of a password hash exists to make each guess at a weak password
// expensive. A secret of 256 random bits cannot be guessed at any cost, so
// the work bought nothing there, and it was paid on every guest account made
// and on every token renewal. The hash stays bcrypt, so the login path is
// the same for both kinds: bcrypt reads the cost out of the hash it checks.
//
// Never hash anything a person chose with it.
const SecretCost = bcrypt.MinCost

// HashPassword hashes a plaintext password with bcrypt.
func HashPassword(password string) (string, error) {
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcryptCost)
	return string(hash), err
}

// HashSecret hashes a server-generated, high-entropy secret at SecretCost.
// It is not for passwords.
func HashSecret(secret string) (string, error) {
	hash, err := bcrypt.GenerateFromPassword([]byte(secret), SecretCost)
	return string(hash), err
}

// HashCost is the bcrypt cost a hash was made with.
func HashCost(hash string) (int, error) {
	return bcrypt.Cost([]byte(hash))
}

// CheckPassword reports whether the plaintext matches the stored hash. It
// serves passwords and secrets alike, whatever cost the hash was made with.
func CheckPassword(hash, password string) bool {
	return bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) == nil
}
