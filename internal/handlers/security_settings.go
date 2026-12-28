package handlers

import (
	"encoding/json"
	"net/http"
	"wiki-go/internal/auth"
	"wiki-go/internal/config"
	"wiki-go/internal/logger"
)

// SecuritySettings represents the JSON payload for security settings.
type SecuritySettings struct {
	PasswordStrength int `yaml:"passwordstrength"`
	LoginBan         struct {
		Enabled           bool `json:"enabled"`
		MaxFailures       int  `json:"max_failures"`
		WindowSeconds     int  `json:"window_seconds"`
		InitialBanSeconds int  `json:"initial_ban_seconds"`
		MaxBanSeconds     int  `json:"max_ban_seconds"`
	} `json:"login_ban"`
	Session config.SessionPolicy `json:"session"`
}

// currentSecuritySettings returns the settings in use. Callers must hold
// configWriteMu.
func currentSecuritySettings() SecuritySettings {
	var settings SecuritySettings
	settings.PasswordStrength = cfg.Security.PasswordStrength
	settings.LoginBan.Enabled = cfg.Security.LoginBan.Enabled
	settings.LoginBan.MaxFailures = cfg.Security.LoginBan.MaxFailures
	settings.LoginBan.WindowSeconds = cfg.Security.LoginBan.WindowSeconds
	settings.LoginBan.InitialBanSeconds = cfg.Security.LoginBan.InitialBanSeconds
	settings.LoginBan.MaxBanSeconds = cfg.Security.LoginBan.MaxBanSeconds
	settings.Session = cfg.Security.Session.OrDefault()
	return settings
}

// SecuritySettingsHandler handles GET (read) and POST (update) of security settings.
func SecuritySettingsHandler(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		handleGetSecurity(w, r)
	case http.MethodPost, http.MethodPut:
		handleUpdateSecurity(w, r)
	default:
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
	}
}

func handleGetSecurity(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	json.NewEncoder(w).Encode(currentSecuritySettings())
}

func handleUpdateSecurity(w http.ResponseWriter, r *http.Request) {
	// Read the body before locking so a slow client cannot block the wiki
	var body json.RawMessage
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, "Invalid JSON", http.StatusBadRequest)
		return
	}

	configWriteMu.Lock()
	defer configWriteMu.Unlock()

	// Decode over the current settings: fields missing from the request keep
	// their value instead of being reset to zero.
	req := currentSecuritySettings()
	if err := json.Unmarshal(body, &req); err != nil {
		http.Error(w, "Invalid JSON", http.StatusBadRequest)
		return
	}

	// Basic validation
	if req.LoginBan.MaxFailures <= 0 || req.LoginBan.WindowSeconds <= 0 || req.LoginBan.InitialBanSeconds <= 0 || req.LoginBan.MaxBanSeconds < req.LoginBan.InitialBanSeconds {
		http.Error(w, "Invalid values", http.StatusBadRequest)
		return
	}

	if err := req.Session.Validate(); err != nil {
		http.Error(w, "Invalid values: "+err.Error(), http.StatusBadRequest)
		return
	}

	updatedConfig := *cfg
	updatedConfig.Security.PasswordStrength = req.PasswordStrength
	updatedConfig.Security.LoginBan.Enabled = req.LoginBan.Enabled
	updatedConfig.Security.LoginBan.MaxFailures = req.LoginBan.MaxFailures
	updatedConfig.Security.LoginBan.WindowSeconds = req.LoginBan.WindowSeconds
	updatedConfig.Security.LoginBan.InitialBanSeconds = req.LoginBan.InitialBanSeconds
	updatedConfig.Security.LoginBan.MaxBanSeconds = req.LoginBan.MaxBanSeconds
	updatedConfig.Security.Session = req.Session

	if err := saveConfig(config.ConfigFilePath, &updatedConfig); err != nil {
		logger.Error("Failed to save security settings: %v", err)
		http.Error(w, "Failed to save configuration", http.StatusInternalServerError)
		return
	}

	// Resolve the admin first: a shorter policy may end their own session
	admin := ""
	if session := auth.GetSession(r); session != nil {
		admin = session.Username
	}
	publishConfig(updatedConfig)

	// Reinitialise ban list with new policy
	InitLoginBan(cfg)

	logger.Info("Admin %s updated security settings", admin)

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(req)
}
