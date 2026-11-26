// O pacote clock transforma o "agora" numa dependência: a produção usa o relógio de
// verdade; os testes usam um fixo ou um manual, e pulam dias em milissegundos.
package clock

import (
	"sync"
	"time"
)

// Clock informa a hora.
type Clock interface {
	Now() time.Time
}

// Real é o relógio do sistema.
type Real struct{}

// Now devolve time.Now().
func (Real) Now() time.Time { return time.Now() }

// Fixed devolve sempre T.
type Fixed struct{ T time.Time }

// Now devolve T.
func (f Fixed) Now() time.Time { return f.T }

// Manual é um relógio que o teste move. Pode ser usado por várias goroutines ao mesmo tempo.
type Manual struct {
	mu sync.Mutex
	t  time.Time
}

// NewManual começa em t.
func NewManual(t time.Time) *Manual { return &Manual{t: t} }

// Now devolve a hora manual atual.
func (m *Manual) Now() time.Time {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.t
}

// Set pula para t.
func (m *Manual) Set(t time.Time) {
	m.mu.Lock()
	m.t = t
	m.mu.Unlock()
}

// Advance anda d para frente.
func (m *Manual) Advance(d time.Duration) {
	m.mu.Lock()
	m.t = m.t.Add(d)
	m.mu.Unlock()
}
