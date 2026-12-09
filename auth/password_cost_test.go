package auth_test

import (
	"errors"
	"testing"

	"golang.org/x/crypto/bcrypt"

	"github.com/angvp/tango/auth"
)

func TestHashPasswordCostUsesTheGivenCost(t *testing.T) {
	hash, err := auth.HashPasswordCost("correct horse", bcrypt.MinCost+1)
	if err != nil {
		t.Fatalf("HashPasswordCost: %v", err)
	}
	if cost, _ := bcrypt.Cost([]byte(hash)); cost != bcrypt.MinCost+1 {
		t.Fatalf("hash cost = %d, want %d", cost, bcrypt.MinCost+1)
	}
	if !auth.VerifyPassword(hash, "correct horse") || auth.VerifyPassword(hash, "wrong") {
		t.Fatal("the hash does not verify the password it was made from")
	}
}

func TestHashPasswordKeepsTheDefaultCost(t *testing.T) {
	hash, err := auth.HashPassword("correct horse")
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}
	if cost, _ := bcrypt.Cost([]byte(hash)); cost != bcrypt.DefaultCost {
		t.Fatalf("hash cost = %d, want the default %d", cost, bcrypt.DefaultCost)
	}
}

func TestHashPasswordCostRefusesACostOutsideBcryptsRange(t *testing.T) {
	// bcrypt would quietly substitute the default for a cost below its
	// minimum, which is the opposite of what a host that asked for more wants.
	for _, cost := range []int{-1, 0, bcrypt.MinCost - 1, bcrypt.MaxCost + 1} {
		if _, err := auth.HashPasswordCost("pw", cost); !errors.Is(err, auth.ErrInvalidPasswordCost) {
			t.Errorf("cost %d: got %v, want ErrInvalidPasswordCost", cost, err)
		}
	}
}

func TestPasswordNeedsRehash(t *testing.T) {
	low, _ := auth.HashPasswordCost("pw", bcrypt.MinCost)
	high, _ := auth.HashPasswordCost("pw", bcrypt.MinCost+2)
	cases := []struct {
		name string
		hash string
		cost int
		want bool
	}{
		{"below the wanted cost", low, bcrypt.MinCost + 2, true},
		{"at the wanted cost", high, bcrypt.MinCost + 2, false},
		{"above the wanted cost", high, bcrypt.MinCost, false},
		{"not a bcrypt hash", "not-a-hash", bcrypt.MinCost, false},
		{"empty", "", bcrypt.MinCost, false},
	}
	for _, c := range cases {
		if got := auth.PasswordNeedsRehash(c.hash, c.cost); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}
