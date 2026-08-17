package modelstore

import "sync"

type Store struct {
	mu     sync.RWMutex
	models map[int64]string
}

func New() *Store {
	return &Store{models: make(map[int64]string)}
}

func (s *Store) Get(userID int64) (string, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	model, ok := s.models[userID]
	return model, ok
}

func (s *Store) Set(userID int64, model string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.models[userID] = model
}
