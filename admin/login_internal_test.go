package admin

import (
	"testing"

	"golang.org/x/crypto/bcrypt"
)

// Every login attempt must cost one comparison at the accounts' own cost:
// skipping it for an unknown or inactive account would reveal which exist.
func TestCheckLoginAlwaysComparesAPassword(t *testing.T) {
	hash, err := bcrypt.GenerateFromPassword([]byte("right"), bcrypt.DefaultCost)
	if err != nil {
		t.Fatal(err)
	}
	active := AdminUser{PasswordHash: string(hash), Active: true}
	inactive := AdminUser{PasswordHash: string(hash)}

	var costs []int
	original := comparePassword
	t.Cleanup(func() { comparePassword = original })
	comparePassword = func(hash, password []byte) error {
		cost, err := bcrypt.Cost(hash)
		if err != nil {
			t.Errorf("compared against an invalid hash: %v", err)
		}
		costs = append(costs, cost)
		return original(hash, password)
	}

	tests := []struct {
		name     string
		user     AdminUser
		found    bool
		password string
		want     bool
	}{
		{"right password", active, true, "right", true},
		{"wrong password", active, true, "wrong", false},
		{"inactive account", inactive, true, "right", false},
		{"unknown account", AdminUser{}, false, "right", false},
		{"unknown account, the throwaway password", AdminUser{}, false, "no such account", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			costs = nil
			if got := checkLogin(tt.user, tt.found, tt.password); got != tt.want {
				t.Errorf("checkLogin = %v, want %v", got, tt.want)
			}
			if len(costs) != 1 || costs[0] != bcrypt.DefaultCost {
				t.Errorf("comparison costs = %v, want one at %d", costs, bcrypt.DefaultCost)
			}
		})
	}
}
