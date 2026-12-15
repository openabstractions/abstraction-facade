// Package runtime composes existing services behind a runtime-owned catalogue.
// Providers own persistence; resolution itself neither reads configuration nor
// writes logs during bootstrap.
package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	logstore "github.com/openabstractions/abstraction-logging/go/service/store"
	"os/user"
	"path/filepath"
	"strings"
	"sync"
	"time"

	asks "github.com/openabstractions/abstraction-asks/go"
	asksservice "github.com/openabstractions/abstraction-asks/go/application"
	casapi "github.com/openabstractions/abstraction-cas/go/api"
	configservice "github.com/openabstractions/abstraction-config/go/service"
	"github.com/openabstractions/abstraction-facade/go-core/resolution"
	"github.com/openabstractions/abstraction-facade/go-core/resolverhost"
	wire "github.com/openabstractions/abstraction-facade/go/abstraction/facade"
	"github.com/openabstractions/abstraction-facade/go/bootstrap"
	identity "github.com/openabstractions/abstraction-identity"
	"github.com/openabstractions/abstraction-identity/listen"
	jobapi "github.com/openabstractions/abstraction-job/go/abstraction/job/acceptance"
	"github.com/openabstractions/abstraction-job/go/acceptanceprovider"
	logservice "github.com/openabstractions/abstraction-logging/go/service"
	model "github.com/openabstractions/abstraction-model/go"
	modelservice "github.com/openabstractions/abstraction-model/go/service"
	resourceservice "github.com/openabstractions/abstraction-resource/go/service"
	rights "github.com/openabstractions/abstraction-rights/go"
	rightsservice "github.com/openabstractions/abstraction-rights/go/authorization"
	router "github.com/openabstractions/abstraction-router/go"
	routerservice "github.com/openabstractions/abstraction-router/go/service"
	storage "github.com/openabstractions/abstraction-storage/go"
	storageapi "github.com/openabstractions/abstraction-storage/go/abstraction/storage/content"
	storageservice "github.com/openabstractions/abstraction-storage/go/service"
)

// ErrNoLogSink is the startup error of a composition with no logging Sink.
var ErrNoLogSink = errors.New("runtime logging startup: no logging sink configured; abstraction.logging contracts are not_ready")

// Options is installation/provider configuration, not an application API.
// The caller owns Sink and closes it after Serve returns. A nil Sink registers
// the logging sink, reader and observer contracts not_ready, reports
// ErrNoLogSink through OnError and StartupErrors, and still starts independent
// providers.
type Options struct {
	Endpoint, LogEndpoint, ConfigEndpoint string
	// ConfigStore selects service-owned atomic state; nil uses the native user
	// store. A custom store requires its private key and an explicit notification
	// source to offer observation. Clients never supply these dependencies.
	ConfigStore             casapi.Store
	ConfigUserKey           string
	ConfigObservationSource configservice.ObservationSource
	// ConfigWithoutMachine leaves the administrator's machine rung unread, file
	// and directory, for a runtime isolated from the installation.
	ConfigWithoutMachine bool
	// ConfigEditPolicy narrows user-rung replacement to authorized callers, for
	// example ConfigEditPolicyFromRights. Nil keeps same-account Program proof.
	ConfigEditPolicy configservice.EditPolicy
	// ConfigKeyEditPolicy narrows typed user-rung replacement per changed
	// key. Nil leaves every key to ConfigEditPolicy.
	ConfigKeyEditPolicy configservice.KeyEditPolicy
	// ConfigTyped binds typed reads to actual native registration evidence and
	// supplies provider-owned dynamic defaults/restart snapshots. Nil ReadPolicy
	// refuses every typed key; it confers no provider authority by name.
	ConfigTyped configservice.TypedOptions
	// LogHistoryPolicy narrows history reading and observation, for example
	// HistoryPolicyFromRights. Nil keeps same-account Program proof.
	LogHistoryPolicy logservice.HistoryPolicy
	// LogKeepInfoMilestone recognizes a retained milestone from a bound
	// writer. Nil applies the ordinary tier policy to every record.
	LogKeepInfoMilestone func(context.Context, *identity.Peer, string) bool
	// LogApplicationHistoryPolicy supplies the shared typed batch boundary for
	// reader@2 and observer@2. It is required with an owned retained provider.
	LogApplicationHistoryPolicy logservice.ApplicationHistoryPolicy
	// LogSourcePolicy gates each named native source independently.
	// SourcePolicyFromRights does not inherit grants for OA history.
	LogSourcePolicy logservice.SourcePolicy
	// LogProtectedSources is the protected path for a native source the
	// unelevated runtime is denied. Nil keeps the denial.
	LogProtectedSources logservice.ProtectedSourceReads
	// ModelRegistry explicitly selects model providers. Nil leaves lookup absent.
	ModelRegistry *model.Registry
	ModelEndpoint string
	// ModelCatalogue answers the model catalogue composed from the offers of
	// the installed packages, for catalog@1 Fit.
	ModelCatalogue func(context.Context) (modelservice.Catalogue, error)
	// ModelRecipes supplies the owner facts and account Storage inventory for catalog@1 FitRecipes.
	ModelRecipes modelservice.RecipeSources
	// ModelPolicy narrows lookup per registry, for example ModelPolicyFromRights.
	ModelPolicy modelservice.LookupPolicy
	// Router explicitly selects a router provider. Nil leaves routing absent.
	Router         *router.Router
	RouterEndpoint string
	// RouterPolicy narrows inventory and routing, for example
	// RouterPolicyFromRights. Without it every router operation reads
	// unavailable.
	RouterPolicy      routerservice.Policy
	RouterHostListing routerservice.HostListing
	// RouterResidents serves residents@1 beside router@1: Load and Unload
	// of the models hosts hold. Nil answers unsupported.
	RouterResidents routerservice.Residents
	// RouterGuarantees are supplied by the native composition implementing
	// those semantics. The default declares no additional guarantee.
	RouterGuarantees []string
	// ResourceTable explicitly selects the resource table provider, which says
	// who holds a scarce resource on this machine. Nil leaves the table absent.
	ResourceTable         *resourceservice.Table
	ResourceTableEndpoint string
	// ResourceLeases serves abstraction.resource/leases@1 beside the table on
	// the same endpoint: grants of a resource, asked back on demand. It
	// requires ResourceTable, and nil leaves the endpoint read-only.
	ResourceLeases *resourceservice.Book
	// ResourceEnforcer designates native callers for delegated resource leases.
	ResourceEnforcer func(context.Context, *identity.Peer, string, string) bool
	// ResourceTablePolicy gates reading other programs' rows, for example
	// ResourceTablePolicyFromRights. Without it every read of the holders
	// reads unavailable; with it a refused caller still reads its own.
	ResourceTablePolicy resourceservice.Policy
	// Storage exposes content only through the explicitly supplied digest policy.
	Storage         storage.Store
	StoragePolicy   storageservice.Policy
	StorageEndpoint string
	// StorageWritePolicy adds the writer contract on the storage endpoint. It is
	// separate from StoragePolicy and requires a Local+Writable provider and a
	// positive StorageWriteLimit in bytes.
	StorageWritePolicy storageservice.Policy
	StorageWriteLimit  int64
	// StorageStaging lets a request input profile stage and keep uploads
	// admitted on proof of their bytes; nil stages every upload in Storage.
	StorageStaging storageservice.StagingFor
	// StorageRoom frees a staging profile's objects before an upload is
	// refused for want of disk space; it needs StorageStaging.
	StorageRoom storageservice.RoomMaker
	// StorageSources serves a profile's own objects through content-reader.
	StorageSources storageservice.SourceFor
	// StoragePresent answers Missing for StorageSources' objects.
	StoragePresent storageservice.PresentFor
	// StorageCallers decides reader and writer calls per named caller in
	// place of the Policy, staging, room and present callbacks above; it
	// lets StorageServicesFor serve a caller without a local process.
	StorageCallers *storageservice.CallerHooks
	// StorageWriteRecordPath is the absolute service-owned file of writer request
	// identities, required with the writer. StorageWriteRecords selects its atomic
	// state provider; nil uses a bounded CAS file store.
	StorageWriteRecordPath string
	StorageWriteRecords    casapi.Store
	// StorageWriterGuard adds the write guard and its ledger to the writer.
	// Nil writes without a floor or budget.
	StorageWriterGuard *storageservice.WriterGuard
	// StorageChangesPolicy adds the change-observation contract on the storage
	// endpoint; it authorizes each call, and StoragePolicy filters each object.
	// StorageChangesInterval sets how often a listing provider is polled
	// (default one second); StorageChangesCapacity bounds the journal
	// (default storageservice.DefaultChangeCapacity).
	StorageChangesPolicy   storageservice.Policy
	StorageChangesInterval time.Duration
	StorageChangesCapacity int
	// StorageInventoryPolicy adds abstraction.storage/inventory@1 on the storage
	// endpoint, gated by abstraction.storage/inventory.read on
	// storageservice.InventoryResource; StoragePolicy filters every composed
	// record by the digests it carries. StorageInventorySources supplies the
	// designated sources the runtime accepted, and both are required together.
	StorageInventoryPolicy  storageservice.Policy
	StorageInventorySources storageservice.Sources
	// StorageOperatorPolicy adds abstraction.storage/operator@1 beside the
	// inventory, gated by abstraction.storage/operator.read on
	// storageservice.OperatorResource. It needs StorageInventoryPolicy.
	StorageOperatorPolicy storageservice.Policy
	// StorageReportPolicy admits an inventory@1 damage report that the
	// inventory gate or content.read refuses, on its digest and target. It
	// needs StorageInventoryPolicy.
	StorageReportPolicy storageservice.ReportPolicy
	StorageRemoval      *storageservice.RemovalOptions
	// QuestionBook is a separately owned application-profile question store.
	QuestionBook     *asks.Book
	QuestionEndpoint string
	// QuestionOperator explicitly authorizes the human-answering integration.
	// Nil keeps operator methods unavailable to application clients.
	QuestionOperator asksservice.AuthorizeOperator
	// QuestionOperatorAnswers additionally admits each operator answer;
	// nil admits every authorized operator.
	QuestionOperatorAnswers asksservice.AuthorizeOperator
	// QuestionServingScope is the runtime's own owner scope, kept to the
	// peers QuestionServing admits: the serving runtime process
	// (asksservice.Host.EnableServingScope). Empty reserves none.
	QuestionServingScope  string
	QuestionServing       func(*identity.Peer) bool
	QuestionPresenter     asksservice.PresentationSession
	QuestionResponder     asksservice.AuthorizeResponder
	QuestionResponderWait asksservice.ResponderEnrollment
	// QuestionResponderAdmission checks the bound responder before Asks reads
	// the Book. Responder-wait uses QuestionResponderWait instead.
	QuestionResponderAdmission func(context.Context, *identity.Peer) error
	// QuestionResponderRefusal names responder callers refused by identity
	// alone, before the rights preparation runs. Its second argument says
	// whether the call is a responder wait.
	QuestionResponderRefusal func(*identity.Peer, bool) bool
	// QuestionChoiceResponder checks an enrolled assistant answering a
	// shared ordinary choice. Nil keeps those methods refused.
	QuestionChoiceResponder asksservice.AuthorizeChoiceResponder
	// QuestionActionAsk and QuestionActionResponder serve action approvals:
	// an app's stopped action, answered by the person or an answering chat.
	QuestionActionAsk       asksservice.AuthorizeActionAsk
	QuestionActionResponder asksservice.AuthorizeActionResponder
	QuestionActionAnswered  asksservice.ActionAnswered
	// QuestionActionAsked is told after an approval an agent may answer is
	// recorded.
	QuestionActionAsked func()
	// QuestionActionUnused is told when the asking app withdraws an
	// approval an answering chat already answered.
	QuestionActionUnused asksservice.ActionUnused
	// QuestionActionAnswerer names an answering chat's helper by its held
	// name, which an answer records.
	QuestionActionAnswerer func(context.Context, *identity.Peer, string) (string, bool)
	// QuestionActionPrepare runs before each list or answer of action
	// approvals, outside the Book lock; its context reaches the responder
	// check.
	QuestionActionPrepare func(context.Context) (context.Context, error)
	// QuestionAnsweringRequest asks for an answerer's enrollment. Nil keeps responder@1 RequestAnswering forbidden.
	QuestionAnsweringRequest asksservice.RequestAnswering
	// QuestionAskPolicy decides each application Ask, for example
	// AskPolicyFromRights. Nil keeps same-account Program proof.
	QuestionAskPolicy asksservice.AskPolicy
	// QuestionBoxResolver reads how the person knows a box a question names.
	// Nil refuses every question about a box.
	QuestionBoxResolver asksservice.ResolveBox
	// QuestionBoxAdmit and QuestionBoxAnswer check each question about a box
	// before it is asked and finish its answer's effect before the asker
	// reads it. They need QuestionBoxResolver; nil applies no effect.
	QuestionBoxAdmit  asksservice.AdmitBoxQuestion
	QuestionBoxAnswer asksservice.AwaitBoxAnswer
	// Prepared by trusted typed capability owners, independently of ordinary Ask.
	QuestionPermissionPrepare asksservice.PreparePermission
	QuestionPermissionObserve asksservice.ObservePermission
	// QuestionNotificationPolicy and QuestionNotificationBlocked decide
	// abstraction.asks/notification.post. Together they serve
	// notification@1, and notification-operator@1 beside QuestionOperator.
	// The runtime's job host confirms referenced operations and posts
	// operation_end notifications when their operation ends.
	QuestionNotificationPolicy  asksservice.NotificationPolicy
	QuestionNotificationBlocked asksservice.NotificationBlocked
	// RightsPolicy is an explicit decision provider. Enforcer authorization is
	// required to evaluate another receiving service's attributed subject.
	RightsPolicy *rights.DecisionPolicy
	// RightsStatePath is the file RightsPolicy decides from. Its folder is
	// watched, so the rights candidates' readiness follows the file; empty
	// follows only the policy's own committed changes.
	RightsStatePath        string
	RightsEnforcer         rightsservice.AuthorizeEnforcer
	RightsSelectorEnforcer rightsservice.AuthorizeSelectorEnforcer
	// RightsOperator explicitly authorizes policy administration; nil omits its contract.
	RightsOperator rightsservice.AuthorizeOperator
	// RightsOperatorChanges routes every operator edit;
	// nil lets every authorized operator edit directly.
	RightsOperatorChanges rightsservice.OperatorChanges
	RightsFirstUseAllow   rightsservice.ApplyFirstUseAllow
	RightsPermissionAllow rightsservice.ApplyPermissionAllow
	RightsPermissionUndo  rightsservice.UndoPermissionEffect
	RightsEndpoint        string
	// RightsActions are registered into RightsPolicy before the decision service
	// starts, with this host's account and executable as registrant. Registering
	// an action already in the catalogue writes nothing; a failed registration
	// leaves the decision service not ready. ResourceRightsActions lists the
	// actions of the resource services this runtime composes.
	RightsActions []string
	// Credentials explicitly adds a credentials host; nil omits its contracts.
	Credentials         CredentialsService
	CredentialsEndpoint string
	// ModelCredentials lets a model Ref name a credential the lookup applies for
	// the bound caller; nil refuses such a Ref as unsupported_mapping.
	ModelCredentials modelservice.CredentialApplier
	// Inference explicitly adds an inference host; nil omits its contract.
	Inference               InferenceService
	InferenceEndpoint       string
	InferenceRemoteEndpoint string
	// Providers adds the declared providers' candidates after the runtime's
	// own; nil adds none.
	Providers DeclaredProviders
	// Registry explicitly adds the provider registry profile; nil omits it.
	Registry         RegistryService
	RegistryEndpoint string
	// Lending explicitly adds the abstraction.storage/lend@1 profile over a
	// declared lending provider; nil omits it.
	Lending         LendingService
	LendingEndpoint string
	// Applications supplies the experimental application directory profile.
	Applications         ApplicationsService
	ApplicationsEndpoint string
	// JobRoot enables a private store; ManagedJobs retains its generated owner.
	JobRoot, JobOwner, JobEndpoint string
	JobExecutor                    acceptanceprovider.Executor
	// JobPolicy may narrow same-owner Program-proven access. It cannot grant
	// another OS user or substitute claims for the observed executable path.
	ManagedJobs bool
	JobPolicy   func(*identity.Peer) bool
	// JobSetAside hears each job journal the store's start set aside or
	// skipped (acceptanceprovider.Options.SetAside); nil hears none.
	JobSetAside func(path, reason string)
	// JobOfferRequestLookup supplies the local delivery owner with Job's check
	// for an accepted offer operation before the executor can deliver work.
	JobOfferRequestLookup func(func(context.Context, string) ([]byte, bool, error))
	// JobSuccessor supplies the runtime with Job's submission of an
	// operation's accepted arguments again, in its owner's scope, for work
	// the runtime itself starts again (acceptanceprovider SubmitSuccessor).
	JobSuccessor func(func(context.Context, string, map[string]json.RawMessage) (string, jobapi.AcceptanceOutcome, error))
	// JobOperationProgram supplies the runtime with the program that owns
	// an operation, as Job authenticated it (acceptanceprovider
	// OperationProgram).
	JobOperationProgram func(func(string) (string, bool))
	// JobResultLinked hears each name LinkResult makes; nil
	// hears nothing. It must return at once.
	JobResultLinked func(acceptanceprovider.ResultLinked)
	// JobResultHeld is asked, before a linked result is collected, whether
	// another owner still holds the file at its path; nil holds nothing.
	JobResultHeld func(path string) bool
	// JobMethodPolicy may narrow access per generated method after caller
	// authorization. Nil retains same-owner Program-proven access plus JobPolicy.
	// It supplies no rights-service lookup by itself.
	JobMethodPolicy acceptanceprovider.MethodPolicy
	// JobStanding decides accepted work again while it runs, asking nobody;
	// nil decides nothing again.
	// JobStandingChanges, when set, subscribes a recheck of every unfinished
	// job to each committed rights change and returns its removal.
	JobStanding        acceptanceprovider.StandingDecider
	JobStandingChanges func(changed func()) (remove func())
	Sink               logstore.Sink
	// OnError reports startup and service failures. Serve delivers provider
	// catalogue diagnostics serially and may coalesce pending duplicates.
	// Close discards pending catalogue diagnostics and allows an already
	// admitted callback to finish on the Serve stack.
	OnError func(error)
}

type Host struct {
	resolver            *resolverhost.Host
	logging             *logservice.Host
	config              *configservice.Host
	configObserverIndex int
	jobs                *jobHost
	// notifications is set once the question host serves notification@1;
	// questionBook is that host's Book, which postEndedOperations edits.
	notifications       bool
	questionBook        *asks.Book
	model               *modelservice.Host
	modelIndex          int
	modelCatalog        bool // catalog@1 shares the model endpoint
	router              *routerservice.Host
	routerIndex         int
	resourceTable       *resourceservice.Host
	resourceTableIndex  int
	storage             *storageservice.Host
	storageIndex        int
	questions           *asksservice.Host
	questionIndex       int
	rights              *rightsservice.Host
	rightsIndex         int
	rightsOperatorIndex int
	rightsPolicy        *rights.DecisionPolicy
	rightsStatePath     string
	credentials         CredentialsService
	credentialsIndex    int
	inference           InferenceService
	inferenceIndex      int
	providers           DeclaredProviders
	providerDiagnostics *providerDiagnostics
	registry            RegistryService
	registryIndex       int
	lending             LendingService
	lendingIndex        int
	applications        ApplicationsService
	applicationsIndex   int
	applicationsV3Index int
	messagesIndex       int
	mu                  sync.Mutex
	candidates          []resolverhost.Candidate
	onError             func(error)
	startupErrors       []error
	lifecycle           sync.Mutex
	started, closed     bool
	stopServices        context.CancelFunc
	stopProviders       context.CancelFunc
	providersDone       chan struct{}
	closeOnce           sync.Once
	// life ends when Close starts; waits the host's services make for a
	// volume or a lock end with it.
	life     context.Context
	endLife  context.CancelFunc
	closeErr error
}

// JobLogicalOwner returns the identity of this host's already-open Job provider.
// A host without Jobs has no such identity. It creates no provider or storage.
func (h *Host) JobLogicalOwner() string {
	if h == nil || h.jobs == nil || h.jobs.provider == nil {
		return ""
	}
	return h.jobs.provider.LogicalOwner()
}

// OfferDownload hands the original bound Panel call to this host's existing
// Job owner. A nil files slice reads the accepted offer by caller and key.
func (h *Host) OfferDownload(ctx context.Context, call *listen.FramedCall, key string, files []jobapi.Submission) jobapi.SetAcceptance {
	if h == nil || h.jobs == nil {
		return unavailableOfferDownload()
	}
	return h.jobs.offerDownload(ctx, call, key, files)
}

// CollectJobTmp delegates one explicit pass to the already-open Job provider.
// It starts no provider and schedules no maintenance; the serve runtime calls
// it after work ends and once a day, with the current tmp_max_retention.
func (h *Host) CollectJobTmp(ctx context.Context, now time.Time, maxRetention time.Duration) ([]acceptanceprovider.TmpRemoval, error) {
	if h == nil || h.jobs == nil || h.jobs.provider == nil {
		return nil, nil
	}
	return h.jobs.collectTmp(ctx, now, maxRetention)
}

// OnJobEnded gives the already-open Job provider a function told each time
// its executor ends an operation. A host without Jobs tells nobody.
func (h *Host) OnJobEnded(ended func()) {
	if h == nil || h.jobs == nil || h.jobs.provider == nil {
		return
	}
	h.jobs.provider.SetOnEnded(ended)
}

// CollectJobPartials delegates one explicit partial-only pass to the
// already-open Job provider: the partial file of failed or cancelled work
// ended at least minAge ago. It starts no provider and schedules nothing.
func (h *Host) CollectJobPartials(ctx context.Context, now time.Time, minAge time.Duration) ([]acceptanceprovider.TmpRemoval, error) {
	if h == nil || h.jobs == nil || h.jobs.provider == nil {
		return nil, nil
	}
	return h.jobs.collectPartials(ctx, now, minAge)
}

// DiscardJobPartial removes the unfinished bytes of one ended failed or
// cancelled operation now, so the person gets the disk space back without
// waiting for the retention grace. A result, a running operation and bytes
// with another name are never removed.
func (h *Host) DiscardJobPartial(ctx context.Context, operationID string) ([]acceptanceprovider.TmpRemoval, error) {
	if h == nil || h.jobs == nil || h.jobs.provider == nil {
		return nil, nil
	}
	return h.jobs.discardPartial(ctx, operationID)
}

// StartupErrors returns the provider startup failures Listen found, in order.
// They are the errors also passed to Options.OnError, and they are kept when
// OnError is nil. Each failed provider's contracts stay registered and resolve
// not_ready.
// StorageServicesFor serves the storage reader and writer to a caller the
// host names itself, such as a paired key; nil without a storage endpoint.
func (h *Host) StorageServicesFor(ctx context.Context, caller storageservice.Caller) []storageapi.ServedService {
	if h == nil || h.storage == nil {
		return nil
	}
	return h.storage.ServicesFor(ctx, caller)
}

func (h *Host) StartupErrors() []error {
	return append([]error(nil), h.startupErrors...)
}

// configureEndpoints resolves defaults before any listeners or stores open.
func configureEndpoints(options Options) (Options, error) {
	var err error
	if options.Endpoint == "" {
		options.Endpoint, err = resolution.CheckedDefaultEndpoint()
		if err != nil {
			return Options{}, err
		}
	}
	for _, item := range []struct {
		value   *string
		service string
	}{
		{&options.LogEndpoint, "logging-v1"}, {&options.ConfigEndpoint, "config-v1"},
	} {
		if *item.value == "" {
			*item.value, err = bootstrap.Endpoint(item.service)
			if err != nil {
				return Options{}, err
			}
		}
	}
	if options.JobRoot != "" && options.JobEndpoint == "" {
		options.JobEndpoint, err = bootstrap.Endpoint("job-acceptance-v1")
		if err != nil {
			return Options{}, err
		}
	}
	if options.Router != nil && options.RouterEndpoint == "" {
		options.RouterEndpoint, err = bootstrap.Endpoint("router-v1")
		if err != nil {
			return Options{}, err
		}
	}
	if options.ResourceTable != nil && options.ResourceTableEndpoint == "" {
		options.ResourceTableEndpoint, err = bootstrap.Endpoint("resource-table-v1")
		if err != nil {
			return Options{}, err
		}
	}
	if options.ModelRegistry != nil && options.ModelEndpoint == "" {
		options.ModelEndpoint, err = bootstrap.Endpoint("model-v1")
		if err != nil {
			return Options{}, err
		}
	}
	if options.Storage != nil && options.StorageEndpoint == "" {
		options.StorageEndpoint, err = bootstrap.Endpoint("storage-content-v1")
		if err != nil {
			return Options{}, err
		}
	}
	if options.QuestionBook != nil && options.QuestionEndpoint == "" {
		options.QuestionEndpoint, err = bootstrap.Endpoint("asks-application-v1")
		if err != nil {
			return Options{}, err
		}
	}
	if options.RightsPolicy != nil && options.RightsEndpoint == "" {
		options.RightsEndpoint, err = bootstrap.Endpoint("rights-authorization-v1")
		if err != nil {
			return Options{}, err
		}
	}
	return options, nil
}

// Listen starts independently available providers and the resolver. Provider-local
// startup failures are reported through OnError; their contracts remain not_ready
// or unavailable. Invalid configuration and resolver failure return an error.
func Listen(options Options) (*Host, error) {
	if (options.ConfigStore == nil) != (options.ConfigUserKey == "") {
		return nil, errors.New("runtime: configuration storage requires a provider and private key")
	}
	if err := validateCredentials(options); err != nil {
		return nil, err
	}
	if err := validateApplications(options); err != nil {
		return nil, err
	}
	if err := validateRegistry(options); err != nil {
		return nil, err
	}
	if err := validateLending(options); err != nil {
		return nil, err
	}
	if err := validateInference(options); err != nil {
		return nil, err
	}
	if options.RightsPolicy == nil && (options.RightsEndpoint != "" || options.RightsEnforcer != nil || options.RightsSelectorEnforcer != nil || options.RightsOperator != nil || options.RightsFirstUseAllow != nil || options.RightsPermissionAllow != nil || options.RightsPermissionUndo != nil || len(options.RightsActions) > 0) {
		return nil, errors.New("runtime: authorization requires an explicit decision policy")
	}
	if options.QuestionPresenter != nil && (options.QuestionBook == nil || options.QuestionOperator == nil) {
		return nil, errors.New("facade: question presenter requires question book and operator")
	}
	if options.QuestionResponderWait != nil && options.QuestionResponder == nil {
		return nil, errors.New("runtime: responder wait requires responder authority")
	}
	if options.QuestionResponderAdmission != nil && options.QuestionResponder == nil && options.QuestionChoiceResponder == nil && options.QuestionAnsweringRequest == nil {
		return nil, errors.New("runtime: responder admission requires responder authority")
	}
	if options.QuestionBook != nil && !options.QuestionBook.ApplicationProfile() || options.QuestionBook == nil && (options.QuestionEndpoint != "" || options.QuestionOperator != nil || options.QuestionResponder != nil || options.QuestionChoiceResponder != nil || options.QuestionAnsweringRequest != nil || options.QuestionAskPolicy != nil || options.QuestionBoxResolver != nil || options.QuestionBoxAdmit != nil || options.QuestionBoxAnswer != nil || options.QuestionPermissionPrepare != nil || options.QuestionPermissionObserve != nil || options.QuestionNotificationPolicy != nil || options.QuestionNotificationBlocked != nil) {
		return nil, errors.New("runtime: questions require a separate application-profile book")
	}
	if (options.QuestionNotificationPolicy == nil) != (options.QuestionNotificationBlocked == nil) {
		return nil, errors.New("runtime: notifications require both the posting policy and the block check")
	}
	if (options.Storage != nil) != (options.StoragePolicy != nil) || (options.Storage == nil && options.StorageEndpoint != "") {
		return nil, errors.New("runtime: storage requires an explicit provider and content policy")
	}
	if options.StorageWritePolicy != nil || options.StorageWriteLimit != 0 || options.StorageWriteRecordPath != "" || options.StorageWriteRecords != nil {
		if _, writable := options.Storage.(storageservice.WritableStore); !writable || options.StorageWritePolicy == nil || options.StorageWriteLimit < 1 || !filepath.IsAbs(options.StorageWriteRecordPath) {
			return nil, errors.New("runtime: storage writes require a writable provider, explicit write policy, positive size limit and absolute record path")
		}
	}
	if (options.StorageChangesPolicy != nil || options.StorageChangesInterval != 0 || options.StorageChangesCapacity != 0) &&
		(options.Storage == nil || options.StorageChangesPolicy == nil || options.StorageChangesInterval < 0 || options.StorageChangesCapacity < 0) {
		return nil, errors.New("runtime: storage change observation requires a provider, explicit observe policy and nonnegative bounds")
	}
	if (options.StorageInventoryPolicy != nil) != (options.StorageInventorySources != nil) ||
		options.StorageInventoryPolicy != nil && options.Storage == nil {
		return nil, errors.New("runtime: the storage inventory requires a provider, an explicit read gate and designated sources")
	}
	if options.StorageOperatorPolicy != nil && options.StorageInventoryPolicy == nil {
		return nil, errors.New("runtime: the storage operator requires the storage inventory")
	}
	if options.StorageReportPolicy != nil && options.StorageInventoryPolicy == nil {
		return nil, errors.New("runtime: the damage report policy requires the storage inventory")
	}
	if options.ModelPolicy != nil && options.ModelRegistry == nil {
		return nil, errors.New("runtime: model policy requires an explicit model registry")
	}
	if options.Router == nil && (options.RouterEndpoint != "" || options.RouterPolicy != nil || options.RouterHostListing != nil) {
		return nil, errors.New("runtime: router configuration requires an explicit router provider")
	}
	if options.ResourceTable == nil && (options.ResourceTableEndpoint != "" || options.ResourceTablePolicy != nil || options.ResourceLeases != nil || options.ResourceEnforcer != nil) {
		return nil, errors.New("runtime: resource table configuration requires an explicit table provider")
	}
	jobsConfigured := options.JobRoot != "" || options.JobOwner != "" || options.JobEndpoint != "" || options.JobExecutor != nil || options.ManagedJobs
	if jobsConfigured && (options.JobRoot == "" || (options.JobOwner == "") != options.ManagedJobs) {
		return nil, errors.New("runtime: jobs require a private root and either explicit or managed ownership")
	}
	owner, err := user.Current()
	if err != nil {
		return nil, err
	}
	if owner.Uid == "" {
		return nil, errors.New("runtime: owner identity unavailable")
	}
	options, err = configureEndpoints(options)
	if err != nil {
		return nil, err
	}
	life, endLife := context.WithCancel(context.Background())
	h := &Host{life: life, endLife: endLife, onError: options.OnError, modelIndex: -1, routerIndex: -1, resourceTableIndex: -1, storageIndex: -1, questionIndex: -1, rightsIndex: -1, rightsOperatorIndex: -1}
	var startupErrors []error
	var l *logservice.Host
	if options.Sink == nil {
		startupErrors = append(startupErrors, ErrNoLogSink)
	} else if l, err = logservice.Listen(options.LogEndpoint, options.Sink); err != nil {
		startupErrors = append(startupErrors, fmt.Errorf("runtime logging startup: %w", err))
	} else {
		h.logging = l
		l.OnError = options.OnError
		l.KeepInfoMilestone = options.LogKeepInfoMilestone
		if options.LogHistoryPolicy != nil {
			if err := l.EnableHistoryPolicy(options.LogHistoryPolicy); err != nil {
				return nil, errors.Join(err, h.Close())
			}
		}
		if options.LogApplicationHistoryPolicy.Check != nil || options.LogApplicationHistoryPolicy.Fits != nil {
			if err := l.EnableApplicationHistoryPolicy(options.LogApplicationHistoryPolicy); err != nil {
				return nil, errors.Join(err, h.Close())
			}
		}
		if options.LogSourcePolicy != nil {
			if err := l.EnableSourceReader(logservice.NativeSourceAdapters(), options.LogSourcePolicy); err != nil {
				return nil, errors.Join(err, h.Close())
			}
			if options.LogProtectedSources != nil {
				if err := l.EnableProtectedSources(options.LogProtectedSources); err != nil {
					return nil, errors.Join(err, h.Close())
				}
			}
		}
	}
	var c *configservice.Host
	if options.ConfigStore == nil {
		c, err = configservice.Listen(options.ConfigEndpoint)
	} else {
		c, err = configservice.ListenWithStore(options.ConfigEndpoint, options.ConfigStore, options.ConfigUserKey)
	}
	if err != nil {
		startupErrors = append(startupErrors, fmt.Errorf("runtime config startup: %w", err))
	} else {
		h.config = c
		if options.ConfigWithoutMachine {
			if err = c.OmitMachineRung(); err != nil {
				return nil, errors.Join(err, h.Close())
			}
		}
		if options.ConfigObservationSource != nil {
			if err = c.EnableObservation(options.ConfigObservationSource); err != nil {
				return nil, errors.Join(err, h.Close())
			}
		}
		if options.ConfigEditPolicy != nil {
			if err = c.EnableEditPolicy(options.ConfigEditPolicy); err != nil {
				return nil, errors.Join(err, h.Close())
			}
		}
		if options.ConfigKeyEditPolicy != nil {
			if err = c.EnableKeyEditPolicy(options.ConfigKeyEditPolicy); err != nil {
				return nil, errors.Join(err, h.Close())
			}
		}
		if err = c.EnableTypedConfig(options.ConfigTyped); err != nil {
			return nil, errors.Join(err, h.Close())
		}
		c.OnError = options.OnError
	}
	if jobsConfigured {
		h.jobs, err = listenJobsAfterDrain(options.JobEndpoint, options.JobRoot, options.JobOwner, owner.Uid, options.JobPolicy, options.JobExecutor, options.ManagedJobs, acceptanceprovider.Options{SetAside: options.JobSetAside, Context: h.life})
		if err == nil {
			h.jobs.methodPolicy = options.JobMethodPolicy
			h.jobs.standing(options.JobStanding, options.JobStandingChanges)
		}
		if err != nil {
			// A failed store cannot establish its logical owner. Publish no job
			// reference until that owner and the authenticated listener exist.
			startupErrors = append(startupErrors, fmt.Errorf("runtime jobs startup: %w", err))
		} else {
			h.jobs.onError = options.OnError
			h.jobs.provider.SetErrorReporter(options.OnError)
			h.jobs.provider.SetResultLinked(options.JobResultLinked)
			h.jobs.provider.SetResultHeld(options.JobResultHeld)
			if options.JobOfferRequestLookup != nil {
				options.JobOfferRequestLookup(h.jobs.provider.AcceptedOfferRequest)
			}
			if options.JobSuccessor != nil {
				options.JobSuccessor(h.jobs.provider.SubmitSuccessor)
			}
			if options.JobOperationProgram != nil {
				options.JobOperationProgram(h.jobs.provider.OperationProgram)
			}
		}
	}
	if options.ModelRegistry != nil {
		h.model, err = modelservice.Listen(options.ModelEndpoint, options.ModelRegistry)
		if err != nil {
			startupErrors = append(startupErrors, fmt.Errorf("runtime model startup: %w", err))
		} else {
			h.model.OnError = options.OnError
			if options.ModelPolicy != nil {
				if err := h.model.EnablePolicy(options.ModelPolicy); err != nil {
					return nil, errors.Join(err, h.Close())
				}
			}
			if options.ModelCredentials != nil {
				if err := h.model.EnableCredentials(options.ModelCredentials); err != nil {
					return nil, errors.Join(err, h.Close())
				}
			}
			// catalog@1 shares the model endpoint and reads this runtime's own
			// resource table and router, gated like router@1 Offer.
			if options.Router != nil && options.ResourceTable != nil && options.RouterPolicy != nil && options.ModelCatalogue != nil {
				sources := modelCatalogSources(options.Router, options.ResourceTable, options.ResourceLeases, options.ModelCatalogue)
				sources.Recipes = options.ModelRecipes
				if err := h.model.EnableCatalog(sources, modelCatalogPolicy(options.RouterPolicy)); err != nil {
					return nil, errors.Join(err, h.Close())
				}
				h.modelCatalog = true
			}
		}
	}
	if options.Router != nil {
		h.router, err = routerservice.Listen(options.RouterEndpoint, options.Router)
		if err != nil {
			startupErrors = append(startupErrors, fmt.Errorf("runtime router startup: %w", err))
		} else {
			h.router.OnError = options.OnError
			if options.RouterHostListing != nil {
				if err := h.router.EnableHostListing(options.RouterHostListing); err != nil {
					return nil, errors.Join(err, h.Close())
				}
			}
			if options.RouterPolicy != nil {
				if err := h.router.EnablePolicy(options.RouterPolicy); err != nil {
					return nil, errors.Join(err, h.Close())
				}
			}
			if options.RouterResidents != nil {
				if err := h.router.EnableResidents(options.RouterResidents); err != nil {
					return nil, errors.Join(err, h.Close())
				}
			}
		}
	}
	if options.ResourceTable != nil {
		h.resourceTable, err = resourceservice.Listen(options.ResourceTableEndpoint, options.ResourceTable)
		if err != nil {
			startupErrors = append(startupErrors, fmt.Errorf("runtime resource table startup: %w", err))
		} else {
			h.resourceTable.OnError = options.OnError
			if options.ResourceTablePolicy != nil {
				if err := h.resourceTable.EnablePolicy(options.ResourceTablePolicy); err != nil {
					return nil, errors.Join(err, h.Close())
				}
			}
			if options.ResourceLeases != nil {
				if err := h.resourceTable.EnableLeases(options.ResourceLeases); err != nil {
					return nil, errors.Join(err, h.Close())
				}
			}
			if options.ResourceEnforcer != nil {
				if err := h.resourceTable.EnableEnforcer(options.ResourceEnforcer); err != nil {
					return nil, errors.Join(err, h.Close())
				}
			}
		}
	}
	if options.Storage != nil {
		h.storage, err = storageservice.Listen(options.StorageEndpoint, options.Storage, options.StoragePolicy)
		if err != nil {
			startupErrors = append(startupErrors, fmt.Errorf("runtime storage startup: %w", err))
		} else {
			h.storage.OnError = options.OnError
			if options.StorageSources != nil {
				if err := h.storage.EnableSources(options.StorageSources, options.StoragePresent); err != nil {
					return nil, errors.Join(err, h.Close())
				}
			}
			if options.StorageWritePolicy != nil {
				records := options.StorageWriteRecords
				if records == nil {
					records = casapi.BoundedFileStore{MaxBytes: storageservice.MaxRecordFileBytes}
				}
				if err := h.storage.EnableWriter(options.StorageWritePolicy, options.StorageWriteLimit, records, options.StorageWriteRecordPath); err != nil {
					return nil, errors.Join(err, h.Close())
				}
				if options.StorageStaging != nil {
					if err := h.storage.EnableStaging(options.StorageStaging); err != nil {
						return nil, errors.Join(err, h.Close())
					}
					if options.StorageRoom != nil {
						if err := h.storage.EnableRoom(options.StorageRoom); err != nil {
							return nil, errors.Join(err, h.Close())
						}
					}
				}
				if options.StorageWriterGuard != nil {
					if err := h.storage.EnableWriterGuard(*options.StorageWriterGuard); err != nil {
						startupErrors = append(startupErrors, fmt.Errorf("runtime storage write guard startup: %w", err))
					}
				}
			}
			if options.StorageCallers != nil {
				if err := h.storage.EnableCallers(*options.StorageCallers); err != nil {
					return nil, errors.Join(err, h.Close())
				}
			}
			if options.StorageChangesPolicy != nil {
				interval, capacity := options.StorageChangesInterval, options.StorageChangesCapacity
				if interval == 0 {
					interval = time.Second
				}
				if capacity == 0 {
					capacity = storageservice.DefaultChangeCapacity
				}
				if err := h.storage.EnableChanges(options.StorageChangesPolicy, interval, capacity); err != nil {
					return nil, errors.Join(err, h.Close())
				}
			}
			if options.StorageRemoval != nil {
				if err := h.storage.EnableRemoval(*options.StorageRemoval); err != nil {
					startupErrors = append(startupErrors, fmt.Errorf("runtime storage removal startup: %w", err))
					options.StorageRemoval = nil
				}
			}
			if options.StorageInventoryPolicy != nil {
				if err := h.storage.EnableInventory(options.StorageInventoryPolicy, options.StorageInventorySources); err != nil {
					return nil, errors.Join(err, h.Close())
				}
				if options.StorageOperatorPolicy != nil {
					if err := h.storage.EnableOperator(options.StorageOperatorPolicy); err != nil {
						return nil, errors.Join(err, h.Close())
					}
				}
				if options.StorageReportPolicy != nil {
					if err := h.storage.EnableDamageReports(options.StorageReportPolicy); err != nil {
						return nil, errors.Join(err, h.Close())
					}
				}
			}
		}
	}
	if options.QuestionBook != nil {
		if options.QuestionResponderWait != nil && options.RightsPolicy != nil {
			h.questions, err = asksservice.ListenWithResponderObservation(options.QuestionEndpoint, options.QuestionBook, options.RightsPolicy.OnChange)
		} else {
			h.questions, err = asksservice.Listen(options.QuestionEndpoint, options.QuestionBook)
		}
		if err != nil {
			startupErrors = append(startupErrors, fmt.Errorf("runtime questions startup: %w", err))
		} else {
			h.questions.OnError = options.OnError
			if options.QuestionPermissionPrepare != nil {
				if err := h.questions.EnablePermission(options.QuestionPermissionPrepare); err != nil {
					return nil, errors.Join(err, h.Close())
				}
			}
			if options.QuestionPermissionObserve != nil {
				if err := h.questions.EnablePermissionObservation(options.QuestionPermissionObserve); err != nil {
					return nil, errors.Join(err, h.Close())
				}
			}
			if options.QuestionOperator != nil {
				if err := h.questions.EnableOperator(options.QuestionOperator); err != nil {
					return nil, errors.Join(err, h.Close())
				}
			}
			if options.QuestionOperatorAnswers != nil {
				if err := h.questions.EnableOperatorAnswers(options.QuestionOperatorAnswers); err != nil {
					return nil, errors.Join(err, h.Close())
				}
			}
			if options.QuestionServingScope != "" {
				if err := h.questions.EnableServingScope(options.QuestionServingScope, options.QuestionServing); err != nil {
					return nil, errors.Join(err, h.Close())
				}
			}
			if options.QuestionPresenter != nil {
				if err := h.questions.EnablePresenter(options.QuestionPresenter); err != nil {
					return nil, errors.Join(err, h.Close())
				}
			}
			if options.RightsPolicy != nil && options.RightsPolicy.RefreshMetaHolder != nil && (options.QuestionResponder != nil || options.QuestionChoiceResponder != nil || options.QuestionAnsweringRequest != nil) {
				if err := h.questions.EnableResponderPreparation(options.RightsPolicy.PrepareMetaHolderContext); err != nil {
					return nil, errors.Join(err, h.Close())
				}
			}
			if options.QuestionResponderRefusal != nil {
				if err := h.questions.EnableResponderRefusal(options.QuestionResponderRefusal); err != nil {
					return nil, errors.Join(err, h.Close())
				}
			}
			if options.QuestionResponderAdmission != nil {
				if err := h.questions.EnableResponderAdmission(options.QuestionResponderAdmission); err != nil {
					return nil, errors.Join(err, h.Close())
				}
			}
			if options.QuestionResponder != nil {
				if err := h.questions.EnableResponder(options.QuestionResponder); err != nil {
					return nil, errors.Join(err, h.Close())
				}
			}
			if options.QuestionResponderWait != nil {
				if err := h.questions.EnableResponderWait(options.QuestionResponderWait); err != nil {
					return nil, errors.Join(err, h.Close())
				}
			}
			if options.QuestionChoiceResponder != nil {
				if err := h.questions.EnableChoiceResponder(options.QuestionChoiceResponder); err != nil {
					return nil, errors.Join(err, h.Close())
				}
			}
			if options.QuestionActionAsk != nil || options.QuestionActionResponder != nil {
				if err := h.questions.EnableActionApprovals(options.QuestionActionAsk, options.QuestionActionResponder, options.QuestionActionAnswered, options.QuestionActionAsked); err != nil {
					return nil, errors.Join(err, h.Close())
				}
				if options.QuestionActionAnswerer != nil {
					if err := h.questions.SetActionAnswerer(options.QuestionActionAnswerer); err != nil {
						return nil, errors.Join(err, h.Close())
					}
				}
				if options.QuestionActionUnused != nil {
					if err := h.questions.ReportUnusedActionAnswers(options.QuestionActionUnused); err != nil {
						return nil, errors.Join(err, h.Close())
					}
				}
				if options.QuestionActionPrepare != nil {
					if err := h.questions.SetActionPrepare(options.QuestionActionPrepare); err != nil {
						return nil, errors.Join(err, h.Close())
					}
				}
			}
			if options.QuestionAnsweringRequest != nil {
				if err := h.questions.EnableAnsweringRequest(options.QuestionAnsweringRequest); err != nil {
					return nil, errors.Join(err, h.Close())
				}
			}
			if options.QuestionAskPolicy != nil {
				if err := h.questions.EnableAskPolicy(options.QuestionAskPolicy); err != nil {
					return nil, errors.Join(err, h.Close())
				}
			}
			if options.QuestionBoxResolver != nil {
				if err := h.questions.EnableBoxQuestions(options.QuestionBoxResolver); err != nil {
					return nil, errors.Join(err, h.Close())
				}
			}
			if options.QuestionBoxAdmit != nil || options.QuestionBoxAnswer != nil {
				if err := h.questions.EnableBoxAnswers(options.QuestionBoxAdmit, options.QuestionBoxAnswer); err != nil {
					return nil, errors.Join(err, h.Close())
				}
			}
			if options.QuestionNotificationPolicy != nil {
				var owner asksservice.OperationOwner
				if h.jobs != nil {
					owner = h.jobs.operationOwner
				}
				if err := h.questions.EnableNotifications(options.QuestionNotificationPolicy, options.QuestionNotificationBlocked, owner); err != nil {
					return nil, errors.Join(err, h.Close())
				}
				h.notifications, h.questionBook = true, options.QuestionBook
			}
		}
	}
	if options.RightsPolicy != nil {
		err = registerRightsActions(options.RightsPolicy, options.RightsActions)
		if err == nil {
			h.rights, err = rightsservice.Listen(options.RightsEndpoint, options.RightsPolicy, options.RightsEnforcer)
		}
		if err != nil {
			startupErrors = append(startupErrors, fmt.Errorf("runtime rights startup: %w", err))
		} else {
			h.rights.OnError = options.OnError
			if options.RightsSelectorEnforcer != nil {
				if err := h.rights.EnableSelectorEnforcer(options.RightsSelectorEnforcer); err != nil {
					return nil, errors.Join(err, h.Close())
				}
			}
			if options.RightsPermissionAllow != nil || options.RightsPermissionUndo != nil {
				if err := h.rights.EnablePermissionEffects(options.RightsPermissionAllow, options.RightsPermissionUndo); err != nil {
					return nil, errors.Join(err, h.Close())
				}
			}
			if options.RightsFirstUseAllow != nil {
				if err := h.rights.EnableFirstUseAllow(options.RightsFirstUseAllow); err != nil {
					return nil, errors.Join(err, h.Close())
				}
			}
			if options.RightsOperator != nil {
				if err := h.rights.EnableOperator(options.RightsOperator); err != nil {
					return nil, errors.Join(err, h.Close())
				}
			}
			if options.RightsOperatorChanges != nil {
				if err := h.rights.EnableOperatorChanges(options.RightsOperatorChanges); err != nil {
					return nil, errors.Join(err, h.Close())
				}
			}
		}
	}
	for _, registration := range []struct {
		capability, contract, endpoint string
		ready                          bool
	}{
		{"abstraction.logging", "abstraction.logging/sink@1", options.LogEndpoint, h.logging != nil},
		{"abstraction.config", "abstraction.config/reader@1", options.ConfigEndpoint, h.config != nil},
	} {
		h.candidates = append(h.candidates, resolverhost.Candidate{Ready: registration.ready, Reference: wire.ServiceReference{
			Provider: "openabstractions.user-runtime", Capability: registration.capability, Contract: registration.contract,
			Scope: wire.ScopeLocal, Transport: resolution.LocalTransport, Endpoint: registration.endpoint,
			Guarantees: []string{},
		}})
	}
	if h.jobs != nil {
		h.candidates = append(h.candidates, h.jobs.candidate(options.JobEndpoint))
		operations := h.jobs.candidate(options.JobEndpoint)
		operations.Reference.Contract = "abstraction.job/operations@1"
		h.candidates = append(h.candidates, operations)
	}
	// Reader and editor share the configuration listener's readiness lifetime.
	editor := h.candidates[1]
	editor.Reference.Contract = "abstraction.config/editor@1"
	h.candidates = append(h.candidates, editor)
	for _, contract := range []string{"abstraction.config/reader@2", "abstraction.config/editor@2"} {
		typed := h.candidates[1]
		typed.Reference.Contract = contract
		h.candidates = append(h.candidates, typed)
	}
	h.configObserverIndex = -1
	if h.config != nil && h.config.ObservationAvailable() {
		observer := h.candidates[1]
		observer.Reference.Contract = "abstraction.config/observer@1"
		observer.Ready = false
		h.configObserverIndex = len(h.candidates)
		h.candidates = append(h.candidates, observer)
		observer.Reference.Contract = "abstraction.config/observer@2"
		h.candidates = append(h.candidates, observer)
	}
	// Without a logging provider the history contracts stay registered not_ready,
	// like the sink, so a client sees the missing sink instead of an unknown
	// contract. A provider that offers no history or observation omits them.
	// Crash reports share the sink's listener and readiness.
	crash := h.candidates[0]
	crash.Reference.Contract = "abstraction.logging/crash@1"
	h.candidates = append(h.candidates, crash)
	if h.logging == nil || h.logging.HistoryAvailable() {
		history := h.candidates[0]
		history.Reference.Contract = "abstraction.logging/reader@1"
		h.candidates = append(h.candidates, history)
	}
	if h.logging == nil || h.logging.ObservationAvailable() {
		observer := h.candidates[0]
		observer.Reference.Contract = "abstraction.logging/observer@1"
		h.candidates = append(h.candidates, observer)
	}
	if options.LogApplicationHistoryPolicy.Check != nil {
		for _, contract := range []string{"abstraction.logging/reader@2", "abstraction.logging/observer@2"} {
			application := h.candidates[0]
			application.Reference.Contract = contract
			application.Ready = h.logging != nil && h.logging.ApplicationHistoryAvailable()
			h.candidates = append(h.candidates, application)
		}
	}
	if h.logging == nil || h.logging.SourceReaderAvailable() {
		sources := h.candidates[0]
		sources.Reference.Contract = "abstraction.logging/source-reader@1"
		h.candidates = append(h.candidates, sources)
	}
	// Debug packages decide each program as reader@2 does, so they are served
	// beside it.
	if options.LogApplicationHistoryPolicy.Check != nil {
		packages := h.candidates[0]
		packages.Reference.Contract = "abstraction.logging/package@1"
		packages.Ready = h.logging != nil && h.logging.PackagesAvailable() && h.logging.ApplicationHistoryAvailable()
		h.candidates = append(h.candidates, packages)
		// The unified view admits each row as reader@2 does.
		view := h.candidates[0]
		view.Reference.Contract = "abstraction.logging/view@1"
		view.Ready = h.logging != nil && h.logging.ApplicationHistoryAvailable()
		h.candidates = append(h.candidates, view)
	}
	if h.jobs != nil {
		inventory := h.jobs.candidate(options.JobEndpoint)
		inventory.Reference.Contract = "abstraction.job/inventory@1"
		h.candidates = append(h.candidates, inventory)
		// The operator profile is served only when a method policy decides each
		// of its calls; without one it would forbid every call.
		if options.JobMethodPolicy != nil {
			operator := h.jobs.candidate(options.JobEndpoint)
			operator.Reference.Contract = "abstraction.job/operator@1"
			h.candidates = append(h.candidates, operator)
			// A kind's own operator, such as the person's download
			// operator, is served on the same endpoint under the same
			// per-call decision. It resolves
			// under its contract's own capability, abstraction.download for
			// abstraction.download/operator@1, as every contract resolves
			// through client.ResolveService.
			if kind, ok := options.JobExecutor.(acceptanceprovider.KindOperatorServer); ok {
				if capability, _, found := strings.Cut(kind.KindOperatorContract(), "/"); found && capability != "" {
					served := h.jobs.candidate(options.JobEndpoint)
					served.Reference.Capability = capability
					served.Reference.Contract = kind.KindOperatorContract()
					h.candidates = append(h.candidates, served)
				}
			}
		}
	}
	if options.ModelRegistry != nil {
		h.modelIndex = len(h.candidates)
		h.candidates = append(h.candidates, resolverhost.Candidate{Ready: h.model != nil, Reference: wire.ServiceReference{
			Provider: "openabstractions.user-runtime", Capability: "abstraction.model", Contract: "abstraction.model/resolver@1", Scope: wire.ScopeLocal, Transport: resolution.LocalTransport, Endpoint: options.ModelEndpoint, Guarantees: []string{},
		}})
		if h.modelCatalog {
			h.candidates = append(h.candidates, resolverhost.Candidate{Ready: h.model != nil, Reference: wire.ServiceReference{
				Provider: "openabstractions.user-runtime", Capability: "abstraction.model", Contract: "abstraction.model/catalog@1", Scope: wire.ScopeLocal, Transport: resolution.LocalTransport, Endpoint: options.ModelEndpoint, Guarantees: []string{},
			}})
		}
	}
	if options.Router != nil {
		h.routerIndex = len(h.candidates)
		h.candidates = append(h.candidates, resolverhost.Candidate{Ready: h.router != nil, Reference: wire.ServiceReference{
			Provider: "openabstractions.user-runtime", Capability: "abstraction.router", Contract: "abstraction.router/router@1", Scope: wire.ScopeLocal, Transport: resolution.LocalTransport, Endpoint: options.RouterEndpoint, Guarantees: append([]string{}, options.RouterGuarantees...),
		}})
	}
	if options.ResourceTable != nil {
		h.resourceTableIndex = len(h.candidates)
		h.candidates = append(h.candidates, resolverhost.Candidate{Ready: h.resourceTable != nil, Reference: wire.ServiceReference{
			Provider: "openabstractions.user-runtime", Capability: "abstraction.resource", Contract: "abstraction.resource/table@1", Scope: wire.ScopeLocal, Transport: resolution.LocalTransport, Endpoint: options.ResourceTableEndpoint, Guarantees: []string{},
		}})
	}
	if options.ResourceLeases != nil {
		// Leases share the table's endpoint and its readiness lifetime: they
		// are the same service seen from the writing side.
		h.candidates = append(h.candidates, resolverhost.Candidate{Ready: h.resourceTable != nil, Reference: wire.ServiceReference{
			Provider: "openabstractions.user-runtime", Capability: "abstraction.resource", Contract: "abstraction.resource/leases@1", Scope: wire.ScopeLocal, Transport: resolution.LocalTransport, Endpoint: options.ResourceTableEndpoint, Guarantees: []string{},
		}})
	}
	if options.Storage != nil {
		h.storageIndex = len(h.candidates)
		h.candidates = append(h.candidates, resolverhost.Candidate{Ready: h.storage != nil, Reference: wire.ServiceReference{
			Provider: "openabstractions.user-runtime", Capability: "abstraction.storage", Contract: "abstraction.storage/content-reader@1", Scope: wire.ScopeLocal, Transport: resolution.LocalTransport, Endpoint: options.StorageEndpoint, Guarantees: []string{},
		}})
	}
	if options.StorageChangesPolicy != nil {
		// Change observation shares the storage endpoint and its readiness lifetime.
		h.candidates = append(h.candidates, resolverhost.Candidate{Ready: h.storage != nil && h.storage.ChangesAvailable(), Reference: wire.ServiceReference{
			Provider: "openabstractions.user-runtime", Capability: "abstraction.storage", Contract: "abstraction.storage/content-changes@1", Scope: wire.ScopeLocal, Transport: resolution.LocalTransport, Endpoint: options.StorageEndpoint, Guarantees: []string{},
		}})
	}
	if options.StorageInventoryPolicy != nil {
		// The composition shares the storage endpoint and its readiness lifetime.
		h.candidates = append(h.candidates, resolverhost.Candidate{Ready: h.storage != nil && h.storage.InventoryAvailable(), Reference: wire.ServiceReference{
			Provider: "openabstractions.user-runtime", Capability: "abstraction.storage", Contract: "abstraction.storage/inventory@1", Scope: wire.ScopeLocal, Transport: resolution.LocalTransport, Endpoint: options.StorageEndpoint, Guarantees: []string{},
		}})
	}
	if options.StorageOperatorPolicy != nil {
		h.candidates = append(h.candidates, resolverhost.Candidate{Ready: h.storage != nil && h.storage.InventoryAvailable(), Reference: wire.ServiceReference{
			Provider: "openabstractions.user-runtime", Capability: "abstraction.storage", Contract: "abstraction.storage/operator@1", Scope: wire.ScopeLocal, Transport: resolution.LocalTransport, Endpoint: options.StorageEndpoint, Guarantees: []string{},
		}})
	}
	if options.StorageRemoval != nil {
		for _, contract := range []string{"abstraction.storage/content-remover@1", "abstraction.storage/holds@1", "abstraction.storage/inventory-source@1"} {
			var guarantees []string
			if contract == "abstraction.storage/inventory-source@1" {
				guarantees = []string{storageservice.RemovalInventoryGuarantee}
			}
			h.candidates = append(h.candidates, resolverhost.Candidate{Ready: h.storage != nil, Reference: wire.ServiceReference{
				Provider: "openabstractions.user-runtime", Capability: "abstraction.storage", Contract: contract, Scope: wire.ScopeLocal,
				Transport: resolution.LocalTransport, Endpoint: options.StorageEndpoint, Guarantees: guarantees,
			}})
		}
	}
	if options.StorageWritePolicy != nil {
		// The writer shares the storage endpoint and its readiness lifetime.
		h.candidates = append(h.candidates, resolverhost.Candidate{Ready: h.storage != nil && h.storage.WriterAvailable(), Reference: wire.ServiceReference{
			Provider: "openabstractions.user-runtime", Capability: "abstraction.storage", Contract: "abstraction.storage/content-writer@1", Scope: wire.ScopeLocal, Transport: resolution.LocalTransport, Endpoint: options.StorageEndpoint, Guarantees: []string{},
		}})
	}
	if options.QuestionBook != nil {
		h.questionIndex = len(h.candidates)
		for _, contract := range []string{"abstraction.asks/application@1", "abstraction.asks/application@2"} {
			h.candidates = append(h.candidates, resolverhost.Candidate{Ready: h.questions != nil, Reference: wire.ServiceReference{
				Provider: "openabstractions.user-runtime", Capability: "abstraction.asks", Contract: contract, Scope: wire.ScopeLocal, Transport: resolution.LocalTransport, Endpoint: options.QuestionEndpoint, Guarantees: []string{},
			}})
		}
	}
	if options.QuestionOperator != nil {
		h.candidates = append(h.candidates, resolverhost.Candidate{Ready: h.questions != nil && h.questions.OperatorAvailable(), Reference: wire.ServiceReference{
			Provider: "openabstractions.user-runtime", Capability: "abstraction.asks", Contract: "abstraction.asks/operator@1", Scope: wire.ScopeLocal, Transport: resolution.LocalTransport, Endpoint: options.QuestionEndpoint, Guarantees: []string{},
		}})
	}
	if options.QuestionNotificationPolicy != nil {
		h.candidates = append(h.candidates, resolverhost.Candidate{Ready: h.questions != nil && h.notifications, Reference: wire.ServiceReference{Provider: "openabstractions.user-runtime", Capability: "abstraction.asks", Contract: "abstraction.asks/notification@1", Scope: wire.ScopeLocal, Transport: resolution.LocalTransport, Endpoint: options.QuestionEndpoint, Guarantees: []string{}}})
		if options.QuestionOperator != nil {
			h.candidates = append(h.candidates, resolverhost.Candidate{Ready: h.questions != nil && h.notifications && h.questions.OperatorAvailable(), Reference: wire.ServiceReference{Provider: "openabstractions.user-runtime", Capability: "abstraction.asks", Contract: "abstraction.asks/notification-operator@1", Scope: wire.ScopeLocal, Transport: resolution.LocalTransport, Endpoint: options.QuestionEndpoint, Guarantees: []string{}}})
		}
	}
	if options.QuestionPermissionPrepare != nil {
		h.candidates = append(h.candidates, resolverhost.Candidate{Ready: h.questions != nil, Reference: wire.ServiceReference{Provider: "openabstractions.user-runtime", Capability: "abstraction.asks", Contract: "abstraction.asks/permission@1", Scope: wire.ScopeLocal, Transport: resolution.LocalTransport, Endpoint: options.QuestionEndpoint, Guarantees: []string{}}})
	}
	if options.QuestionOperator != nil {
		// Retained typed occurrences remain readable/answerable while new
		// capability-owned admission is unavailable.
		h.candidates = append(h.candidates, resolverhost.Candidate{Ready: h.questions != nil && h.questions.OperatorAvailable(), Reference: wire.ServiceReference{Provider: "openabstractions.user-runtime", Capability: "abstraction.asks", Contract: "abstraction.asks/permission-operator@1", Scope: wire.ScopeLocal, Transport: resolution.LocalTransport, Endpoint: options.QuestionEndpoint, Guarantees: []string{}}})
	}
	if options.QuestionResponder != nil || options.QuestionChoiceResponder != nil || options.QuestionAnsweringRequest != nil {
		h.candidates = append(h.candidates, resolverhost.Candidate{Ready: h.questions != nil, Reference: wire.ServiceReference{
			Provider: "openabstractions.user-runtime", Capability: "abstraction.asks", Contract: "abstraction.asks/responder@1", Scope: wire.ScopeLocal, Transport: resolution.LocalTransport, Endpoint: options.QuestionEndpoint, Guarantees: []string{},
		}})
	}
	if options.QuestionResponderWait != nil {
		h.candidates = append(h.candidates, resolverhost.Candidate{Ready: h.questions != nil, Reference: wire.ServiceReference{
			Provider: "openabstractions.user-runtime", Capability: "abstraction.asks", Contract: "abstraction.asks/responder-wait@1",
			Scope: wire.ScopeLocal, Transport: resolution.LocalTransport, Endpoint: options.QuestionEndpoint, Guarantees: []string{},
		}})
	}
	// A decision point whose state cannot be read is not ready; Serve keeps
	// following the state (watchRightsState).
	rightsReady := h.rights != nil && rightsStateReads(context.Background(), options.RightsPolicy)
	if options.RightsPolicy != nil {
		h.rightsPolicy, h.rightsStatePath = options.RightsPolicy, options.RightsStatePath
		h.rightsIndex = len(h.candidates)
		h.candidates = append(h.candidates, resolverhost.Candidate{Ready: rightsReady, Reference: wire.ServiceReference{
			Provider: "openabstractions.user-runtime", Capability: "abstraction.rights", Contract: "abstraction.rights/authorization@1", Scope: wire.ScopeLocal, Transport: resolution.LocalTransport, Endpoint: options.RightsEndpoint, Guarantees: []string{},
		}})
	}
	if options.RightsOperator != nil {
		h.rightsOperatorIndex = len(h.candidates)
		h.candidates = append(h.candidates, resolverhost.Candidate{Ready: rightsReady && h.rights.OperatorAvailable(), Reference: wire.ServiceReference{
			Provider: "openabstractions.user-runtime", Capability: "abstraction.rights", Contract: "abstraction.rights/operator@1", Scope: wire.ScopeLocal, Transport: resolution.LocalTransport, Endpoint: options.RightsEndpoint, Guarantees: []string{},
		}})
	}
	h.addSelectorRightsCandidates(options, rightsReady)
	h.addCredentialCandidates(options)
	h.addInferenceCandidate(options)
	h.addRegistryCandidate(options)
	h.addLendingCandidate(options)
	h.addApplicationsCandidate(options)
	h.providers = options.Providers
	catalog, err := h.catalogue()
	if err != nil {
		h.Close()
		return nil, err
	}
	h.resolver, err = resolverhost.Listen(options.Endpoint, catalog, func(peer *identity.Peer, ref wire.ServiceReference) bool {
		if ref.Capability == "abstraction.job" && h.jobs != nil {
			_, err := h.jobs.authorize(peer)
			return err == nil
		}
		_, verdict := identity.AdmitOwner(peer, identity.Need{User: listen.Program.User}, owner.Uid)
		return verdict == identity.OwnerAdmitted
	})
	if err != nil {
		h.Close()
		return nil, err
	}
	h.resolver.OnError = options.OnError
	if h.providers != nil {
		if h.onError != nil {
			h.providerDiagnostics = &providerDiagnostics{ready: make(chan struct{}, 1)}
		}
		h.providers.Watch(h.refreshProviders)
	}
	if h.configObserverIndex >= 0 {
		h.config.OnObservationStopped = h.refreshConfigObservation
		h.config.PrepareObservation()
		h.refreshConfigObservation()
	}
	if h.rights != nil {
		h.rights.OnStopped = func() { h.stopped(h.rightsIndex, nil) }
	}
	if h.questions != nil {
		h.questions.OnStopped = func() { h.stopped(h.questionIndex, nil) }
	}
	if h.storage != nil {
		h.storage.OnStopped = func() { h.stopped(h.storageIndex, nil) }
	}
	if h.model != nil {
		h.model.OnStopped = func() { h.stopped(h.modelIndex, nil) }
	}
	if h.router != nil {
		h.router.OnStopped = func() { h.stopped(h.routerIndex, nil) }
	}
	if h.resourceTable != nil {
		h.resourceTable.OnStopped = func() { h.stopped(h.resourceTableIndex, nil) }
	}
	if l != nil {
		l.OnStopped = func() { h.stopped(0, nil) }
	}
	if c != nil {
		c.OnStopped = func() { h.stopped(1, nil) }
	}
	if h.jobs != nil {
		h.jobs.onStopped = func() { h.stopped(2, nil) }
	}
	startupErrors = append(startupErrors, h.startupErrors...)
	h.startupErrors = startupErrors
	if h.onError != nil {
		for _, err := range startupErrors {
			h.onError(err)
		}
	}
	return h, nil
}

func (h *Host) Close() error {
	h.closeOnce.Do(func() { h.closeErr = h.close() })
	return h.closeErr
}

func (h *Host) close() error {
	h.endLife()
	h.lifecycle.Lock()
	h.closed = true
	stopServices := h.stopServices
	stopProviders, providersDone := h.stopProviders, h.providersDone
	h.lifecycle.Unlock()

	if h.providerDiagnostics != nil {
		h.providerDiagnostics.seal()
	}
	var errs []error
	if h.resolver != nil {
		errs = append(errs, h.resolver.Close())
	}
	// The provider owner joins publication while its dependent services
	// still hold the registry, directory and routing state it reads.
	if stopProviders != nil {
		stopProviders()
	}
	if h.providers != nil {
		errs = append(errs, h.providers.Close())
	}
	if providersDone != nil {
		<-providersDone
	}
	if stopServices != nil {
		stopServices()
	}
	if h.logging != nil {
		errs = append(errs, h.logging.Close())
	}
	if h.config != nil {
		errs = append(errs, h.config.Close())
	}
	if h.jobs != nil {
		errs = append(errs, h.jobs.Close())
	}
	if h.model != nil {
		errs = append(errs, h.model.Close())
	}
	if h.router != nil {
		errs = append(errs, h.router.Close())
	}
	if h.resourceTable != nil {
		errs = append(errs, h.resourceTable.Close())
	}
	if h.storage != nil {
		errs = append(errs, h.storage.Close())
	}
	if h.questions != nil {
		errs = append(errs, h.questions.Close())
	}
	if h.rights != nil {
		errs = append(errs, h.rights.Close())
	}
	if h.credentials != nil {
		errs = append(errs, h.credentials.Close())
	}
	if h.inference != nil {
		errs = append(errs, h.inference.Close())
	}
	if h.applications != nil {
		errs = append(errs, h.applications.Close())
	}
	if h.registry != nil {
		errs = append(errs, h.registry.Close())
	}
	if h.lending != nil {
		errs = append(errs, h.lending.Close())
	}
	return errors.Join(errs...)
}

func (h *Host) stopped(index int, err error) {
	h.mu.Lock()
	// Contracts served by one endpoint share its readiness lifetime.
	endpoint := h.candidates[index].Reference.Endpoint
	for i := range h.candidates {
		if h.candidates[i].Reference.Endpoint == endpoint || index == h.inferenceIndex && h.candidates[i].Reference.Capability == "abstraction.inference" {
			h.candidates[i].Ready = false
		}
	}
	catalog, updateErr := h.catalogue()
	if updateErr == nil {
		updateErr = h.resolver.Update(catalog)
	}
	h.mu.Unlock()
	if h.onError != nil {
		if err != nil {
			h.onError(err)
		}
		if updateErr != nil {
			h.onError(updateErr)
		}
	}
}

// ConfigInvalidated exposes the local Config owner's notification generation
// to composed runtime workers. Config values still require a typed read.
func (h *Host) ConfigInvalidated() <-chan struct{} {
	if h.config == nil {
		return nil
	}
	return h.config.Invalidated()
}

func (h *Host) refreshConfigObservation() {
	h.mu.Lock()
	// Read live provider state while holding the catalog update lock. A failure
	// racing startup can never be overwritten by an earlier readiness snapshot.
	h.candidates[h.configObserverIndex].Ready = h.config.ObservationAvailable()
	for i := range h.candidates {
		if h.candidates[i].Reference.Contract == "abstraction.config/observer@2" {
			h.candidates[i].Ready = h.config.ObservationAvailable()
		}
	}
	catalog, err := h.catalogue()
	if err == nil {
		err = h.resolver.Update(catalog)
	}
	h.mu.Unlock()
	if err != nil && h.onError != nil {
		h.onError(err)
	}
}

// Serve isolates a stopped capability from the resolver and its sibling. It
// marks the stopped capability not_ready; activation/restart belongs to the host
// lifecycle and is deliberately not an unbounded retry loop here.
func (h *Host) Serve(caller context.Context) error {
	h.lifecycle.Lock()
	if h.started || h.closed {
		h.lifecycle.Unlock()
		return errors.New("runtime: host already served")
	}
	h.started = true
	lifetime := caller
	if h.providers != nil {
		if caller.Err() != nil {
			h.lifecycle.Unlock()
			h.Close()
			return nil
		}
		// Caller cancellation closes the resolver first. Dependent service
		// lifetimes end when the provider owner finishes Close and Serve.
		lifetime = context.WithoutCancel(caller)
	}
	ctx, cancel := context.WithCancel(lifetime)
	h.stopServices = cancel
	var workers sync.WaitGroup
	if h.credentials != nil {
		workers.Add(1)
		go func() { defer workers.Done(); h.stopped(h.credentialsIndex, h.credentials.Serve(ctx)) }()
	}
	if h.inference != nil {
		workers.Add(1)
		go func() { defer workers.Done(); h.stopped(h.inferenceIndex, h.inference.Serve(ctx)) }()
	}
	if h.applications != nil {
		workers.Add(1)
		go func() {
			defer workers.Done()
			err := h.applications.Serve(ctx)
			h.stopped(h.applicationsIndex, err)
			if h.applicationsV3Index >= 0 {
				h.stopped(h.applicationsV3Index, err)
			}
			if h.messagesIndex >= 0 {
				h.stopped(h.messagesIndex, err)
			}
		}()
	}
	if h.registry != nil {
		workers.Add(1)
		go func() { defer workers.Done(); h.stopped(h.registryIndex, h.registry.Serve(ctx)) }()
	}
	if h.lending != nil {
		workers.Add(1)
		go func() { defer workers.Done(); h.stopped(h.lendingIndex, h.lending.Serve(ctx)) }()
	}
	if h.providers != nil {
		providerCtx, stopProviders := context.WithCancel(ctx)
		providersDone := make(chan struct{})
		h.stopProviders, h.providersDone = stopProviders, providersDone
		workers.Add(1)
		go func() {
			defer workers.Done()
			err := h.providers.Serve(providerCtx)
			close(providersDone)
			if err != nil && h.onError != nil {
				h.onError(err)
			}
		}()
	}
	if h.rights != nil {
		workers.Add(2)
		go func() { defer workers.Done(); h.stopped(h.rightsIndex, h.rights.Serve(ctx)) }()
		go func() { defer workers.Done(); h.watchRightsState(ctx) }()
	}
	if h.questions != nil {
		workers.Add(1)
		go func() { defer workers.Done(); h.stopped(h.questionIndex, h.questions.Serve(ctx)) }()
		if h.notifications && h.jobs != nil {
			workers.Add(1)
			go func() { defer workers.Done(); h.postEndedOperations(ctx) }()
		}
	}
	if h.storage != nil {
		workers.Add(1)
		go func() { defer workers.Done(); h.stopped(h.storageIndex, h.storage.Serve(ctx)) }()
	}
	if h.model != nil {
		workers.Add(1)
		go func() { defer workers.Done(); h.stopped(h.modelIndex, h.model.Serve(ctx)) }()
	}
	if h.router != nil {
		workers.Add(1)
		go func() { defer workers.Done(); h.stopped(h.routerIndex, h.router.Serve(ctx)) }()
	}
	if h.resourceTable != nil {
		workers.Add(1)
		go func() { defer workers.Done(); h.stopped(h.resourceTableIndex, h.resourceTable.Serve(ctx)) }()
	}
	if h.logging != nil {
		workers.Add(1)
		go func() { defer workers.Done(); h.stopped(0, h.logging.Serve(ctx)) }()
	}
	if h.config != nil {
		workers.Add(1)
		go func() { defer workers.Done(); h.stopped(1, h.config.Serve(ctx)) }()
	}
	if h.jobs != nil {
		workers.Add(1)
		go func() { defer workers.Done(); h.stopped(2, h.jobs.Serve(ctx)) }()
	}
	h.lifecycle.Unlock()
	if h.providerDiagnostics != nil {
		return h.serveWithProviderDiagnostics(caller, &workers)
	}
	err := h.resolver.Serve(caller)
	h.Close()
	workers.Wait()
	return err
}
