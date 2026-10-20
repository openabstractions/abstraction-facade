package client

import (
	"context"
	"errors"
	downloadrequest "github.com/openabstractions/abstraction-download/go/abstraction/download/request"
	legacywire "github.com/openabstractions/abstraction-facade/go/abstraction/facade"
	applications "github.com/openabstractions/abstraction-facade/go/abstraction/facade/applications"
	appmodel "github.com/openabstractions/abstraction-facade/go/abstraction/facade/appmodel"
	machines "github.com/openabstractions/abstraction-facade/go/abstraction/facade/machines"
	registrationwire "github.com/openabstractions/abstraction-facade/go/abstraction/facade/registration"
	router "github.com/openabstractions/abstraction-router/go/abstraction/router"
	storagewire "github.com/openabstractions/abstraction-storage/go/abstraction/storage/content"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/openabstractions/abstraction-facade/go/resolution"
	identity "github.com/openabstractions/abstraction-identity"
)

func TestRegistrationAliasesPreserveDistinctNominalIdentities(t *testing.T) {
	identities := [][2]reflect.Type{
		{reflect.TypeFor[Placement](), reflect.TypeFor[router.Placement]()},
		{reflect.TypeFor[Source](), reflect.TypeFor[downloadrequest.Source]()},
		{reflect.TypeFor[ServiceState](), reflect.TypeFor[legacywire.ServiceState]()},
		{reflect.TypeFor[Activation](), reflect.TypeFor[legacywire.Activation]()},
		{reflect.TypeFor[RegistrationPlacement](), reflect.TypeFor[registrationwire.Placement]()},
		{reflect.TypeFor[RegistrationSource](), reflect.TypeFor[registrationwire.Source]()},
		{reflect.TypeFor[RegistrationServiceState](), reflect.TypeFor[registrationwire.ServiceState]()},
		{reflect.TypeFor[RegistrationActivation](), reflect.TypeFor[registrationwire.Activation]()},
	}
	for _, pair := range identities {
		if pair[0] != pair[1] {
			t.Errorf("alias %v lost canonical identity %v", pair[0], pair[1])
		}
	}
	if reflect.TypeFor[Placement]() == reflect.TypeFor[RegistrationPlacement]() ||
		reflect.TypeFor[Source]() == reflect.TypeFor[RegistrationSource]() ||
		reflect.TypeFor[ServiceState]() == reflect.TypeFor[RegistrationServiceState]() ||
		reflect.TypeFor[Activation]() == reflect.TypeFor[RegistrationActivation]() {
		t.Fatal("distinct contract namespaces collapsed")
	}
	if !reflect.DeepEqual(RegistrationPlacementValues(), registrationwire.PlacementValues()) ||
		!reflect.DeepEqual(RegistrationSourceValues(), registrationwire.SourceValues()) ||
		!reflect.DeepEqual(RegistrationActivationValues(), registrationwire.ActivationValues()) {
		t.Fatal("registration enum values lost canonical order or members")
	}
}

// Each typed accessor must request the identity applications can use in
// diagnostics without copying a contract string from its implementation.
func TestAccessorRequestsExportedServiceIdentity(t *testing.T) {
	if runtime.GOOS == "darwin" {
		t.Skip("Darwin sockets cannot prove the caller's Program to this resolver fixture")
	}
	services := []struct{ accessor, contract string }{
		{"ResolveApplications", ApplicationsContract},
		{"ResolveAsks", AsksContract},
		{"ResolveAsksChoices", AsksChoicesContract},
		{"ResolveAsksNotifications", AsksNotificationContract},
		{"ResolveAsksNotificationOperator", AsksNotificationOperatorContract},
		{"ResolveAsksOperator", AsksOperatorContract},
		{"ResolveAsksPermission", AsksPermissionContract},
		{"ResolveAsksPermissionOperator", AsksPermissionOperatorContract},
		{"ResolveAsksResponder", AsksResponderContract},
		{"ResolveConfig", ConfigContract},
		{"ResolveConfigEditor", ConfigEditorContract},
		{"ResolveConfigObserver", ConfigObserverContract},
		{"ResolveCredentials", CredentialsContract},
		{"ResolveCredentialsApplier", CredentialsApplierContract},
		{"ResolveCredentialReader", CredentialsReaderContract},
		{"ResolveScopedCredentials", CredentialsScopedHolderContract},
		{"ResolveScopedCredentialsApplier", CredentialsScopedApplierContract},
		{"ResolveEmbeddings", EmbeddingsContract},
		{"ResolveInference", InferenceContract},
		{"ResolveInferenceChatV2", InferenceChatV2Contract},
		{"ResolveInferenceChatV3", InferenceChatV3Contract},
		{"ResolveInferenceOperator", InferenceOperatorContract},
		{"ResolveInferenceSelectionOperatorV2", InferenceSelectionOperatorV2Contract},
		{"ResolveInferenceImageV2", InferenceImageV2Contract},
		{"ResolveJobInventory", JobInventoryContract},
		{"ResolveJobOperations", JobOperationsContract},
		{"ResolveJobOperator", JobOperatorContract},
		{"ResolveJobs", JobsContract},
		{"ResolveLending", LendingContract},
		{"ResolveLog", LogContract},
		{"ResolveLogObserver", LogObserverContract},
		{"ResolveLogReader", LogReaderContract},
		{"ResolveLogApplicationReader", LogApplicationReaderContract},
		{"ResolveLogApplicationObserver", LogApplicationObserverContract},
		{"ResolveLogSourceReader", LogSourceReaderContract},
		{"ResolveModel", ModelContract},
		{"ResolveModelCatalog", ModelCatalogContract},
		{"ResolveRegistry", RegistryContract},
		{"ResolveRegistryV2", RegistryV2Contract},
		{"ResolveRegistryV3", RegistryV3Contract},
		{"ResolveMachineControl", MachineControlContract},
		{"ResolveResourceLeases", ResourceLeasesContract},
		{"ResolveResourceTable", ResourceTableContract},
		{"ResolveRights", RightsContract},
		{"ResolveRightsOperator", RightsOperatorContract},
		{"ResolveRightsSelector", RightsSelectorContract},
		{"ResolveRightsSelectorOperator", RightsSelectorOperatorContract},
		{"ResolveRouter", RouterContract},
		{"ResolveStorage", StorageContract},
		{"ResolveStorageChanges", StorageChangesContract},
		{"ResolveStorageInventory", StorageInventoryContract},
		{"ResolveStorageRemovalInventory", (&storagewire.InventorySourceDispatcher{}).ServiceContract()},
		{"ResolveStorageRemover", (&storagewire.ContentRemoverDispatcher{}).ServiceContract()},
		{"ResolveStorageWriter", StorageWriterContract},
	}
	covered := make(map[string]bool, len(services))
	for _, service := range services {
		if covered[service.accessor] {
			t.Fatalf("duplicate accessor %s", service.accessor)
		}
		covered[service.accessor] = true
	}
	machineType := reflect.TypeOf((*Machine)(nil))
	for i := 0; i < machineType.NumMethod(); i++ {
		name := machineType.Method(i).Name
		// Both generic resolvers receive the caller's contract identity. The
		// typed accessors below each own one exported service identity.
		if strings.HasPrefix(name, "Resolve") && name != "ResolveService" && name != "ResolveServiceOnMachine" && !covered[name] {
			t.Errorf("%s has no exported service identity case", name)
		}
	}
	endpoint := unusedEndpoint(t, "identity-resolver")
	catalog, err := resolution.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	host, err := resolution.Listen(endpoint, catalog, func(*identity.Peer, ServiceReference) bool { return true })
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

func TestReachableContractAliasesPreserveCanonicalIdentity(t *testing.T) {
	if reflect.TypeFor[CommandClass]() != reflect.TypeFor[appmodel.CommandClass]() {
		t.Fatal("CommandClass identity")
	}
	if reflect.TypeFor[CommandDeclaration]() != reflect.TypeFor[appmodel.CommandDeclaration]() {
		t.Fatal("CommandDeclaration identity")
	}
	if reflect.TypeFor[DeclaredCommand]() != reflect.TypeFor[appmodel.DeclaredCommand]() {
		t.Fatal("DeclaredCommand identity")
	}
	if reflect.TypeFor[Artifact]() != reflect.TypeFor[downloadrequest.Artifact]() {
		t.Fatal("Artifact identity")
	}
	if reflect.TypeFor[Constraints]() != reflect.TypeFor[downloadrequest.Constraints]() {
		t.Fatal("Constraints identity")
	}
	if reflect.TypeFor[Network]() != reflect.TypeFor[downloadrequest.Network]() {
		t.Fatal("Network identity")
	}
	if reflect.TypeFor[Request]() != reflect.TypeFor[downloadrequest.Request]() {
		t.Fatal("Request identity")
	}
	if reflect.TypeFor[Source]() != reflect.TypeFor[downloadrequest.Source]() {
		t.Fatal("Source identity")
	}
	if reflect.TypeFor[Placement]() != reflect.TypeFor[router.Placement]() {
		t.Fatal("Placement identity")
	}
	if reflect.TypeFor[ActivateRequest]() != reflect.TypeFor[applications.ActivateRequest]() {
		t.Fatal("ActivateRequest identity")
	}
	if reflect.TypeFor[ActivationVerb]() != reflect.TypeFor[registrationwire.ActivationVerb]() {
		t.Fatal("ActivationVerb identity")
	}
	if reflect.TypeFor[HostActivationOutcome]() != reflect.TypeFor[applications.HostActivationOutcome]() {
		t.Fatal("HostActivationOutcome identity")
	}
	if reflect.TypeFor[HostActivationResult]() != reflect.TypeFor[applications.HostActivationResult]() {
		t.Fatal("HostActivationResult identity")
	}
	if reflect.TypeFor[HostRecipe]() != reflect.TypeFor[registrationwire.HostRecipe]() {
		t.Fatal("HostRecipe identity")
	}
	if reflect.TypeFor[Manifest]() != reflect.TypeFor[registrationwire.Manifest]() {
		t.Fatal("Manifest identity")
	}
	if reflect.TypeFor[ModelNeed]() != reflect.TypeFor[registrationwire.ModelNeed]() {
		t.Fatal("ModelNeed identity")
	}
	if reflect.TypeFor[Needs]() != reflect.TypeFor[registrationwire.Needs]() {
		t.Fatal("Needs identity")
	}
	if reflect.TypeFor[NetworkRequirement]() != reflect.TypeFor[registrationwire.NetworkRequirement]() {
		t.Fatal("NetworkRequirement identity")
	}
	if reflect.TypeFor[Raw]() != reflect.TypeFor[applications.Raw]() {
		t.Fatal("Raw identity")
	}
	if reflect.TypeFor[RequestedPermission]() != reflect.TypeFor[registrationwire.RequestedPermission]() {
		t.Fatal("RequestedPermission identity")
	}
	if reflect.TypeFor[MachineAgreement]() != reflect.TypeFor[machines.MachineAgreement]() {
		t.Fatal("MachineAgreement identity")
	}
	if reflect.TypeFor[MachineCancelOutcome]() != reflect.TypeFor[machines.MachineCancelOutcome]() {
		t.Fatal("MachineCancelOutcome identity")
	}
	if reflect.TypeFor[MachineCancellation]() != reflect.TypeFor[machines.MachineCancellation]() {
		t.Fatal("MachineCancellation identity")
	}
	if reflect.TypeFor[MachineDirection]() != reflect.TypeFor[machines.MachineDirection]() {
		t.Fatal("MachineDirection identity")
	}
	if reflect.TypeFor[MachineListOutcome]() != reflect.TypeFor[machines.MachineListOutcome]() {
		t.Fatal("MachineListOutcome identity")
	}
	if reflect.TypeFor[MachineObservation]() != reflect.TypeFor[machines.MachineObservation]() {
		t.Fatal("MachineObservation identity")
	}
	if reflect.TypeFor[MachineObserveOutcome]() != reflect.TypeFor[machines.MachineObserveOutcome]() {
		t.Fatal("MachineObserveOutcome identity")
	}
	if reflect.TypeFor[MachineOperation]() != reflect.TypeFor[machines.MachineOperation]() {
		t.Fatal("MachineOperation identity")
	}
	if reflect.TypeFor[MachinePage]() != reflect.TypeFor[machines.MachinePage]() {
		t.Fatal("MachinePage identity")
	}
	if reflect.TypeFor[MachinePhase]() != reflect.TypeFor[machines.MachinePhase]() {
		t.Fatal("MachinePhase identity")
	}
	if reflect.TypeFor[MachinePreparation]() != reflect.TypeFor[machines.MachinePreparation]() {
		t.Fatal("MachinePreparation identity")
	}
	if reflect.TypeFor[MachineRecord]() != reflect.TypeFor[machines.MachineRecord]() {
		t.Fatal("MachineRecord identity")
	}
	if reflect.TypeFor[MachineRemoval]() != reflect.TypeFor[machines.MachineRemoval]() {
		t.Fatal("MachineRemoval identity")
	}
	if reflect.TypeFor[MachineRemoveOutcome]() != reflect.TypeFor[machines.MachineRemoveOutcome]() {
		t.Fatal("MachineRemoveOutcome identity")
	}
	if reflect.TypeFor[MachineRequestIdentity]() != reflect.TypeFor[machines.MachineRequestIdentity]() {
		t.Fatal("MachineRequestIdentity identity")
	}
	if reflect.TypeFor[MachineScopeKind]() != reflect.TypeFor[machines.MachineScopeKind]() {
		t.Fatal("MachineScopeKind identity")
	}
	if reflect.TypeFor[MachineStart]() != reflect.TypeFor[machines.MachineStart]() {
		t.Fatal("MachineStart identity")
	}
	if reflect.TypeFor[MachineStartOutcome]() != reflect.TypeFor[machines.MachineStartOutcome]() {
		t.Fatal("MachineStartOutcome identity")
	}
}

func TestReachableVocabularyAliasesKeepCanonicalMembers(t *testing.T) {
	if !reflect.DeepEqual(CommandClassValues(), appmodel.CommandClassValues()) {
		t.Fatal("CommandClass values")
	}
	if CommandClassRead != appmodel.CommandClassRead {
		t.Fatal("CommandClassRead binding")
	}
	if CommandClassReveal != appmodel.CommandClassReveal {
		t.Fatal("CommandClassReveal binding")
	}
	if CommandClassPropose != appmodel.CommandClassPropose {
		t.Fatal("CommandClassPropose binding")
	}
	if CommandClassEdit != appmodel.CommandClassEdit {
		t.Fatal("CommandClassEdit binding")
	}
	if CommandClassCommit != appmodel.CommandClassCommit {
		t.Fatal("CommandClassCommit binding")
	}
	if CommandClassDestroy != appmodel.CommandClassDestroy {
		t.Fatal("CommandClassDestroy binding")
	}
	if CommandClassSpend != appmodel.CommandClassSpend {
		t.Fatal("CommandClassSpend binding")
	}
	if CommandClassSend != appmodel.CommandClassSend {
		t.Fatal("CommandClassSend binding")
	}
	if !reflect.DeepEqual(NetworkValues(), downloadrequest.NetworkValues()) {
		t.Fatal("Network values")
	}
	if NetworkAny != downloadrequest.NetworkAny {
		t.Fatal("NetworkAny binding")
	}
	if NetworkUnmetered != downloadrequest.NetworkUnmetered {
		t.Fatal("NetworkUnmetered binding")
	}
	if !reflect.DeepEqual(PlacementValues(), router.PlacementValues()) {
		t.Fatal("Placement values")
	}
	if PlacementLocal != router.PlacementLocal {
		t.Fatal("PlacementLocal binding")
	}
	if PlacementHosted != router.PlacementHosted {
		t.Fatal("PlacementHosted binding")
	}
	if PlacementAny != router.PlacementAny {
		t.Fatal("PlacementAny binding")
	}
	if !reflect.DeepEqual(HostActivationOutcomeValues(), applications.HostActivationOutcomeValues()) {
		t.Fatal("HostActivationOutcome values")
	}
	if HostActivationOutcomeApplied != applications.HostActivationOutcomeApplied {
		t.Fatal("HostActivationOutcomeApplied binding")
	}
	if HostActivationOutcomeRefused != applications.HostActivationOutcomeRefused {
		t.Fatal("HostActivationOutcomeRefused binding")
	}
	if HostActivationOutcomeUnavailable != applications.HostActivationOutcomeUnavailable {
		t.Fatal("HostActivationOutcomeUnavailable binding")
	}
	if !reflect.DeepEqual(MachineCancelOutcomeValues(), machines.MachineCancelOutcomeValues()) {
		t.Fatal("MachineCancelOutcome values")
	}
	if MachineCancelOutcomeUpdated != machines.MachineCancelOutcomeUpdated {
		t.Fatal("MachineCancelOutcomeUpdated binding")
	}
	if MachineCancelOutcomeUnknown != machines.MachineCancelOutcomeUnknown {
		t.Fatal("MachineCancelOutcomeUnknown binding")
	}
	if MachineCancelOutcomeForbidden != machines.MachineCancelOutcomeForbidden {
		t.Fatal("MachineCancelOutcomeForbidden binding")
	}
	if MachineCancelOutcomeUnavailable != machines.MachineCancelOutcomeUnavailable {
		t.Fatal("MachineCancelOutcomeUnavailable binding")
	}
	if MachineCancelOutcomeInvalid != machines.MachineCancelOutcomeInvalid {
		t.Fatal("MachineCancelOutcomeInvalid binding")
	}
	if !reflect.DeepEqual(MachineListOutcomeValues(), machines.MachineListOutcomeValues()) {
		t.Fatal("MachineListOutcome values")
	}
	if MachineListOutcomePage != machines.MachineListOutcomePage {
		t.Fatal("MachineListOutcomePage binding")
	}
	if MachineListOutcomeGap != machines.MachineListOutcomeGap {
		t.Fatal("MachineListOutcomeGap binding")
	}
	if MachineListOutcomeForbidden != machines.MachineListOutcomeForbidden {
		t.Fatal("MachineListOutcomeForbidden binding")
	}
	if MachineListOutcomeUnavailable != machines.MachineListOutcomeUnavailable {
		t.Fatal("MachineListOutcomeUnavailable binding")
	}
	if MachineListOutcomeInvalid != machines.MachineListOutcomeInvalid {
		t.Fatal("MachineListOutcomeInvalid binding")
	}
	if !reflect.DeepEqual(MachineObserveOutcomeValues(), machines.MachineObserveOutcomeValues()) {
		t.Fatal("MachineObserveOutcome values")
	}
	if MachineObserveOutcomeChanged != machines.MachineObserveOutcomeChanged {
		t.Fatal("MachineObserveOutcomeChanged binding")
	}
	if MachineObserveOutcomeUnchanged != machines.MachineObserveOutcomeUnchanged {
		t.Fatal("MachineObserveOutcomeUnchanged binding")
	}
	if MachineObserveOutcomeGap != machines.MachineObserveOutcomeGap {
		t.Fatal("MachineObserveOutcomeGap binding")
	}
	if MachineObserveOutcomeUnknown != machines.MachineObserveOutcomeUnknown {
		t.Fatal("MachineObserveOutcomeUnknown binding")
	}
	if MachineObserveOutcomeForbidden != machines.MachineObserveOutcomeForbidden {
		t.Fatal("MachineObserveOutcomeForbidden binding")
	}
	if MachineObserveOutcomeUnavailable != machines.MachineObserveOutcomeUnavailable {
		t.Fatal("MachineObserveOutcomeUnavailable binding")
	}
	if MachineObserveOutcomeInvalid != machines.MachineObserveOutcomeInvalid {
		t.Fatal("MachineObserveOutcomeInvalid binding")
	}
	if MachineObserveOutcomeExhausted != machines.MachineObserveOutcomeExhausted {
		t.Fatal("MachineObserveOutcomeExhausted binding")
	}
	if MachineObserveOutcomeFailed != machines.MachineObserveOutcomeFailed {
		t.Fatal("MachineObserveOutcomeFailed binding")
	}
	if !reflect.DeepEqual(MachinePhaseValues(), machines.MachinePhaseValues()) {
		t.Fatal("MachinePhase values")
	}
	if MachinePhaseOffering != machines.MachinePhaseOffering {
		t.Fatal("MachinePhaseOffering binding")
	}
	if MachinePhaseConnecting != machines.MachinePhaseConnecting {
		t.Fatal("MachinePhaseConnecting binding")
	}
	if MachinePhaseChecking != machines.MachinePhaseChecking {
		t.Fatal("MachinePhaseChecking binding")
	}
	if MachinePhaseAwaitingPerson != machines.MachinePhaseAwaitingPerson {
		t.Fatal("MachinePhaseAwaitingPerson binding")
	}
	if MachinePhaseConsentSent != machines.MachinePhaseConsentSent {
		t.Fatal("MachinePhaseConsentSent binding")
	}
	if MachinePhaseReconciling != machines.MachinePhaseReconciling {
		t.Fatal("MachinePhaseReconciling binding")
	}
	if MachinePhasePaired != machines.MachinePhasePaired {
		t.Fatal("MachinePhasePaired binding")
	}
	if MachinePhaseRefused != machines.MachinePhaseRefused {
		t.Fatal("MachinePhaseRefused binding")
	}
	if MachinePhaseCancelled != machines.MachinePhaseCancelled {
		t.Fatal("MachinePhaseCancelled binding")
	}
	if MachinePhaseExpired != machines.MachinePhaseExpired {
		t.Fatal("MachinePhaseExpired binding")
	}
	if MachinePhaseUncertain != machines.MachinePhaseUncertain {
		t.Fatal("MachinePhaseUncertain binding")
	}
	if !reflect.DeepEqual(MachineRemoveOutcomeValues(), machines.MachineRemoveOutcomeValues()) {
		t.Fatal("MachineRemoveOutcome values")
	}
	if MachineRemoveOutcomeRemoved != machines.MachineRemoveOutcomeRemoved {
		t.Fatal("MachineRemoveOutcomeRemoved binding")
	}
	if MachineRemoveOutcomeCleanupPending != machines.MachineRemoveOutcomeCleanupPending {
		t.Fatal("MachineRemoveOutcomeCleanupPending binding")
	}
	if MachineRemoveOutcomeConflict != machines.MachineRemoveOutcomeConflict {
		t.Fatal("MachineRemoveOutcomeConflict binding")
	}
	if MachineRemoveOutcomeNotFound != machines.MachineRemoveOutcomeNotFound {
		t.Fatal("MachineRemoveOutcomeNotFound binding")
	}
	if MachineRemoveOutcomeForbidden != machines.MachineRemoveOutcomeForbidden {
		t.Fatal("MachineRemoveOutcomeForbidden binding")
	}
	if MachineRemoveOutcomeUnavailable != machines.MachineRemoveOutcomeUnavailable {
		t.Fatal("MachineRemoveOutcomeUnavailable binding")
	}
	if MachineRemoveOutcomeInvalid != machines.MachineRemoveOutcomeInvalid {
		t.Fatal("MachineRemoveOutcomeInvalid binding")
	}
	if !reflect.DeepEqual(MachineScopeKindValues(), machines.MachineScopeKindValues()) {
		t.Fatal("MachineScopeKind values")
	}
	if MachineScopeKindNone != machines.MachineScopeKindNone {
		t.Fatal("MachineScopeKindNone binding")
	}
	if MachineScopeKindOneHostInference != machines.MachineScopeKindOneHostInference {
		t.Fatal("MachineScopeKindOneHostInference binding")
	}
	if !reflect.DeepEqual(MachineStartOutcomeValues(), machines.MachineStartOutcomeValues()) {
		t.Fatal("MachineStartOutcome values")
	}
	if MachineStartOutcomeStarted != machines.MachineStartOutcomeStarted {
		t.Fatal("MachineStartOutcomeStarted binding")
	}
	if MachineStartOutcomeExisting != machines.MachineStartOutcomeExisting {
		t.Fatal("MachineStartOutcomeExisting binding")
	}
	if MachineStartOutcomeForbidden != machines.MachineStartOutcomeForbidden {
		t.Fatal("MachineStartOutcomeForbidden binding")
	}
	if MachineStartOutcomeUnavailable != machines.MachineStartOutcomeUnavailable {
		t.Fatal("MachineStartOutcomeUnavailable binding")
	}
	if MachineStartOutcomeInvalid != machines.MachineStartOutcomeInvalid {
		t.Fatal("MachineStartOutcomeInvalid binding")
	}
	if MachineStartOutcomeConflict != machines.MachineStartOutcomeConflict {
		t.Fatal("MachineStartOutcomeConflict binding")
	}
	if MachineStartOutcomeExhausted != machines.MachineStartOutcomeExhausted {
		t.Fatal("MachineStartOutcomeExhausted binding")
	}
	if MachineStartOutcomeExpired != machines.MachineStartOutcomeExpired {
		t.Fatal("MachineStartOutcomeExpired binding")
	}
}
