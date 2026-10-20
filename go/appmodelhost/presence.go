package appmodelhost

import (
	"context"
	"errors"
	"fmt"
	facade "github.com/openabstractions/abstraction-facade/go"
	wire "github.com/openabstractions/abstraction-facade/go/abstraction/facade"
	applications "github.com/openabstractions/abstraction-facade/go/abstraction/facade/applications"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// ServeOwned announces through the caller-selected native applications@3 owner,
// uses its service-issued instance, renews its lease, and withdraws on shutdown.
// It performs no registration. A missing/forbidden/uncertain announcement refuses
// startup; it never fabricates an instance or retries a lost initial reply.
func ServeOwned(ctx context.Context, machine *facade.Machine, library, application, version string, input io.ReadCloser, output io.WriteCloser) error {
	if input == nil || output == nil {
		return errors.New("owned host requires both streams")
	}
	defer input.Close()
	defer output.Close()
	if err := nativePlatformError(); err != nil {
		return err
	}
	if !filepath.IsAbs(library) {
		return errors.New("AppModel library must be absolute")
	}
	if info, err := os.Stat(library); err != nil {
		return err
	} else if !info.Mode().IsRegular() {
		return errors.New("AppModel library must be an ordinary file")
	}
	if machine == nil {
		return errors.New("owned host requires a selected native runtime")
	}
	startup, cancel := context.WithTimeout(ctx, 5*time.Second)
	binding, err := machine.ResolveService(startup, "abstraction.facade/applications@3", facade.Requirements{Scope: facade.ScopeLocal})
	cancel()
	if err != nil {
		return err
	}
	calls := presenceCalls{
		announce: func(ctx context.Context, key string, p wire.ApplicationPresence) (wire.ApplicationChange, error) {
			return applications.NewApplicationsClient(binding.Transport().WithContext(ctx)).Announce(key, p)
		},
		withdraw: func(ctx context.Context, app, instance string) error {
			v, e := applications.NewApplicationsClient(binding.Transport().WithContext(ctx)).Withdraw(app, instance)
			if e != nil {
				return e
			}
			if v.Outcome != wire.ApplicationOutcomeApplied {
				return fmt.Errorf("native withdrawal: %s", v.Reason)
			}
			return nil
		},
	}
	return servePresence(ctx, calls, library, application, version, input, output)
}

type presenceCalls struct {
	announce func(context.Context, string, wire.ApplicationPresence) (wire.ApplicationChange, error)
	withdraw func(context.Context, string, string) error
}

func servePresence(ctx context.Context, calls presenceCalls, library, application, version string, input io.ReadCloser, output io.WriteCloser) (err error) {
	initial, cancel := context.WithTimeout(ctx, 5*time.Second)
	key, err := applications.NewRequestKey()
	if err != nil {
		cancel()
		return err
	}
	change, err := calls.announce(initial, key, wire.ApplicationPresence{Application: application, LeaseMs: 30000, Interfaces: []wire.ApplicationInterface{}, Contexts: []wire.ApplicationContext{}})
	cancel()
	if err != nil {
		return err
	}
	if change.Outcome != wire.ApplicationOutcomeApplied || change.Instance == "" {
		return fmt.Errorf("native announcement: %s %s", change.Outcome, change.Reason)
	}
	defer func() {
		withdraw, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		err = errors.Join(err, calls.withdraw(withdraw, application, change.Instance))
	}()
	life, retire := context.WithCancel(ctx)
	defer retire()
	done := make(chan struct{})
	var group sync.WaitGroup
	group.Add(1)
	go func() {
		defer group.Done()
		ticker := time.NewTicker(10 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-done:
				return
			case <-life.Done():
				return
			case <-ticker.C:
				renewal, cancel := context.WithTimeout(life, 5*time.Second)
				e := renewPresence(renewal, calls, application, change.Instance)
				cancel()
				if e != nil {
					retire()
					return
				}
			}
		}
	}()
	err = ServeEmpty(life, library, change.Instance, application, version, input, output)
	close(done)
	retire()
	group.Wait()
	return err
}

func renewPresence(ctx context.Context, calls presenceCalls, application, instance string) error {
	key, err := applications.NewRequestKey()
	if err != nil {
		return err
	}
	current, err := calls.announce(ctx, key, wire.ApplicationPresence{Application: application, Instance: instance, LeaseMs: 30000, Interfaces: []wire.ApplicationInterface{}, Contexts: []wire.ApplicationContext{}})
	if err != nil {
		return err
	}
	if current.Outcome != wire.ApplicationOutcomeApplied || current.Instance != instance {
		return errors.New("native lease no longer current")
	}
	return nil
}
