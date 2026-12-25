package messaging

import (
	"context"

	"github.com/autowp/goautowp/internal/logging"
)

// StartReadNotifications runs once before the repository is shared. Only live
// refresh hints are queued. The read flags have already been committed.
func (s *Repository) StartReadNotifications(ctx context.Context) func() {
	const capacity = 256

	s.reads = make(chan wsEvent, capacity)
	ctx, cancel := context.WithCancel(ctx)

	done := make(chan struct{})
	go func() {
		defer close(done)

		for {
			select {
			case <-ctx.Done():
				return
			case event := <-s.reads:
				s.publishRead(ctx, event)
			}
		}
	}()

	return func() { cancel(); <-done }
}

func (s *Repository) enqueueRead(ctx context.Context, userID int64) {
	source, _ := ctx.Value(originKey{}).(*origin)
	select {
	case s.reads <- wsEvent{UserIDs: []int64{userID}, Origin: source}:
	default:
		logging.Warnf("message read notification queue full")
	}
}

func (s *Repository) publishRead(ctx context.Context, event wsEvent) {
	if event.Origin != nil {
		ctx = context.WithValue(ctx, originKey{}, event.Origin)
	}

	notify, cancel := context.WithTimeout(ctx, listChangeTimeout)
	defer cancel()

	if err := s.listChangedCallback(notify, event.UserIDs); err != nil {
		logging.Errorf("publish read notification: %s", err)
	}
}
