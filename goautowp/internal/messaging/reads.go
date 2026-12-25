package messaging

import (
	"context"

	"github.com/autowp/goautowp/internal/logging"
)

// StartListNotifications runs once before the repository is shared. Only live
// refresh hints are queued. The changes have already been committed.
func (s *Repository) StartListNotifications(ctx context.Context) func() {
	const capacity = 256

	s.notifications = make(chan wsEvent, capacity)
	ctx, cancel := context.WithCancel(ctx)

	done := make(chan struct{})
	go func() {
		defer close(done)

		for {
			select {
			case <-ctx.Done():
				return
			case event := <-s.notifications:
				s.publishListChange(ctx, event)
			}
		}
	}()

	return func() { cancel(); <-done }
}

func (s *Repository) notifyLists(ctx context.Context, ids []int64, scope string) {
	if s.listChangedCallback == nil || len(ids) == 0 {
		return
	}

	source, _ := ctx.Value(originKey{}).(*origin)
	event := wsEvent{UserIDs: ids, Origin: source, Scope: scope}
	// Non-server processes have no lifecycle worker.
	if s.notifications == nil {
		s.publishListChange(context.WithoutCancel(ctx), event)

		return
	}

	select {
	case s.notifications <- event:
	default:
		logging.Warnf("message notification queue full")
	}
}

func (s *Repository) publishListChange(ctx context.Context, event wsEvent) {
	if event.Origin != nil {
		ctx = context.WithValue(ctx, originKey{}, event.Origin)
	}

	ctx = context.WithValue(ctx, scopeKey{}, event.Scope)

	notify, cancel := context.WithTimeout(ctx, listChangeTimeout)
	defer cancel()

	if err := s.listChangedCallback(notify, event.UserIDs); err != nil {
		logging.Errorf("publish message notification: %s", err)
	}
}
