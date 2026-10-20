package client

import (
	"context"

	"github.com/openabstractions/abstraction-facade/go-core/bootstrap"
)

// DiscoverWith is Discover with the installation selection and activation
// seams set, for the external tests of handlers that resolve through a
// Machine, such as the logging package's adopted handler.
func DiscoverWith(selectInstalled func(context.Context) (bootstrap.Selection, error), activate func(context.Context, bootstrap.Selection) error) *Machine {
	machine := Discover()
	machine.selectInstalled, machine.activate = selectInstalled, activate
	return machine
}
