// Package agents manages registered tunagent identities (id, name, hashed token)
// and their persistence to a JSON file. Live WebSocket sessions are managed
// separately by the tunnel package.
package agents

import (
	"encoding/json"
	"log"
	"os"
	"sync"
	"time"

	"tunapi/pkg/types"
)

// Agent is a registered tunagent identity.
type Agent struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	TokenHash string    `json:"-"` // never exposed in API JSON
	Online    bool      `json:"online"`
	LastSeen  time.Time `json:"lastSeen"`
}

// Store manages agent registration and persistence.
type Store struct {
	mu        sync.RWMutex
	file      string
	agents    map[string]*Agent // id -> agent
	byName    map[string]*Agent // name -> agent
	nameIndex map[string]string // name -> id
}

// NewStore creates an empty Store backed by the given file.
func NewStore(file string) *Store {
	return &Store{
		file:      file,
		agents:    make(map[string]*Agent),
		byName:    make(map[string]*Agent),
		nameIndex: make(map[string]string),
	}
}

// Register creates (or replaces by name) an agent with the given token hash.
func (s *Store) Register(name, tokenHash string) *Agent {
	s.mu.Lock()
	defer s.mu.Unlock()

	if oldID, ok := s.nameIndex[name]; ok {
		delete(s.agents, oldID)
	}

	a := &Agent{
		ID:        types.GenerateID("ag"),
		Name:      name,
		TokenHash: tokenHash,
		Online:    true,
		LastSeen:  time.Now(),
	}
	s.agents[a.ID] = a
	s.byName[name] = a
	s.nameIndex[name] = a.ID
	return a
}

// Remove deletes an agent by id. Returns the removed agent (or nil).
func (s *Store) Remove(id string) *Agent {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, ok := s.agents[id]
	if !ok {
		return nil
	}
	delete(s.agents, id)
	delete(s.byName, a.Name)
	delete(s.nameIndex, a.Name)
	return a
}

// SetOnline updates an agent's online flag and last-seen time.
func (s *Store) SetOnline(id string, online bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if a, ok := s.agents[id]; ok {
		a.Online = online
		a.LastSeen = time.Now()
	}
}

// Touch updates an agent's last-seen time.
func (s *Store) Touch(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if a, ok := s.agents[id]; ok {
		a.LastSeen = time.Now()
	}
}

// Get returns the agent by id (or nil).
func (s *Store) Get(id string) *Agent {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.agents[id]
}

// GetByName returns the agent by name (or nil).
func (s *Store) GetByName(name string) *Agent {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.byName[name]
}

// List returns a snapshot slice of all agents.
func (s *Store) List() []*Agent {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]*Agent, 0, len(s.agents))
	for _, a := range s.agents {
		out = append(out, a)
	}
	return out
}

// ValidateToken reports whether the raw token matches the agent's stored hash.
func (s *Store) ValidateToken(id, token string) bool {
	a := s.Get(id)
	if a == nil {
		return false
	}
	return types.HashToken(token) == a.TokenHash
}

type persistFormat struct {
	Agents []persistAgent `json:"agents"`
}

type persistAgent struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	TokenHash string `json:"tokenHash"`
	Online    bool   `json:"online"`
	LastSeen  string `json:"lastSeen"`
}

// Load reads agents from the backing file (offline by default).
func (s *Store) Load() {
	data, err := os.ReadFile(s.file)
	if err != nil {
		if !os.IsNotExist(err) {
			log.Printf("agents load: %v", err)
		}
		return
	}
	var stored persistFormat
	if err := json.Unmarshal(data, &stored); err != nil {
		log.Printf("agents load: invalid JSON: %v", err)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, a := range stored.Agents {
		agent := &Agent{ID: a.ID, Name: a.Name, TokenHash: a.TokenHash, Online: false}
		s.agents[a.ID] = agent
		s.byName[a.Name] = agent
		s.nameIndex[a.Name] = a.ID
	}
	log.Printf("loaded %d agents from %s", len(stored.Agents), s.file)
}

// Save writes all agents to the backing file.
func (s *Store) Save() {
	if s.file == "" {
		return
	}
	s.mu.RLock()
	stored := persistFormat{Agents: make([]persistAgent, 0, len(s.agents))}
	for _, a := range s.agents {
		stored.Agents = append(stored.Agents, persistAgent{
			ID:        a.ID,
			Name:      a.Name,
			TokenHash: a.TokenHash,
			Online:    a.Online,
			LastSeen:  a.LastSeen.Format(time.RFC3339),
		})
	}
	s.mu.RUnlock()

	data, err := json.MarshalIndent(stored, "", "  ")
	if err != nil {
		log.Printf("agents save: marshal error: %v", err)
		return
	}
	if err := os.WriteFile(s.file, data, 0o644); err != nil {
		log.Printf("agents save: write error: %v", err)
	}
}
