// Package store keeps the packs, the parties and the chains of custody in memory.
//
// Reads hand back copies, so nothing a caller does to what it was given can reach the
// stored state. Writes happen under one write lock and either take effect completely or
// not at all: half a handover is worse than none, because the chain of custody is the
// only thing standing between a retired pack and an unlicensed shredder.
package store

import (
	"sort"
	"sync"

	"tici/internal/errs"
	"tici/internal/model"
)

// Seed is the data a fresh store starts with.
type Seed struct {
	Parties   []model.Party
	Packs     []model.Pack
	Custody   []model.CustodyEvent
	Manifests []model.Manifest
}

// Store is a thread-safe in-memory hold of everything the service tracks.
type Store struct {
	mu        sync.RWMutex
	parties   map[string]model.Party
	packs     map[string]model.Pack
	packOrder []string
	custody   map[string][]model.CustodyEvent
	manifests map[string]model.Manifest
	manOrder  []string
	readings  map[string][]model.Reading
	// generation rises every time the state changes.
	generation int
}

// New builds a store from seed data.
func New(seed Seed) *Store {
	s := &Store{
		parties:   make(map[string]model.Party, len(seed.Parties)),
		packs:     make(map[string]model.Pack, len(seed.Packs)),
		custody:   make(map[string][]model.CustodyEvent),
		manifests: make(map[string]model.Manifest, len(seed.Manifests)),
		readings:  make(map[string][]model.Reading),
	}
	for _, p := range seed.Parties {
		s.parties[p.ID] = p
	}
	for _, p := range seed.Packs {
		s.packs[p.ID] = p.Clone()
		s.packOrder = append(s.packOrder, p.ID)
	}
	for _, e := range seed.Custody {
		s.custody[e.PackID] = append(s.custody[e.PackID], e)
	}
	for id := range s.custody {
		model.SortCustody(s.custody[id])
	}
	for _, m := range seed.Manifests {
		s.manifests[m.ID] = m
		s.manOrder = append(s.manOrder, m.ID)
	}
	return s
}

// Generation is which version of the state the store currently holds.
func (s *Store) Generation() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.generation
}

// Parties lists every party, in id order.
func (s *Store) Parties() []model.Party {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]model.Party, 0, len(s.parties))
	for _, p := range s.parties {
		out = append(out, p)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// Party hands back one party.
func (s *Store) Party(id string) (model.Party, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	p, ok := s.parties[id]
	if !ok {
		return model.Party{}, errs.New(errs.CodeNotFound, "no party %q", id)
	}
	return p, nil
}

// Packs lists every pack, in the order they were seeded.
func (s *Store) Packs() []model.Pack {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]model.Pack, 0, len(s.packOrder))
	for _, id := range s.packOrder {
		out = append(out, s.packs[id].Clone())
	}
	return out
}

// Pack hands back a copy of one pack.
func (s *Store) Pack(id string) (model.Pack, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	p, ok := s.packs[id]
	if !ok {
		return model.Pack{}, errs.New(errs.CodeNotFound, "no pack %q", id)
	}
	return p.Clone(), nil
}

// Custody hands back a copy of one pack's chain of custody.
func (s *Store) Custody(packID string) []model.CustodyEvent {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return append([]model.CustodyEvent(nil), s.custody[packID]...)
}

// Manifests lists every manifest, in the order they were seeded.
func (s *Store) Manifests() []model.Manifest {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]model.Manifest, 0, len(s.manOrder))
	for _, id := range s.manOrder {
		out = append(out, s.manifests[id])
	}
	return out
}

// Manifest hands back one manifest.
func (s *Store) Manifest(id string) (model.Manifest, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	m, ok := s.manifests[id]
	if !ok {
		return model.Manifest{}, errs.New(errs.CodeNotFound, "no manifest %q", id)
	}
	return m, nil
}

// Readings hands back a copy of the bench readings taken for one pack.
func (s *Store) Readings(packID string) []model.Reading {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return append([]model.Reading(nil), s.readings[packID]...)
}

// AddReadings records bench readings that were actually taken.
func (s *Store) AddReadings(taken []model.Reading) {
	if len(taken) == 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, r := range taken {
		s.readings[r.PackID] = append(s.readings[r.PackID], r)
	}
	for id := range s.readings {
		model.SortReadings(s.readings[id])
	}
	s.generation++
}

// ClearReadings forgets the bench readings of one pack, which is what a re-measurement
// starts with.
func (s *Store) ClearReadings(packID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.readings, packID)
	s.generation++
}

// Transfer records one handover of a pack.
//
// A handover is refused unless the receiving party is one the regulator accepts, and a
// party that is to dismantle the pack must hold a hazardous-waste licence. The mass handed
// over is the pack's own mass: a chain that loses grams has lost material to somewhere
// nobody can name.
func (s *Store) Transfer(packID, toID, purpose string, day int) (model.CustodyEvent, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	pack, ok := s.packs[packID]
	if !ok {
		return model.CustodyEvent{}, errs.New(errs.CodeNotFound, "no pack %q", packID)
	}
	to, ok := s.parties[toID]
	if !ok {
		return model.CustodyEvent{}, errs.New(errs.CodeNotFound, "no party %q", toID)
	}
	if toID == pack.HolderID {
		return model.CustodyEvent{}, errs.New(errs.CodeConflict,
			"pack %s is already held by %s", packID, toID)
	}
	if day <= 0 {
		return model.CustodyEvent{}, errs.New(errs.CodeBadRequest, "day %d must be positive", day)
	}
	if !to.Whitelisted {
		return model.CustodyEvent{}, errs.New(errs.CodeUnprocessable,
			"party %s is not on the regulator's list of accepted destinations", toID)
	}
	if to.Kind == model.KindDismantler && to.Licence == "" {
		return model.CustodyEvent{}, errs.New(errs.CodeUnprocessable,
			"party %s may not take a pack for dismantling without a hazardous-waste licence", toID)
	}
	events := s.custody[packID]
	if len(events) > 0 && day < events[len(events)-1].Day {
		return model.CustodyEvent{}, errs.New(errs.CodeUnprocessable,
			"day %d is before the previous handover on day %d", day, events[len(events)-1].Day)
	}

	event := model.CustodyEvent{
		Seq:     len(events) + 1,
		PackID:  packID,
		FromID:  pack.HolderID,
		ToID:    toID,
		Purpose: purpose,
		Day:     day,
		MassG:   pack.MassG,
	}
	s.custody[packID] = append(events, event)
	pack.HolderID = toID
	pack.Version++
	s.packs[packID] = pack
	s.generation++
	return event, nil
}

// UpdateManifest records what happened when a manifest was filed.
func (s *Store) UpdateManifest(id string, state model.ManifestState, receiptID string, attempts int, note string) (model.Manifest, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	m, ok := s.manifests[id]
	if !ok {
		return model.Manifest{}, errs.New(errs.CodeNotFound, "no manifest %q", id)
	}
	m.State = state
	m.ReceiptID = receiptID
	m.Attempts = attempts
	m.Note = note
	s.manifests[id] = m
	s.generation++
	return m, nil
}
