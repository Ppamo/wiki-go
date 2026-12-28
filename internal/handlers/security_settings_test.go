package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"wiki-go/internal/auth"
	"wiki-go/internal/config"
)

func installSecurityTestConfig(t *testing.T) *config.Config {
	t.Helper()
	testConfig := installTokenTestConfig(t, []config.User{{Username: "admin", Role: config.RoleAdmin}})
	testConfig.Security.PasswordStrength = 14
	testConfig.Security.LoginBan.MaxFailures = 5
	testConfig.Security.LoginBan.WindowSeconds = 180
	testConfig.Security.LoginBan.InitialBanSeconds = 60
	testConfig.Security.LoginBan.MaxBanSeconds = 86400
	testConfig.Security.Session = config.SessionPolicy{IdleHours: 10, PersistentIdleHours: 50, MaxHours: 100}
	auth.SetConfig(testConfig)
	return testConfig
}

func postSecurity(body string) *httptest.ResponseRecorder {
	response := httptest.NewRecorder()
	SecuritySettingsHandler(response, httptest.NewRequest(http.MethodPost, "/api/settings/security", strings.NewReader(body)))
	return response
}

func TestSecuritySettingsKeepOmittedFields(t *testing.T) {
	testConfig := installSecurityTestConfig(t)
	response := postSecurity(`{"login_ban":{"enabled":true,"max_failures":9}}`)
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", response.Code, response.Body)
	}

	saved, err := config.LoadConfig(config.ConfigFilePath)
	if err != nil {
		t.Fatal(err)
	}
	for name, security := range map[string]*config.Config{"memory": testConfig, "disk": saved} {
		got := security.Security
		if got.PasswordStrength != 14 || got.LoginBan.MaxFailures != 9 || got.LoginBan.WindowSeconds != 180 ||
			got.Session != (config.SessionPolicy{IdleHours: 10, PersistentIdleHours: 50, MaxHours: 100}) {
			t.Fatalf("%s settings = %+v", name, got)
		}
	}

	response = httptest.NewRecorder()
	SecuritySettingsHandler(response, httptest.NewRequest(http.MethodGet, "/api/settings/security", nil))
	var settings SecuritySettings
	if err := json.Unmarshal(response.Body.Bytes(), &settings); err != nil {
		t.Fatal(err)
	}
	if settings.Session.MaxHours != 100 || settings.PasswordStrength != 14 {
		t.Fatalf("GET settings = %+v", settings)
	}
}

func TestSecuritySettingsApplySessionPolicyWithoutRestart(t *testing.T) {
	testConfig := installSecurityTestConfig(t)
	cookie := sessionCookieForUser(t, testConfig, "admin", config.RoleAdmin)

	response := postSecurity(`{"session":{"idle_hours":2,"persistent_idle_hours":4,"max_hours":6}}`)
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", response.Code, response.Body)
	}
	session := sessionFromCookie(cookie)
	if session == nil {
		t.Fatal("open session was closed")
	}
	if left := time.Until(session.ExpiresAt); left > 2*time.Hour {
		t.Fatalf("open session still lasts %v", left)
	}
}

func TestSecuritySettingsRejectInvalidSessionPolicy(t *testing.T) {
	testConfig := installSecurityTestConfig(t)
	before := testConfig.Security
	for _, body := range []string{
		`{"session":{"idle_hours":0}}`,
		`{"session":{"idle_hours":60}}`,
		`{"session":{"max_hours":40}}`,
		`{"session":{"max_hours":8761}}`,
		`{"session":{"idle_hours":"1"}}`,
		`{"session":`,
	} {
		if response := postSecurity(body); response.Code != http.StatusBadRequest {
			t.Fatalf("%s: status = %d, want 400", body, response.Code)
		}
	}
	if testConfig.Security != before {
		t.Fatalf("settings changed: %+v", testConfig.Security)
	}
	if _, err := os.Stat(config.ConfigFilePath); !os.IsNotExist(err) {
		t.Fatalf("config was written: %v", err)
	}
}

func TestSecuritySettingsReportSaveFailure(t *testing.T) {
	testConfig := installSecurityTestConfig(t)
	config.ConfigFilePath = filepath.Join(t.TempDir(), "missing", "config.yaml")
	if response := postSecurity(`{"session":{"idle_hours":2}}`); response.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", response.Code)
	}
	if testConfig.Security.Session.IdleHours != 10 {
		t.Fatal("settings changed in memory although they were not saved")
	}
}
