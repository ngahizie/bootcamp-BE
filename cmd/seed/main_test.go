package main

import "testing"

// Pentest #15 (issue #57): seeder demo wajib menolak production karena
// password demo diketahui publik.
func TestSeedAllowed_RejectsProduction(t *testing.T) {
	for _, env := range []string{"production", "Production", " PRODUCTION "} {
		if seedAllowed(env) {
			t.Errorf("seedAllowed(%q) = true, want false", env)
		}
	}
	for _, env := range []string{"", "development", "test", "staging"} {
		if !seedAllowed(env) {
			t.Errorf("seedAllowed(%q) = false, want true", env)
		}
	}
}
