package routes

import (
	"path/filepath"
	"testing"

	"tunapi/pkg/types"
)

func TestAddFindConflictDelete(t *testing.T) {
	file := filepath.Join(t.TempDir(), "routes.json")
	s := NewStore(file)
	if err := s.Load(); err != nil {
		t.Fatalf("Load: %v", err)
	}

	r := types.Route{Subdomain: "app", Mode: types.ModeDirect, Target: "10.0.0.5", Port: 3000}
	if err := s.Add(r); err != nil {
		t.Fatalf("Add: %v", err)
	}
	if err := s.Add(r); err != ErrConflict {
		t.Fatalf("expected ErrConflict on duplicate, got %v", err)
	}

	got, ok := s.Find("app")
	if !ok || got.Target != "10.0.0.5" || got.Port != 3000 {
		t.Fatalf("Find returned %+v ok=%v", got, ok)
	}

	removed, err := s.Delete("app")
	if err != nil || !removed {
		t.Fatalf("Delete removed=%v err=%v", removed, err)
	}
	if _, ok := s.Find("app"); ok {
		t.Fatal("route still present after delete")
	}
}

func TestPersistenceRoundTrip(t *testing.T) {
	file := filepath.Join(t.TempDir(), "routes.json")
	s := NewStore(file)
	_ = s.Load()
	_ = s.Add(types.Route{Subdomain: "web", Mode: types.ModeDirect, Target: "10.0.0.9", Port: 80})

	// reload into a fresh store
	s2 := NewStore(file)
	if err := s2.Load(); err != nil {
		t.Fatalf("reload: %v", err)
	}
	if _, ok := s2.Find("web"); !ok {
		t.Fatal("route did not persist across reload")
	}
}

func TestUpsertAndDeleteAgentRoute(t *testing.T) {
	s := NewStore(filepath.Join(t.TempDir(), "routes.json"))
	_ = s.Load()

	if err := s.UpsertAgentRoute("api", "ag_1", 3000); err != nil {
		t.Fatalf("UpsertAgentRoute: %v", err)
	}
	got, ok := s.Find("api")
	if !ok || got.Mode != types.ModeAgent || got.AgentID != "ag_1" || got.LocalPort != 3000 {
		t.Fatalf("unexpected agent route: %+v ok=%v", got, ok)
	}

	// upsert again updates in place (no duplicate)
	_ = s.UpsertAgentRoute("api", "ag_2", 4000)
	if _, all := s.Snapshot(); len(all) != 1 {
		t.Fatalf("expected 1 route after upsert update, got %d", len(all))
	}

	removed, _ := s.DeleteAgentRoute("api")
	if !removed {
		t.Fatal("expected DeleteAgentRoute removed=true")
	}
}
