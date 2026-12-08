package alert

import (
	"context"
	"time"
)

// WorkerInterval is how often the delivery worker polls for due deliveries.
const WorkerInterval = 30 * time.Second

// dispatch creates any missing delivery rows and wakes the worker.
// See docs/spec/07-alerts-control.md § Dispatch and delivery.
func (m *Manager) dispatch(ctx context.Context) error {
	// TODO(M8)
	select {
	case m.wake <- struct{}{}:
	default:
	}
	return nil
}

// RunWorker sends due deliveries until ctx is cancelled.
func (m *Manager) RunWorker(ctx context.Context) {
	ticker := time.NewTicker(WorkerInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-m.wake:
		}
		if err := m.deliverDue(ctx); err != nil {
			m.Log.Error("alert delivery", "err", err)
		}
	}
}

// deliverDue sends pending deliveries whose next_attempt_at has passed.
func (m *Manager) deliverDue(ctx context.Context) error {
	// TODO(M8): Store.DueDeliveries → Sender.SendAlert → update status /
	// attempts / next_attempt_at (RetryDelays), failed after MaxAttempts.
	return nil
}
