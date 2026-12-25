package account

import (
	"context"
	"sync"
	"time"

	"github.com/jmbustos1/remote-dev-access/core/signaling"
)

// MemStore es un Store en memoria (servidor local y tests). Los dispositivos viven en
// el MemStore de la señalización: es la misma "tabla".
type MemStore struct {
	*signaling.MemStore

	mu       sync.Mutex
	accounts map[string]Account
	byEmail  map[string]string
	tokens   map[string]memToken
	enrolls  map[string]Enrollment
	hits     map[string][]time.Time
}

type memToken struct {
	value string
	exp   int64
}

func NewMemStore(devices *signaling.MemStore) *MemStore {
	return &MemStore{MemStore: devices, accounts: map[string]Account{}, byEmail: map[string]string{},
		tokens: map[string]memToken{}, enrolls: map[string]Enrollment{}, hits: map[string][]time.Time{}}
}

func (m *MemStore) CreateAccount(_ context.Context, a Account) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.byEmail[a.Email]; ok {
		return ErrExists
	}
	m.accounts[a.ID], m.byEmail[a.Email] = a, a.ID
	return nil
}

func (m *MemStore) Account(_ context.Context, id string) (Account, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	a, ok := m.accounts[id]
	if !ok {
		return Account{}, ErrNotFound
	}
	return a, nil
}

func (m *MemStore) AccountByEmail(_ context.Context, email string) (Account, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	a, ok := m.accounts[m.byEmail[email]]
	if !ok {
		return Account{}, ErrNotFound
	}
	return a, nil
}

func (m *MemStore) UpdateAccount(_ context.Context, a Account) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.accounts[a.ID]; !ok {
		return ErrNotFound
	}
	m.accounts[a.ID] = a
	return nil
}

func (m *MemStore) PutToken(_ context.Context, kind, hash, value string, exp int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.tokens[kind+"#"+hash] = memToken{value, exp}
	return nil
}

func (m *MemStore) Token(_ context.Context, kind, hash string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.tokens[kind+"#"+hash]
	if !ok || time.Now().Unix() > t.exp {
		return "", ErrNotFound
	}
	return t.value, nil
}

func (m *MemStore) DeleteToken(_ context.Context, kind, hash string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.tokens, kind+"#"+hash)
	return nil
}

func (m *MemStore) PutEnrollment(_ context.Context, e Enrollment) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.enrolls[e.CodeHash] = e
	return nil
}

func (m *MemStore) Enrollment(_ context.Context, codeHash string) (Enrollment, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	e, ok := m.enrolls[codeHash]
	if !ok {
		return Enrollment{}, ErrNotFound
	}
	return e, nil
}

func (m *MemStore) EnrollmentByUserCode(_ context.Context, userCode string) (Enrollment, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, e := range m.enrolls {
		if e.UserCode == userCode {
			return e, nil
		}
	}
	return Enrollment{}, ErrNotFound
}

func (m *MemStore) Hit(_ context.Context, key string, window time.Duration) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now()
	keep := m.hits[key][:0]
	for _, t := range m.hits[key] {
		if now.Sub(t) < window {
			keep = append(keep, t)
		}
	}
	m.hits[key] = append(keep, now)
	return len(m.hits[key]), nil
}
