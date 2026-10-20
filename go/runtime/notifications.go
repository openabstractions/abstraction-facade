package runtime

import (
	"context"
	"errors"
	"time"

	asks "github.com/openabstractions/abstraction-asks/go"
	askswire "github.com/openabstractions/abstraction-asks/go/abstraction/asks/api"
	asksservice "github.com/openabstractions/abstraction-asks/go/application"
	identity "github.com/openabstractions/abstraction-identity"
	job "github.com/openabstractions/abstraction-job/go"
	watch "github.com/openabstractions/abstraction-watch/go"
)

// operationOwner confirms that the job host accepted operationID in the
// scope it binds for this caller (ASK-N1). A program the job policy refuses
// owns no operation.
func (h *jobHost) operationOwner(_ context.Context, peer *identity.Peer, operationID string) error {
	binding, err := h.authorizeBinding(peer)
	if err != nil {
		return asksservice.ErrOperationNotOwned
	}
	owned, err := h.provider.OperationOwnedByBinding(operationID, binding)
	if err != nil {
		return err
	}
	if !owned {
		return asksservice.ErrOperationNotOwned
	}
	return nil
}

// postEndedOperations posts each operation_end notification once the job host
// reports its operation terminal (ASK-N1). It reads when the job store changes
// or the Book's notifications change: the store's change events carry this
// process's writes at once, another process's through the folder notification,
// and the store's safety signal. A notification whose operation this host does
// not hold stays scheduled until it expires.
func (h *Host) postEndedOperations(ctx context.Context) {
	store, err := job.NewFileStore(h.jobs.root)
	if err != nil {
		h.report(err)
		return
	}
	changes := store.WatchChanges()
	defer changes.Close()
	ctx, cancel := context.WithCancel(ctx)
	scheduled := make(chan struct{}, 1)
	followed := make(chan struct{})
	go func() {
		defer close(followed)
		followNotifications(ctx, h.questionBook, scheduled, h.report)
	}()
	defer func() { cancel(); <-followed }()
	followEnded(ctx, changes.Changes(), scheduled, h.postEndedOnce)
}

// followEnded runs post once, then again after every store or Book signal,
// until ctx ends or the store's events close.
func followEnded(ctx context.Context, store, book <-chan struct{}, post func()) {
	for {
		post()
		select {
		case <-ctx.Done():
			return
		case _, open := <-store:
			if !open {
				return
			}
		case <-book:
		}
	}
}

// notificationChanges is how many Book changes one read takes.
const notificationChanges = 256

// followNotifications signals each change to the Book's notifications, so a
// notification scheduled after its operation ended posts without waiting for
// the next store change (ASK-O18's change log). A Book that cannot be followed
// is reported, and the store's events still post its notifications.
func followNotifications(ctx context.Context, book *asks.Book, signal chan<- struct{}, report func(error)) {
	notifications := func(kind asks.OccurrenceKind) bool { return kind == askswire.OccurrenceKindNotification }
	_, cursor, err := book.ChangesAfter(asks.OccurrenceCursor{}, 0, notifications)
	if err != nil {
		report(err)
		return
	}
	gate := book.ChangeGate()
	// This in-process follower has no caller budget: its wait ends on a Book
	// change or ctx, never on a clock.
	follow := watch.WithParkedWait(ctx, time.Time{})
	for {
		changed := false
		outcome, err := gate.Wait(follow, watch.MaxWait, watch.Probe{
			Read: func() (bool, error) {
				found, next, err := book.ChangesAfter(cursor, notificationChanges, notifications)
				if errors.Is(err, asks.ErrOccurrenceGap) {
					// Changes were dropped: read the present again.
					_, next, err = book.ChangesAfter(asks.OccurrenceCursor{}, 0, notifications)
					found = nil
					changed = true
				}
				if err != nil {
					return false, err
				}
				cursor = next
				changed = changed || len(found) > 0
				return changed, nil
			},
			Recheck: func() error { return nil },
		})
		switch {
		case ctx.Err() != nil:
			return
		case err != nil:
			report(err)
			return
		case outcome == watch.Failed:
			report(gate.Cause())
			return
		case outcome == watch.Busy:
			report(errors.New("asks: no change waiter left to follow notifications"))
			return
		}
		if changed {
			select {
			case signal <- struct{}{}:
			default:
			}
		}
	}
}

func (h *Host) postEndedOnce() {
	postEnded(h.questionBook, h.jobs.provider.OperationEnded, h.report)
}

// postEnded posts each scheduled notification whose operation ended.
func postEnded(book *asks.Book, ended func(operationID string) (bool, bool, error), report func(error)) {
	scheduled, err := book.ScheduledNotifications()
	if err != nil {
		report(err)
		return
	}
	for _, n := range scheduled {
		done, found, err := ended(n.OperationID)
		if err != nil {
			report(err)
			continue
		}
		if !found || !done {
			continue
		}
		if _, err := book.PostScheduledNotification(n.ID); err != nil {
			report(err)
		}
	}
}

func (h *Host) report(err error) {
	if err != nil && h.onError != nil && !errors.Is(err, context.Canceled) {
		h.onError(err)
	}
}
