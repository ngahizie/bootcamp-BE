package main

import "testing"

// Pentest #15 (issue #57): seeder demo wajib menolak production karena
// password demo diketahui publik. Guard utama dari issue #14
// (isProductionEnv + run) dipertahankan saat rebase.
func TestIsProductionEnv_RejectsProduction(t *testing.T) {
	for _, env := range []string{"production", "Production", " PRODUCTION "} {
		if !isProductionEnv(env) {
			t.Errorf("isProductionEnv(%q) = false, want true", env)
		}
	}
	for _, env := range []string{"", "development", "test", "staging"} {
		if isProductionEnv(env) {
			t.Errorf("isProductionEnv(%q) = true, want false", env)
		}
	}
}
