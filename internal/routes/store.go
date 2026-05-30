// Package routes manages the registry of subdomain routes and its persistence
// to a JSON file. All access is guarded by an internal RWMutex, so callers never
// touch the underlying slice directly (this fixes the data race that existed when
// agent-mode publish/unpublish mutated the global route slice without locking).
package routes

import (
	"encoding/json"
	"errors"
	"log"
	"os"
	"path/filepath"
	"sync"

	"tunapi/pkg/types"
)

// ErrConflict is returned by Add when the subdomain is already registered.
var ErrConflict = errors.New("subdomain already exists")

// file format on disk
type fileFormat struct {
	Version int           `json:"version"`
	Routes  []types.Route `json:"routes"`
}

// Store is a concurrency-safe, file-backed registry of routes.
type Store struct {
	mu      sync.RWMutex
	file    string
	version int
	routes  []types.Route
}

// NewStore creates a Store backed by the given file. Call Load to populate it.
func NewStore(file string) *Store {
	return &Store{file: file, version: 1, routes: []types.Route{}}
}

// Load reads routes from disk. A missing file is not an error (starts empty).
func (s *Store) Load() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	data, err := os.ReadFile(s.file)
	if err != nil {
		if !os.IsNotExist(err) {
			log.Printf("warning: cannot read routes file: %v", err)
		}
		s.version, s.routes = 1, []types.Route{}
		return nil
	}

	var ff fileFormat
	if err := json.Unmarshal(data, &ff); err != nil {
		return err
	}
	s.version = ff.Version
	if s.version == 0 {
		s.version = 1
	}
	s.routes = ff.Routes
	log.Printf("loaded %d routes", len(s.routes))
	return nil
}

// saveLocked persists the current state. Caller must hold s.mu (write lock).
func (s *Store) saveLocked() error {
	ff := fileFormat{Version: s.version, Routes: s.routes}
	data, err := json.MarshalIndent(ff, "", "  ")
	if err != nil {
		return err
	}
	if dir := filepath.Dir(s.file); dir != "" {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	return os.WriteFile(s.file, data, 0o644)
}

// Find returns a copy of the route for the subdomain and whether it exists.
func (s *Store) Find(subdomain string) (types.Route, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for i := range s.routes {
		if s.routes[i].Subdomain == subdomain {
			return s.routes[i], true
		}
	}
	return types.Route{}, false
}

// Snapshot returns the version and a copy of all routes.
func (s *Store) Snapshot() (int, []types.Route) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]types.Route, len(s.routes))
	copy(out, s.routes)
	return s.version, out
}

// Add registers a new route, returning ErrConflict if the subdomain exists.
func (s *Store) Add(r types.Route) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.routes {
		if s.routes[i].Subdomain == r.Subdomain {
			return ErrConflict
		}
	}
	s.routes = append(s.routes, r)
	return s.saveLocked()
}

// Delete removes a route by subdomain. Returns true if it existed.
func (s *Store) Delete(subdomain string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	found := false
	kept := s.routes[:0]
	for _, rt := range s.routes {
		if rt.Subdomain == subdomain {
			found = true
			continue
		}
		kept = append(kept, rt)
	}
	if !found {
		return false, nil
	}
	s.routes = kept
	return true, s.saveLocked()
}

// UpsertAgentRoute creates or updates an agent-mode route for the subdomain.
func (s *Store) UpsertAgentRoute(subdomain, agentID string, localPort int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.routes {
		if s.routes[i].Subdomain == subdomain {
			s.routes[i].Mode = types.ModeAgent
			s.routes[i].AgentID = agentID
			s.routes[i].LocalPort = localPort
			s.routes[i].Target = ""
			s.routes[i].Port = 0
			return s.saveLocked()
		}
	}
	s.routes = append(s.routes, types.Route{
		Subdomain: subdomain,
		Mode:      types.ModeAgent,
		AgentID:   agentID,
		LocalPort: localPort,
	})
	return s.saveLocked()
}

// DeleteAgentRoute removes an agent-mode route by subdomain. Returns true if removed.
func (s *Store) DeleteAgentRoute(subdomain string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.routes {
		if s.routes[i].Subdomain == subdomain && s.routes[i].Mode == types.ModeAgent {
			s.routes = append(s.routes[:i], s.routes[i+1:]...)
			return true, s.saveLocked()
		}
	}
	return false, nil
}
