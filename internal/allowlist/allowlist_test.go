package allowlist

import (
	"path/filepath"
	"testing"
)

func TestValidate_ExactAndCIDR(t *testing.T) {
	l := New("127.0.0.1,192.168.1.0/24", filepath.Join(t.TempDir(), "al.json"))

	cases := []struct {
		target  string
		port    int
		wantErr bool
	}{
		{"127.0.0.1", 8080, false},  // exact match
		{"192.168.1.50", 80, false}, // inside CIDR
		{"192.168.2.50", 80, true},  // outside CIDR
		{"10.0.0.1", 80, true},      // not allowed
		{"127.0.0.1", 0, true},      // bad port
		{"127.0.0.1", 70000, true},  // bad port
		{"", 80, true},              // empty target
		{"12345", 80, true},         // numeric host without dots
	}
	for _, c := range cases {
		err := l.Validate(c.target, c.port)
		if (err != nil) != c.wantErr {
			t.Errorf("Validate(%q,%d) err=%v, wantErr=%v", c.target, c.port, err, c.wantErr)
		}
	}
}

func TestValidate_NoRulesAllowsAny(t *testing.T) {
	l := New("", filepath.Join(t.TempDir(), "al.json"))
	// no allowlist rules -> any well-formed target passes
	if err := l.Validate("203.0.113.9", 443); err != nil {
		t.Errorf("expected pass with empty allowlist, got %v", err)
	}
}

func TestAddRemove_Persist(t *testing.T) {
	file := filepath.Join(t.TempDir(), "al.json")
	l := New("127.0.0.1", file)

	if err := l.Add("10.0.0.0/8"); err != nil {
		t.Fatalf("Add: %v", err)
	}
	if err := l.Validate("10.1.2.3", 80); err != nil {
		t.Errorf("expected 10.1.2.3 allowed after Add: %v", err)
	}

	// reload from file -> dynamic entry survives
	l2 := New("127.0.0.1", file)
	if err := l2.Validate("10.1.2.3", 80); err != nil {
		t.Errorf("expected persisted entry to survive reload: %v", err)
	}

	if removed, _ := l2.Remove("10.0.0.0/8"); !removed {
		t.Error("expected Remove to report removed=true")
	}
	if err := l2.Validate("10.1.2.3", 80); err == nil {
		t.Error("expected 10.1.2.3 rejected after Remove")
	}
}
