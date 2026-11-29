package session

import (
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestSaveLoadClear(t *testing.T) {
	t.Setenv("EMARTMALLCTL_HOME", filepath.Join(t.TempDir(), "home"))
	if s, err := Load(); s != nil || err != nil {
		t.Fatalf("empty: %v %v", s, err)
	}
	in := &Session{Token: "tok", CustomerID: 1, Store: "07", StoreChecked: true, SavedAt: time.Now().UTC().Truncate(time.Second)}
	if err := Save(in); err != nil {
		t.Fatal(err)
	}
	dir, _ := Dir()
	for p, want := range map[string]os.FileMode{dir: 0o700, filepath.Join(dir, "session.json"): 0o600} {
		if runtime.GOOS == "windows" {
			break // Windows has no Unix permission bits
		}
		st, err := os.Stat(p)
		if err != nil || st.Mode().Perm() != want {
			t.Errorf("%s: mode %v, want %v (%v)", p, st.Mode().Perm(), want, err)
		}
	}
	out, err := Load()
	if err != nil || out.Token != "tok" || out.Store != "07" || !out.StoreChecked || !out.SavedAt.Equal(in.SavedAt) {
		t.Fatalf("load: %+v %v", out, err)
	}
	if err := Clear(); err != nil {
		t.Fatal(err)
	}
	if s, _ := Load(); s != nil {
		t.Fatal("still signed in after Clear")
	}
	if err := Clear(); err != nil {
		t.Fatalf("second Clear: %v", err)
	}
}

func TestPasswordIsNotAField(t *testing.T) {
	// The session file must never be able to hold a password.
	typ := reflect.TypeOf(Session{})
	for i := 0; i < typ.NumField(); i++ {
		name := strings.ToLower(typ.Field(i).Name + " " + typ.Field(i).Tag.Get("json"))
		if strings.Contains(name, "pass") || strings.Contains(name, "secret") {
			t.Errorf("Session has field %s", typ.Field(i).Name)
		}
	}
}
