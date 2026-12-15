package client

import (
	"context"
	"errors"
	legacywire "github.com/openabstractions/abstraction-facade/go/abstraction/facade"
	applications "github.com/openabstractions/abstraction-facade/go/abstraction/facade/applications"
	registrationwire "github.com/openabstractions/abstraction-facade/go/abstraction/facade/registration"
	router "github.com/openabstractions/abstraction-router/go/abstraction/router"
	"go/ast"
	goparser "go/parser"
	gotoken "go/token"
	"reflect"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/openabstractions/abstraction-facade/go-core/resolverhost"
	identity "github.com/openabstractions/abstraction-identity"
)

func TestRegistrationAliasesPreserveDistinctNominalIdentities(t *testing.T) {
	identities := [][2]reflect.Type{
		{reflect.TypeFor[Placement](), reflect.TypeFor[router.Placement]()},
		{reflect.TypeFor[ServiceState](), reflect.TypeFor[legacywire.ServiceState]()},
		{reflect.TypeFor[RegistrationPlacement](), reflect.TypeFor[registrationwire.Placement]()},
		{reflect.TypeFor[RegistrationSource](), reflect.TypeFor[registrationwire.Source]()},
		{reflect.TypeFor[RegistrationServiceState](), reflect.TypeFor[registrationwire.ServiceState]()},
		{reflect.TypeFor[RegistrationActivation](), reflect.TypeFor[registrationwire.Activation]()},
		{reflect.TypeFor[ActivateRequest](), reflect.TypeFor[applications.ActivateRequest]()},
		{reflect.TypeFor[Raw](), reflect.TypeFor[applications.Raw]()},
	}
	for _, pair := range identities {
		if pair[0] != pair[1] {
			t.Errorf("alias %v lost canonical identity %v", pair[0], pair[1])
		}
	}
	if reflect.TypeFor[Placement]() == reflect.TypeFor[RegistrationPlacement]() ||
		reflect.TypeFor[ServiceState]() == reflect.TypeFor[RegistrationServiceState]() {
		t.Fatal("distinct contract namespaces collapsed")
	}
	if !reflect.DeepEqual(RegistrationPlacementValues(), registrationwire.PlacementValues()) ||
		!reflect.DeepEqual(RegistrationSourceValues(), registrationwire.SourceValues()) ||
		!reflect.DeepEqual(RegistrationActivationValues(), registrationwire.ActivationValues()) {
		t.Fatal("registration enum values lost canonical order or members")
	}
}

// generatedContracts reads the contract constants of the generated resolve.go.
func generatedContracts(t *testing.T) map[string]string {
	t.Helper()
	file, err := goparser.ParseFile(gotoken.NewFileSet(), "resolve.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	contracts := map[string]string{}
	for _, decl := range file.Decls {
		gen, ok := decl.(*ast.GenDecl)
		if !ok || gen.Tok != gotoken.CONST {
			continue
		}
		for _, spec := range gen.Specs {
			value := spec.(*ast.ValueSpec)
			text, err := strconv.Unquote(value.Values[0].(*ast.BasicLit).Value)
			if err != nil {
				t.Fatal(err)
			}
			contracts[value.Names[0].Name] = text
		}
	}
	return contracts
}

// Each typed resolver must request the identity applications can use in
// diagnostics: Resolve<Words> requests <Words>Contract (rulings 2026-11-24
// generated-only-2, 1), and no resolver lacks its constant.
func TestAccessorRequestsExportedServiceIdentity(t *testing.T) {
	if runtime.GOOS == "darwin" {
		t.Skip("Darwin sockets cannot prove the caller's Program to this resolver fixture")
	}
	contracts := generatedContracts(t)
	type service struct{ accessor, contract string }
	var services []service
	machineType := reflect.TypeOf((*Machine)(nil))
	for i := 0; i < machineType.NumMethod(); i++ {
		name := machineType.Method(i).Name
		// Both generic resolvers receive the caller's contract identity.
		if !strings.HasPrefix(name, "Resolve") || name == "ResolveService" || name == "ResolveServiceOnMachine" {
			continue
		}
		contract, ok := contracts[strings.TrimPrefix(name, "Resolve")+"Contract"]
		if !ok {
			t.Errorf("%s has no exported service identity", name)
			continue
		}
		services = append(services, service{name, contract})
	}
	if len(services) != len(contracts) {
		t.Fatalf("%d resolvers for %d contract identities", len(services), len(contracts))
	}
	endpoint := unusedEndpoint(t, "identity-resolver")
	catalog, err := resolverhost.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	host, err := resolverhost.Listen(endpoint, catalog, func(*identity.Peer, ServiceReference) bool { return true })
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	done := make(chan error, 1)
	go func() { done <- host.Serve(ctx) }()
	defer func() { cancel(); host.Close(); <-done }()
	machine := NewUnverified(endpoint)
	for _, service := range services {
		t.Run(service.accessor, func(t *testing.T) {
			capability, _, ok := strings.Cut(service.contract, "/")
			if !ok || capability == "" {
				t.Fatalf("invalid exported contract %q", service.contract)
			}
			method := reflect.ValueOf(machine).MethodByName(service.accessor)
			if !method.IsValid() {
				t.Fatalf("missing accessor %s", service.accessor)
			}
			args := []reflect.Value{reflect.ValueOf(ctx)}
			switch method.Type().NumIn() {
			case 1:
				// Context-only accessors supply their own requirements.
			case 2:
				args = append(args, reflect.ValueOf(Requirements{}))
			default:
				t.Fatalf("%s has unexpected signature %s", service.accessor, method.Type())
			}
			results := method.Call(args)
			if len(results) != 2 || results[1].IsNil() {
				t.Fatalf("%s did not report absent service", service.accessor)
			}
			var refusal *ResolutionError
			if !errors.As(results[1].Interface().(error), &refusal) {
				t.Fatalf("%s returned %v", service.accessor, results[1].Interface())
			}
			if refusal.Capability != capability || refusal.Contract != service.contract {
				t.Fatalf("%s requested %s %s, export is %s %s", service.accessor, refusal.Capability, refusal.Contract, capability, service.contract)
			}
		})
	}
}
