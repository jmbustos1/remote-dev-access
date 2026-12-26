package signaling

import (
	"context"
	"strings"
	"sync"
	"time"
)

// MemStore es un Store en memoria (servidor local y tests).
type MemStore struct {
	mu      sync.Mutex
	devices map[string]Device // por ID completo
	conns   map[string]Conn   // por conexión
	byAddr  map[string]string // Addr → conexión activa
}

func NewMemStore(devices ...Device) *MemStore {
	m := &MemStore{devices: map[string]Device{}, conns: map[string]Conn{}, byAddr: map[string]string{}}
	for _, d := range devices {
		m.devices[d.ID()] = d
	}
	return m
}

func (m *MemStore) Device(_ context.Context, id string) (Device, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	d, ok := m.devices[id]
	if !ok {
		return Device{}, ErrNotFound
	}
	return d, nil
}

func (m *MemStore) Devices(_ context.Context, account string) ([]DeviceStatus, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []DeviceStatus
	for id, d := range m.devices {
		if d.Account != account || d.Revoked {
			continue
		}
		_, online := m.byAddr[id]
		out = append(out, DeviceStatus{Name: d.Name, Kind: d.Kind, Online: online, Key: d.PubKey})
	}
	return out, nil
}

func (m *MemStore) PutConn(_ context.Context, connID string, c Conn) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.conns[connID] = c
	return nil
}

func (m *MemStore) Conn(_ context.Context, connID string) (Conn, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	c, ok := m.conns[connID]
	if !ok {
		return Conn{}, ErrNotFound
	}
	return c, nil
}

func (m *MemStore) Activate(_ context.Context, connID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	c, ok := m.conns[connID]
	if !ok {
		return ErrNotFound
	}
	c.Pending, c.Nonce = false, nil
	m.conns[connID] = c
	if old, ok := m.byAddr[c.Addr]; ok && old != connID {
		delete(m.conns, old) // un agente, una conexión: la nueva reemplaza a la vieja
	}
	m.byAddr[c.Addr] = connID
	if d, ok := m.devices[c.Device]; ok {
		d.LastSeen = time.Now().Unix()
		m.devices[c.Device] = d
	}
	return nil
}

func (m *MemStore) ClearConnection(_ context.Context, connID string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	c, ok := m.conns[connID]
	if !ok {
		return "", ErrNotFound
	}
	delete(m.conns, connID)
	if m.byAddr[c.Addr] == connID {
		delete(m.byAddr, c.Addr)
	}
	return c.Addr, nil
}

func (m *MemStore) ConnectionOf(_ context.Context, addr string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	c, ok := m.byAddr[addr]
	if !ok {
		return "", ErrNotFound
	}
	return c, nil
}

func (m *MemStore) AccountConns(_ context.Context, account string) ([]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []string
	for id, c := range m.conns {
		if c.Account == account && !c.Pending {
			out = append(out, id)
		}
	}
	return out, nil
}

// ── Lo que sigue lo usa el servicio de cuentas (core/account) en local y en tests ──

// PutDevice crea o reemplaza un dispositivo. Con ifNew, falla si ya existe.
func (m *MemStore) PutDevice(_ context.Context, d Device, ifNew bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.devices[d.ID()]; ok && ifNew {
		return ErrExists
	}
	m.devices[d.ID()] = d
	return nil
}

// DeleteDevice borra un dispositivo y corta sus conexiones.
func (m *MemStore) DeleteDevice(_ context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.devices, id)
	m.dropLocked(id)
	return nil
}

// DropConnections olvida las conexiones de un dispositivo (agente y clientes): sus
// próximos mensajes se rechazan y deja de ser alcanzable.
func (m *MemStore) DropConnections(_ context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.dropLocked(id)
	return nil
}

func (m *MemStore) dropLocked(id string) {
	for connID, c := range m.conns {
		if c.Device == id {
			delete(m.conns, connID)
		}
	}
	for addr := range m.byAddr {
		if addr == id || strings.HasPrefix(addr, id+"~") {
			delete(m.byAddr, addr)
		}
	}
}

// AccountDevices devuelve los registros completos de una cuenta y cuáles están en línea.
func (m *MemStore) AccountDevices(_ context.Context, account string) ([]Device, map[string]bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []Device
	online := map[string]bool{}
	for id, d := range m.devices {
		if d.Account != account {
			continue
		}
		out = append(out, d)
		_, online[d.Name] = m.byAddr[id]
	}
	return out, online, nil
}
