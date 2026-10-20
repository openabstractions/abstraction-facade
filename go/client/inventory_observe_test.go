package client

import (
	"context"
	"testing"

	api "github.com/openabstractions/abstraction-job/go/abstraction/job/acceptance"
)

type observingInventory struct {
	api.JobInventory
	err error
}

func (h observingInventory) ObserveInventory(string, int64) (api.InventoryObservation, error) {
	if h.err != nil {
		return api.InventoryObservation{}, h.err
	}
	return api.InventoryObservation{Outcome: api.InventoryObservationOutcomeChanged, Next: "cursor:1"}, nil
}

type observingOperator struct {
	api.JobOperator
	err error
}

func (h observingOperator) ObserveAccountInventory(string, int64) (api.InventoryObservation, error) {
	if h.err != nil {
		return api.InventoryObservation{}, h.err
	}
	return api.InventoryObservation{Outcome: api.InventoryObservationOutcomeChanged, Next: "cursor:1"}, nil
}

// JOB-N4: an earlier provider's unknown_method from either inventory
// observation reads as code unsupported, as in the Python, Rust and C++
// facades; other service errors and good answers pass through the generated
// dispatchers unchanged.
func TestInventoryObservationsReadOldProviderAsUnsupported(t *testing.T) {
	observe := map[string]func(error) (api.InventoryObservation, error){
		"ObserveInventory": func(answer error) (api.InventoryObservation, error) {
			c, err := NewJobInventory("endpoint", JobsOptions{})
			if err != nil {
				t.Fatal(err)
			}
			c.binding.transport = &api.JobInventoryDispatcher{Handler: observingInventory{err: answer}}
			return c.ObserveInventory(context.Background(), "", 0)
		},
		"ObserveAccountInventory": func(answer error) (api.InventoryObservation, error) {
			inventory, err := NewJobInventory("endpoint", JobsOptions{})
			if err != nil {
				t.Fatal(err)
			}
			inventory.binding.transport = &api.JobOperatorDispatcher{Handler: observingOperator{err: answer}}
			return (&JobOperatorClient{inventory: inventory}).ObserveAccountInventory(context.Background(), "", 0)
		},
	}
	for name, call := range observe {
		t.Run(name, func(t *testing.T) {
			if o, err := call(api.DispatchError("unknown_method")); serviceCode(err) != "unsupported" || o != (api.InventoryObservation{}) {
				t.Fatal(o, err)
			}
			if _, err := call(api.DispatchError("forbidden")); serviceCode(err) != "forbidden" {
				t.Fatal(err)
			}
			if o, err := call(nil); err != nil || o.Outcome != api.InventoryObservationOutcomeChanged || o.Next != "cursor:1" {
				t.Fatal(o, err)
			}
		})
	}
}
