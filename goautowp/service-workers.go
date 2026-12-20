package goautowp

import (
	"context"
	"errors"
	"fmt"
	"runtime/debug"
	"sync"
)

var (
	errWorkerExited = errors.New("worker exited before shutdown")
	errWorkerPanic  = errors.New("worker panicked")
)

type serviceWorkers struct {
	listeners  sync.WaitGroup
	background sync.WaitGroup
	quit       chan bool
	failed     chan struct{}
	first      sync.Once
	failure    error
}

func newServiceWorkers() *serviceWorkers {
	return &serviceWorkers{quit: make(chan bool), failed: make(chan struct{})}
}

func (s *serviceWorkers) run(group *sync.WaitGroup, name string, fn func() error) {
	group.Go(func() {
		defer func() {
			if value := recover(); value != nil {
				s.fail(fmt.Errorf("%s: %w: %v\n%s", name, errWorkerPanic, value, debug.Stack()))
			}
		}()

		err := fn()
		if err == nil {
			select {
			case <-s.quit:
				return
			default:
				err = errWorkerExited
			}
		}

		s.fail(fmt.Errorf("%s: %w", name, err))
	})
}

func (s *serviceWorkers) fail(err error) {
	s.first.Do(func() {
		s.failure = err
		close(s.failed)
	})
}

func (s *serviceWorkers) wait(ctx context.Context, shutdown <-chan bool, stopBackground context.CancelFunc) error {
	select {
	case <-shutdown:
	case <-ctx.Done():
	case <-s.failed:
	}

	// Drain requests before flushing the last picture views.
	close(s.quit)
	s.listeners.Wait()
	stopBackground()
	s.background.Wait()

	return s.failure
}
