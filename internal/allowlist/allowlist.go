// Package allowlist controls which direct-mode proxy targets are permitted.
// Entries may be exact IPs/hostnames or CIDR ranges. Entries seeded from the
// environment are static; entries added at runtime (or loaded from the persist
// file) are "dynamic" and are the only ones written back to disk.
package allowlist

import (
	"encoding/json"
	"fmt"
	"log"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// List is a concurrency-safe allowlist with file persistence for dynamic entries.
type List struct {
	mu      sync.RWMutex
	file    string
	exact   map[string]struct{}
	cidrs   []*net.IPNet
	dynamic []string // entries added at runtime / loaded from file (persisted)
}

type fileFormat struct {
	Version int      `json:"version"`
	Entries []string `json:"entries"`
}

// New builds a List from a raw comma-separated seed (e.g. "127.0.0.1,192.168.1.0/24")
// and a persist file. Dynamic entries from the file are loaded on top of the seed.
func New(rawSeed, file string) *List {
	l := &List{
		file:  file,
		exact: make(map[string]struct{}),
	}
	for _, p := range strings.Split(rawSeed, ",") {
		l.addLocked(strings.ToLower(strings.TrimSpace(p)))
	}
	l.loadFile()
	return l
}

// addLocked inserts an entry (exact or CIDR). Caller must hold the write lock.
// It does NOT record the entry as dynamic.
func (l *List) addLocked(entry string) {
	if entry == "" {
		return
	}
	if _, cidr, err := net.ParseCIDR(entry); err == nil {
		l.cidrs = append(l.cidrs, cidr)
		return
	}
	l.exact[entry] = struct{}{}
}

func (l *List) loadFile() {
	data, err := os.ReadFile(l.file)
	if err != nil {
		return
	}
	var ff fileFormat
	if err := json.Unmarshal(data, &ff); err != nil {
		log.Printf("warning: invalid allowlist file: %v", err)
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, e := range ff.Entries {
		e = strings.ToLower(strings.TrimSpace(e))
		l.addLocked(e)
		l.dynamic = append(l.dynamic, e)
	}
	log.Printf("loaded %d dynamic allowlist entries", len(ff.Entries))
}

func (l *List) saveFile() error {
	l.mu.RLock()
	entries := make([]string, len(l.dynamic))
	copy(entries, l.dynamic)
	l.mu.RUnlock()

	data, err := json.MarshalIndent(fileFormat{Version: 1, Entries: entries}, "", "  ")
	if err != nil {
		return err
	}
	if dir := filepath.Dir(l.file); dir != "" {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	return os.WriteFile(l.file, data, 0o644)
}

// Entries returns a sorted snapshot of all allowlist entries (exact + CIDR).
func (l *List) Entries() []string {
	l.mu.RLock()
	defer l.mu.RUnlock()
	res := make([]string, 0, len(l.exact)+len(l.cidrs))
	for k := range l.exact {
		res = append(res, k)
	}
	for _, c := range l.cidrs {
		res = append(res, c.String())
	}
	sort.Strings(res)
	return res
}

// Add inserts a dynamic entry and persists it.
func (l *List) Add(entry string) error {
	entry = strings.ToLower(strings.TrimSpace(entry))
	if entry == "" {
		return fmt.Errorf("entry required")
	}
	l.mu.Lock()
	l.addLocked(entry)
	l.dynamic = append(l.dynamic, entry)
	l.mu.Unlock()
	return l.saveFile()
}

// Remove deletes an entry (exact or CIDR). Returns true if it was present.
func (l *List) Remove(entry string) (bool, error) {
	entry = strings.ToLower(strings.TrimSpace(entry))
	l.mu.Lock()
	removed := false
	if _, ok := l.exact[entry]; ok {
		delete(l.exact, entry)
		removed = true
	} else if _, target, err := net.ParseCIDR(entry); err == nil {
		for i, c := range l.cidrs {
			if c.String() == target.String() {
				l.cidrs = append(l.cidrs[:i], l.cidrs[i+1:]...)
				removed = true
				break
			}
		}
	}
	if removed {
		l.dynamic = filterOut(l.dynamic, entry)
	}
	l.mu.Unlock()
	if !removed {
		return false, nil
	}
	return true, l.saveFile()
}

// Validate checks that a direct-mode target/port is permitted.
func (l *List) Validate(target string, port int) error {
	t := strings.ToLower(strings.TrimSpace(target))
	if t == "" {
		return fmt.Errorf("target is required")
	}
	if port < 1 || port > 65535 {
		return fmt.Errorf("port out of range")
	}
	if _, err := strconv.Atoi(t); err == nil {
		return fmt.Errorf("numeric host without dots is not allowed")
	}

	l.mu.RLock()
	hasRules := len(l.exact) > 0 || len(l.cidrs) > 0
	_, exactOK := l.exact[t]
	cidrs := l.cidrs
	l.mu.RUnlock()

	if hasRules && !exactOK {
		ip := net.ParseIP(t)
		cidrOK := false
		if ip != nil {
			for _, cidr := range cidrs {
				if cidr.Contains(ip) {
					cidrOK = true
					break
				}
			}
		}
		if !cidrOK {
			return fmt.Errorf("target not allowed; set TUNAPI_ALLOWED_TARGETS or POST /allowlist")
		}
	}

	if ip := net.ParseIP(t); ip != nil {
		if ip.IsMulticast() || ip.IsUnspecified() {
			return fmt.Errorf("invalid target ip")
		}
	}
	return nil
}

func filterOut(ss []string, exclude string) []string {
	out := ss[:0]
	for _, s := range ss {
		if s != exclude {
			out = append(out, s)
		}
	}
	return out
}
