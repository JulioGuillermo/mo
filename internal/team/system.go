package team

import "sync"

// System is the system prompt the subagent factory builds from, held in
// place so a running session can refresh it for the subagents made after.
type System struct {
	mu   sync.Mutex
	text string
}

// NewSystem is a System holding text.
func NewSystem(text string) *System { return &System{text: text} }

// Set keeps in place the system prompt future subagents are built from.
func (s *System) Set(text string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.text = text
}

// Get is the system prompt the factory reads when it makes a subagent.
func (s *System) Get() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.text
}
