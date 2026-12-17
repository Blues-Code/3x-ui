package devicews

import (
	"net/netip"
	"strings"
	"sync"
)

type sessionMeter struct {
	mu                    sync.Mutex
	report                func(string, int64, int64, bool)
	up, down              int64
	opened, ready         bool
	domain                string
	offset, command, size int
	name                  [254]byte
}

func (m *sessionMeter) record(b []byte, upload bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if upload {
		m.up += int64(len(b))
		if !m.ready {
			m.ready = m.consume(b)
		}
	} else {
		m.down += int64(len(b))
	}
	if m.ready {
		m.flush()
	}
}

// Called under mu or after both relays exit, before session cleanup.
func (m *sessionMeter) flush() {
	if m.up == 0 && m.down == 0 {
		return
	}
	m.report(m.domain, m.up, m.down, !m.opened && m.up > 0)
	m.opened = m.opened || m.up > 0
	m.up, m.down = 0, 0
}

// consume stops at the destination. The gateway already verified version 0.
func (m *sessionMeter) consume(b []byte) bool {
	for _, v := range b {
		i := m.offset
		m.offset++
		if i < 17 {
			continue
		}
		if i == 17 {
			m.command = 18 + int(v)
			continue
		}
		switch i - m.command {
		case 0:
			if v != 1 && v != 2 {
				return true
			}
		case 3:
			if v != 2 {
				return true
			}
		case 4:
			m.size = int(v)
			if m.size == 0 || m.size > len(m.name) {
				return true
			}
		default:
			j := i - m.command - 5
			if j < 0 {
				continue
			}
			m.name[j] = v
			if j+1 == m.size {
				m.domain = normalizeDomain(string(m.name[:m.size]))
				return true
			}
		}
	}
	return false
}

func normalizeDomain(s string) string {
	s = strings.TrimSuffix(s, ".")
	if len(s) > 253 {
		return ""
	}
	if _, err := netip.ParseAddr(s); err == nil {
		return ""
	}
	for _, label := range strings.Split(s, ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return ""
		}
		for _, c := range label {
			if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-') {
				return ""
			}
		}
	}
	return strings.ToLower(s)
}
