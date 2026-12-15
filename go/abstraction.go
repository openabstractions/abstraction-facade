// Package abstraction supplies the service-first application entry point.
// Discover creates a resolver binding; Resolve* methods report availability and
// typed refusal for each capability. Discovery opens no local store and starts
// no provider.
package abstraction

import (
	"context"
	"time"

	wire "github.com/openabstractions/abstraction-facade/go/abstraction/facade"
	"github.com/openabstractions/abstraction-facade/go/client"
)

type Machine = client.Machine
type Requirements = client.Requirements

// Binding is one resolved service: its transport and the provider's reference.
type Binding = client.Binding

// HoldPresence keeps an announced application instance present over a local
// applications@3 binding; see client.HoldPresence.
func HoldPresence(ctx context.Context, binding Binding, presence wire.ApplicationPresence) (time.Time, wire.ApplicationChange, error) {
	return client.HoldPresence(ctx, binding, presence)
}

// Scope selects where a capability may execute.
type Scope = wire.Scope

const (
	ScopeAny    = wire.ScopeAny
	ScopeLocal  = wire.ScopeLocal
	ScopeRemote = wire.ScopeRemote
)

// ScopeValues lists the choices declared by the facade schema.
func ScopeValues() []Scope { return wire.ScopeValues() }

type ResolutionError = client.ResolutionError
type ResolutionErrorStatus = client.ResolutionErrorStatus

const (
	RuntimeUnavailable   = client.RuntimeUnavailable
	InvalidResolution    = client.InvalidResolution
	UnsupportedTransport = client.UnsupportedTransport
)

type JobsClient = client.JobsClient
type JobsOptions = client.JobsOptions

// Contract identities requested by the typed Machine accessors.
const (
	ApplicationsV2Contract      = client.ApplicationsV2Contract
	AsksApplicationContract     = client.AsksApplicationContract
	AsksApplicationV2Contract   = client.AsksApplicationV2Contract
	AsksOperatorContract        = client.AsksOperatorContract
	ConfigReaderContract        = client.ConfigReaderContract
	ConfigEditorContract        = client.ConfigEditorContract
	ConfigObserverContract      = client.ConfigObserverContract
	CredentialsHolderContract   = client.CredentialsHolderContract
	CredentialsApplierContract  = client.CredentialsApplierContract
	InferenceEmbedContract      = client.InferenceEmbedContract
	InferenceChatContract       = client.InferenceChatContract
	InferenceOperatorContract   = client.InferenceOperatorContract
	JobInventoryContract        = client.JobInventoryContract
	JobOperationsContract       = client.JobOperationsContract
	JobOperatorContract         = client.JobOperatorContract
	DownloadOperatorContract    = client.DownloadOperatorContract
	JobAcceptanceContract       = client.JobAcceptanceContract
	StorageLendContract         = client.StorageLendContract
	LoggingSinkContract         = client.LoggingSinkContract
	LoggingObserverContract     = client.LoggingObserverContract
	LoggingReaderContract       = client.LoggingReaderContract
	ModelResolverContract       = client.ModelResolverContract
	ModelCatalogContract        = client.ModelCatalogContract
	RegistryContract            = client.RegistryContract
	RegistryV2Contract          = client.RegistryV2Contract
	ResourceLeasesContract      = client.ResourceLeasesContract
	ResourceTableContract       = client.ResourceTableContract
	RightsAuthorizationContract = client.RightsAuthorizationContract
	RightsOperatorContract      = client.RightsOperatorContract
	RouterContract              = client.RouterContract
	StorageContract             = client.StorageContract
	StorageChangesContract      = client.StorageChangesContract
	StorageInventoryContract    = client.StorageInventoryContract
	StorageWriterContract       = client.StorageWriterContract
)

// DefaultStatusRequests supplies the generated baseline for Machine.Observe.
// Applications may instead request only the capabilities they use.
func DefaultStatusRequests() []wire.ResolveRequest { return client.DefaultStatusRequests() }

// Discover uses the installed runtime bootstrap. It performs no eager I/O.
func Discover() *Machine { return client.Discover() }

// New binds the trusted runtime endpoint supplied by installation or a host.
func New(endpoint string) *Machine { return client.New(endpoint) }

// NewJobs restores an explicitly retained endpoint and logical owner for recovery.
func NewJobs(endpoint string, options JobsOptions) (*JobsClient, error) {
	return client.NewJobs(endpoint, options)
}
