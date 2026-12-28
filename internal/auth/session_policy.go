package auth

import (
	"time"
	"wiki-go/internal/config"
	"wiki-go/internal/logger"
)

// Session kinds. The kind selects how much inactivity a session tolerates.
const (
	sessionStandard   = "standard"
	sessionPersistent = "persistent" // Started with "keep me logged in"
)

// maxRenewalStep caps how far a renewal may lag behind the last access.
const maxRenewalStep = time.Hour

// timeNow is the clock used for sessions; tests replace it. The monotonic
// reading is dropped because expiry follows the wall clock, also after the
// host has been suspended.
var timeNow = func() time.Time { return time.Now().Round(0) }

// currentSessionPolicy returns the published policy, or the default one when
// no configuration has been registered with SetConfig.
func currentSessionPolicy() config.SessionPolicy {
	if cfg := tokenConfig.Load(); cfg != nil {
		return cfg.Security.Session.OrDefault()
	}
	return config.DefaultSessionPolicy()
}

func hours(n int) time.Duration {
	return time.Duration(n) * time.Hour
}

// idleTimeout returns how long the session survives without activity.
func (s *Session) idleTimeout(policy config.SessionPolicy) time.Duration {
	if s.Kind == sessionPersistent {
		return hours(policy.PersistentIdleHours)
	}
	return hours(policy.IdleHours)
}

// deadline returns when the session expires if it was last used at lastAccess:
// after the idle timeout, but never past the maximum age since login.
func (s *Session) deadline(lastAccess time.Time, policy config.SessionPolicy) time.Time {
	idle := lastAccess.Add(s.idleTimeout(policy))
	if limit := s.CreatedAt.Add(hours(policy.MaxHours)); idle.After(limit) {
		return limit
	}
	return idle
}

// renew extends the session after an access and reports whether it changed.
// Every change rewrites the whole session store, so small extensions are
// skipped unless they reach the maximum age.
func (s *Session) renew(now time.Time, policy config.SessionPolicy) bool {
	deadline := s.deadline(now, policy)
	gain := deadline.Sub(s.ExpiresAt)
	if gain <= 0 {
		return false
	}

	step := min(s.idleTimeout(policy)/10, maxRenewalStep)
	atLimit := deadline.Equal(s.CreatedAt.Add(hours(policy.MaxHours)))
	if gain < step && !atLimit {
		return false
	}
	s.ExpiresAt = deadline
	return true
}

// inferKind classifies sessions stored before Kind existed. They lasted
// either 24 hours or 30 days; the threshold sits between both because the two
// timestamps were not taken at exactly the same instant.
func (s *Session) inferKind() {
	if s.Kind != "" {
		return
	}
	s.Kind = sessionStandard
	if s.ExpiresAt.Sub(s.CreatedAt) > 48*time.Hour {
		s.Kind = sessionPersistent
	}
}

// applySessionPolicy shortens the open sessions that outlast the policy. It
// never extends them: that only happens when they are used.
func applySessionPolicy(policy config.SessionPolicy) {
	mu.Lock()
	defer mu.Unlock()

	changed := false
	for token, session := range sessions {
		deadline := session.deadline(session.LastAccessed, policy)
		if session.ExpiresAt.After(deadline) {
			session.ExpiresAt = deadline
			sessions[token] = session
			changed = true
		}
	}
	if changed {
		saveSessionsLocked("applySessionPolicy")
	}
}

// saveSessionsLocked persists the sessions, logging any failure: the change
// stays in effect in memory. Callers must hold mu.
func saveSessionsLocked(caller string) {
	if sessionStore == nil {
		return
	}
	if err := sessionStore.SaveSessions(sessions); err != nil {
		logger.Error("Error saving sessions in %s: %v", caller, err)
	}
}
