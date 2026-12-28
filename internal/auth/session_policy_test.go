package auth

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
	"wiki-go/internal/config"
)

// sessionFixture runs the sessions on a manual clock with a published policy
// of 10 hours idle, 50 hours persistent and 100 hours maximum.
type sessionFixture struct {
	t         *testing.T
	cfg       *config.Config
	storePath string
	start     time.Time
	now       time.Time
}

func newSessionFixture(t *testing.T) *sessionFixture {
	t.Helper()
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	f := &sessionFixture{t: t, start: start, now: start, storePath: filepath.Join(t.TempDir(), "sessions.json")}

	previousClock := timeNow
	timeNow = func() time.Time { return f.now }
	t.Cleanup(func() {
		timeNow = previousClock
		SetConfig(nil)
	})

	f.reload()
	f.cfg = &config.Config{}
	f.setPolicy(10, 50, 100)
	return f
}

func (f *sessionFixture) reload() {
	f.t.Helper()
	if err := InitSessionStore(f.storePath); err != nil {
		f.t.Fatal(err)
	}
}

func (f *sessionFixture) setPolicy(idle, persistent, max int) {
	f.cfg.Security.Session = config.SessionPolicy{IdleHours: idle, PersistentIdleHours: persistent, MaxHours: max}
	SetConfig(f.cfg)
}

// at moves the clock to the given number of hours since the start.
func (f *sessionFixture) at(hours float64) {
	f.now = f.start.Add(time.Duration(hours * float64(time.Hour)))
}

func (f *sessionFixture) login(keepLoggedIn bool) *http.Cookie {
	f.t.Helper()
	recorder := httptest.NewRecorder()
	if err := CreateSession(recorder, "alice", config.RoleEditor, nil, keepLoggedIn, f.cfg); err != nil {
		f.t.Fatal(err)
	}
	for _, cookie := range recorder.Result().Cookies() {
		if cookie.Name == "session_token" {
			return cookie
		}
	}
	f.t.Fatal("session token cookie was not created")
	return nil
}

// expiry returns the stored expiry in hours since the start, without
// counting as an access.
func (f *sessionFixture) expiry(cookie *http.Cookie) float64 {
	f.t.Helper()
	mu.RLock()
	defer mu.RUnlock()
	session, exists := sessions[hashToken(cookie.Value)]
	if !exists {
		f.t.Fatal("session does not exist")
	}
	return session.ExpiresAt.Sub(f.start).Hours()
}

func (f *sessionFixture) wantExpiry(cookie *http.Cookie, want float64) {
	f.t.Helper()
	if got := f.expiry(cookie); got != want {
		f.t.Fatalf("session expires at hour %v, want %v", got, want)
	}
}

func (f *sessionFixture) wantActive(cookie *http.Cookie, want bool) {
	f.t.Helper()
	if got := sessionForCookie(cookie) != nil; got != want {
		f.t.Fatalf("at hour %v session active = %v, want %v", f.now.Sub(f.start).Hours(), got, want)
	}
}

func TestCreateSessionUsesConfiguredDurations(t *testing.T) {
	f := newSessionFixture(t)
	for keepLoggedIn, want := range map[bool]float64{false: 10, true: 50} {
		cookie := f.login(keepLoggedIn)
		f.wantExpiry(cookie, want)
		if cookie.MaxAge != 100*3600 {
			t.Fatalf("cookie MaxAge = %d, want %d", cookie.MaxAge, 100*3600)
		}
	}
}

func TestSessionExpiresWithoutActivity(t *testing.T) {
	f := newSessionFixture(t)
	standard, persistent := f.login(false), f.login(true)
	f.at(10.1)
	f.wantActive(standard, false)
	f.at(50.1)
	f.wantActive(persistent, false)
}

func TestAccessExtendsSessionUpToMaximum(t *testing.T) {
	f := newSessionFixture(t)
	for _, keepLoggedIn := range []bool{false, true} {
		f.at(0)
		cookie := f.login(keepLoggedIn)
		for hour := 0.0; hour <= 100; hour += 0.25 {
			f.at(hour)
			f.wantActive(cookie, true)
		}
		f.wantExpiry(cookie, 100)
		f.at(100.01)
		f.wantActive(cookie, false)
	}
}

func TestRenewalIsThrottledAndPersisted(t *testing.T) {
	f := newSessionFixture(t)
	cookie := f.login(false)

	f.at(0.9) // Below the step: idle / 10, capped at one hour
	f.wantActive(cookie, true)
	f.wantExpiry(cookie, 10)

	f.at(5)
	f.wantActive(cookie, true)
	f.wantExpiry(cookie, 15)

	// The second access must not write to disk again
	if err := os.Remove(f.storePath); err != nil {
		t.Fatal(err)
	}
	f.at(5.1)
	f.wantActive(cookie, true)
	if _, err := os.Stat(f.storePath); !os.IsNotExist(err) {
		t.Fatalf("store was rewritten below the renewal step: %v", err)
	}

	f.at(7)
	f.wantActive(cookie, true)
	f.reload()
	f.wantExpiry(cookie, 17)
}

func TestShorterPolicyAppliesToOpenSessions(t *testing.T) {
	f := newSessionFixture(t)
	standard, persistent := f.login(false), f.login(true)

	f.at(3)
	f.setPolicy(5, 20, 100)
	f.wantExpiry(standard, 5)
	f.wantExpiry(persistent, 20)

	f.setPolicy(4, 4, 4)
	f.wantExpiry(persistent, 4)
	f.reload() // The shorter expiry was persisted
	f.wantExpiry(persistent, 4)
}

func TestLongerPolicyExtendsOnlyOnAccess(t *testing.T) {
	f := newSessionFixture(t)
	used, expired := f.login(false), f.login(false)

	f.at(9)
	f.setPolicy(30, 50, 100)
	f.wantExpiry(used, 10)
	f.wantActive(used, true)
	f.wantExpiry(used, 39)

	f.at(11)
	f.wantActive(expired, false)
}

func TestLegacySessionsAreClassified(t *testing.T) {
	f := newSessionFixture(t)
	f.setPolicy(24, 720, 2160)
	// The old code took both timestamps separately, hence the extra 83ns
	legacy := map[string]Session{
		hashToken("standard"):   {Username: "alice", CreatedAt: f.start, LastAccessed: f.start, ExpiresAt: f.start.Add(24*time.Hour + 83)},
		hashToken("persistent"): {Username: "alice", CreatedAt: f.start, LastAccessed: f.start, ExpiresAt: f.start.Add(720*time.Hour + 83)},
	}
	if err := NewSessionStore(f.storePath).SaveSessions(legacy); err != nil {
		t.Fatal(err)
	}
	f.reload()
	SetConfig(f.cfg)

	standard := &http.Cookie{Name: "session_token", Value: "standard"}
	persistent := &http.Cookie{Name: "session_token", Value: "persistent"}
	for hour := 0.0; hour <= 100; hour += 20 {
		f.at(hour)
		f.wantActive(standard, true)
	}
	f.wantActive(persistent, true)

	// Four days of use must not turn a standard session into a persistent one
	f.reload()
	f.wantActive(standard, true)
	f.wantExpiry(standard, 124)
	f.wantExpiry(persistent, 820)
}

func TestInvalidPolicyFallsBackToDefaults(t *testing.T) {
	f := newSessionFixture(t)
	f.setPolicy(0, 0, 0)
	f.wantExpiry(f.login(false), 24)
}

func TestPersonalTokensAreNotRenewed(t *testing.T) {
	f := newSessionFixture(t)
	token, hash, err := GeneratePersonalToken()
	if err != nil {
		t.Fatal(err)
	}
	// Personal tokens expire on the real clock
	expires := time.Now().Add(time.Hour)
	f.cfg.Users = []config.User{{Username: "alice", Role: config.RoleEditor,
		Tokens: []config.APIToken{{Name: "ci", Hash: hash, ExpiresAt: expires}}}}
	SetConfig(f.cfg)

	for range 2 {
		request := httptest.NewRequest(http.MethodGet, "/", nil)
		request.Header.Set("Authorization", "Bearer "+token)
		session := GetSession(request)
		if session == nil || !session.ExpiresAt.Equal(expires) {
			t.Fatalf("session = %+v, want expiry %v", session, expires)
		}
	}
	if len(sessions) != 0 {
		t.Fatal("a personal token was stored as a session")
	}
}

func TestConcurrentAccessCannotReviveRevokedSession(t *testing.T) {
	f := newSessionFixture(t)
	cookie := f.login(false)
	f.at(5)

	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() { sessionForCookie(cookie) })
	}
	wg.Go(func() { SetConfig(f.cfg) })
	wg.Go(func() {
		if _, err := RevokeUserSessions("alice"); err != nil {
			t.Error(err)
		}
	})
	wg.Wait()

	f.wantActive(cookie, false)
	f.reload()
	f.wantActive(cookie, false)
}
