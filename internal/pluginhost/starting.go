package pluginhost

import "context"

// Starting is a host that starts while the rest of dev or build does, for
// the compiler to wait for when it first needs it.
type Starting struct {
	done chan struct{} // closed once Start has returned
	h    *Host
	err  error
}

// StartInBackground starts a host with o, as Start does, without waiting
// for it.
func StartInBackground(ctx context.Context, o Options) *Starting {
	s := &Starting{done: make(chan struct{})}
	go func() {
		defer close(s.done)
		s.h, s.err = Start(ctx, o)
	}()
	return s
}

// Host waits for the host to have started.
func (s *Starting) Host(ctx context.Context) (*Host, error) {
	select {
	case <-s.done:
		return s.h, s.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// Close waits for the host to have started, or failed to, and closes it.
func (s *Starting) Close() error {
	<-s.done
	if s.h == nil {
		return nil // Start, failing, closed what it had started
	}
	return s.h.Close()
}
