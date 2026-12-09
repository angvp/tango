package auth

import (
	"errors"
	"fmt"

	"golang.org/x/crypto/bcrypt"
)

// ErrInvalidPasswordCost is returned for a bcrypt cost outside
// bcrypt.MinCost..bcrypt.MaxCost. bcrypt itself would substitute its default
// for a cost that is too low, so a host asking for more would get less.
var ErrInvalidPasswordCost = errors.New("tango auth: bcrypt cost out of range")

// HashPassword hashes password using bcrypt's default cost.
func HashPassword(password string) (string, error) {
	return HashPasswordCost(password, bcrypt.DefaultCost)
}

// HashPasswordCost hashes password with the given bcrypt cost, which must be
// within bcrypt.MinCost..bcrypt.MaxCost or ErrInvalidPasswordCost is
// returned.
func HashPasswordCost(password string, cost int) (string, error) {
	if cost < bcrypt.MinCost || cost > bcrypt.MaxCost {
		return "", fmt.Errorf("%w: %d is not between %d and %d", ErrInvalidPasswordCost, cost, bcrypt.MinCost, bcrypt.MaxCost)
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), cost)
	if err != nil {
		return "", err
	}
	return string(hash), nil
}

// PasswordNeedsRehash reports whether hash is a bcrypt hash made with a cost
// below cost, so a login that has just verified the password can store a
// stronger one. A value that is not a bcrypt hash is false: it could not have
// been verified in the first place.
func PasswordNeedsRehash(hash string, cost int) bool {
	current, err := bcrypt.Cost([]byte(hash))
	return err == nil && current < cost
}

// VerifyPassword reports whether password matches hash. Invalid hashes
// simply return false.
func VerifyPassword(hash string, password string) bool {
	return bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) == nil
}
