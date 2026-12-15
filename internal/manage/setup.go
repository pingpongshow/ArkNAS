package manage

import (
	"os"
	"sync"

	"arrayinspect/internal/users"
)

// Setup knows whether the server is new. Until there is an administrator, whoever opens its
// pages first chooses one, and the server's own screen says where they are.
type Setup struct {
	// Failed is there if the settings couldn't be read from the stick. The server isn't new then.
	Failed string
	People func() (*users.Manager, error)
	// Show puts a text on the server's own screen; "" takes it away.
	Show func(new bool)

	mu    sync.Mutex
	shown bool
}

// Needed says whether there is no administrator yet.
func (s *Setup) Needed() (bool, error) {
	if _, err := os.Stat(s.Failed); err == nil {
		return false, nil
	}
	m, err := s.People()
	if err != nil {
		return false, err
	}
	for _, u := range m.List() {
		if u.Role == users.Admin && u.Password {
			return false, nil
		}
	}
	return true, nil
}

// Tick says on the screen that the server is new, as long as it is.
func (s *Setup) Tick() error {
	need, err := s.Needed()
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if need != s.shown {
		s.shown = need
		s.Show(need)
	}
	return nil
}
