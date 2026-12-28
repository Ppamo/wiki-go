package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSessionPolicyValidate(t *testing.T) {
	tests := []struct {
		name   string
		policy SessionPolicy
		valid  bool
	}{
		{"defaults", DefaultSessionPolicy(), true},
		{"all equal", SessionPolicy{1, 1, 1}, true},
		{"upper limit", SessionPolicy{1, 2, 8760}, true},
		{"zero", SessionPolicy{}, false},
		{"negative", SessionPolicy{-1, 2, 3}, false},
		{"persistent below idle", SessionPolicy{24, 12, 48}, false},
		{"maximum below persistent", SessionPolicy{24, 720, 48}, false},
		{"above upper limit", SessionPolicy{1, 2, 8761}, false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if err := test.policy.Validate(); (err == nil) != test.valid {
				t.Fatalf("Validate() = %v, want valid = %v", err, test.valid)
			}
		})
	}
}

func TestLoadConfigSessionPolicy(t *testing.T) {
	tests := []struct {
		name, session string
		want          SessionPolicy
	}{
		{"missing section", "", DefaultSessionPolicy()},
		{"configured", "    session:\n        idle_hours: 2\n        persistent_idle_hours: 48\n        max_hours: 96\n", SessionPolicy{2, 48, 96}},
		{"partial", "    session:\n        idle_hours: 2\n", SessionPolicy{2, 720, 2160}},
		{"invalid", "    session:\n        idle_hours: 0\n        persistent_idle_hours: 48\n        max_hours: 96\n", DefaultSessionPolicy()},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.yaml")
			data := "wiki:\n    title: \"Kept\"\nsecurity:\n    passwordstrength: 12\n" + test.session
			if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
				t.Fatal(err)
			}
			// The second load reads the file completed by the first one
			for range 2 {
				loaded, err := LoadConfig(path)
				if err != nil {
					t.Fatal(err)
				}
				if loaded.Security.Session != test.want {
					t.Fatalf("session = %+v, want %+v", loaded.Security.Session, test.want)
				}
				if loaded.Wiki.Title != "Kept" || loaded.Security.PasswordStrength != 12 || loaded.Security.LoginBan.MaxBanSeconds != 86400 {
					t.Fatalf("other settings changed: %+v", loaded.Security)
				}
			}
		})
	}
}

func TestLoadConfigCreatesSessionDefaults(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	for range 2 { // Created by the first load, parsed by the second
		loaded, err := LoadConfig(path)
		if err != nil {
			t.Fatal(err)
		}
		if loaded.Security.Session != DefaultSessionPolicy() {
			t.Fatalf("session = %+v", loaded.Security.Session)
		}
	}
}
