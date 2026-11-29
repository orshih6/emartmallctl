// Package session keeps the sign-in token between runs.
//
// The file holds the bearer token and who it belongs to, never the password.
// It is written 0600 in a 0700 directory.
package session

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"
)

// Session is what login leaves behind.
type Session struct {
	Token      string `json:"token"`
	CustomerID int64  `json:"customer_id,omitempty"`
	Name       string `json:"name,omitempty"`
	Email      string `json:"email,omitempty"`
	// Store is the store code of the main delivery address (the site sends it
	// as x-store-x when signed in). StoreChecked records that it was looked up,
	// so an account with no address is not asked again on every run.
	Store        string    `json:"store,omitempty"`
	StoreChecked bool      `json:"store_checked,omitempty"`
	SavedAt      time.Time `json:"saved_at"`
}

// Dir is where emartmallctl keeps its files: $EMARTMALLCTL_HOME, else
// <user config dir>/emartmallctl.
func Dir() (string, error) {
	if d := os.Getenv("EMARTMALLCTL_HOME"); d != "" {
		return d, nil
	}
	base, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, "emartmallctl"), nil
}

func path() (string, error) {
	d, err := Dir()
	if err != nil {
		return "", err
	}
	return filepath.Join(d, "session.json"), nil
}

// Load returns the saved session, or nil when there is none.
func Load() (*Session, error) {
	p, err := path()
	if err != nil {
		return nil, err
	}
	b, err := os.ReadFile(p)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var s Session
	if err := json.Unmarshal(b, &s); err != nil {
		return nil, err
	}
	if s.Token == "" {
		return nil, nil
	}
	return &s, nil
}

// Save writes s, replacing any earlier session.
func Save(s *Session) error {
	p, err := path()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

// Clear removes the saved session.
func Clear() error {
	p, err := path()
	if err != nil {
		return err
	}
	if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}
