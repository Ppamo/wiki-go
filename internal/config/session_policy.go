package config

import "fmt"

// maxSessionHours is the upper limit for every session duration (one year).
// Browsers cap cookie lifetimes, Chrome at 400 days, so a longer session could
// not be honored.
const maxSessionHours = 365 * 24

// SessionPolicy defines how long login sessions last, in hours.
type SessionPolicy struct {
	// IdleHours is how long a session survives without activity.
	IdleHours int `yaml:"idle_hours" json:"idle_hours"`
	// PersistentIdleHours replaces IdleHours in "keep me logged in" sessions.
	PersistentIdleHours int `yaml:"persistent_idle_hours" json:"persistent_idle_hours"`
	// MaxHours is the maximum session age since login, regardless of activity.
	MaxHours int `yaml:"max_hours" json:"max_hours"`
}

// DefaultSessionPolicy returns the durations used when none are configured.
func DefaultSessionPolicy() SessionPolicy {
	return SessionPolicy{
		IdleHours:           24,      // 1 day
		PersistentIdleHours: 30 * 24, // 30 days
		MaxHours:            90 * 24, // 90 days
	}
}

// Validate checks that the durations are in range and consistently ordered.
func (p SessionPolicy) Validate() error {
	if p.IdleHours < 1 || p.PersistentIdleHours < p.IdleHours ||
		p.MaxHours < p.PersistentIdleHours || p.MaxHours > maxSessionHours {
		return fmt.Errorf(
			"session durations must satisfy 1 <= idle_hours (%d) <= persistent_idle_hours (%d) <= max_hours (%d) <= %d",
			p.IdleHours, p.PersistentIdleHours, p.MaxHours, maxSessionHours)
	}
	return nil
}

// OrDefault returns the policy, or the default one when it is not valid. A
// zero duration must never lock every user out.
func (p SessionPolicy) OrDefault() SessionPolicy {
	if p.Validate() != nil {
		return DefaultSessionPolicy()
	}
	return p
}
