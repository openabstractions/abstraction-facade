package grants

import (
	"strings"

	credentials "github.com/openabstractions/abstraction-credentials/go"
	host "github.com/openabstractions/abstraction-facade/go/runtime"
	rights "github.com/openabstractions/abstraction-rights/go"
	wire "github.com/openabstractions/abstraction-rights/go/abstraction/rights/api"
)

// The composition rows identify existing owning IDL operations and receiving
// boundaries. Reviewed inventory f279448463f91e92f06f00c184ebb7674bce88c4 is
// source evidence; resource owners still perform their actual domain checks.
// Legacy validators here check exact Rights grammar and preserve literal '*'.
func legacyResource(resource string) bool {
	return rights.ValidDecisionQuery("abstraction.rights/definition", resource)
}
func credentialResource(resource string) bool {
	_, ok := credentials.ParseResource(resource)
	return ok
}

// NotificationPostAction and NotificationPostResource are the rule that
// decides whether a program may post notifications; a person's block on it
// turns one program's notifications off (ASK-N1, ASK-N6).
const (
	NotificationPostAction   = "abstraction.asks/notification.post"
	NotificationPostResource = "account"
)

// ExclusiveActions are the actions of which at most one subject holds a
// permit on any one resource.
var ExclusiveActions = []string{ApplicationReceiveAction}

var permissionDefinitions = buildPermissionDefinitions()

const holdsSelfResourceProfile = "abstraction.storage/holds-self@1"

func buildPermissionDefinitions() *rights.DefinitionCatalog {
	definitions := []wire.PermissionDefinition{
		{Action: "abstraction.facade/remote.serve", OwnerContract: "abstraction.facade/endpoint@1",
			Operations: []string{"abstraction.facade/endpoint@1#Describe", "abstraction.router/router@1#Models", "abstraction.router/router@1#Hosts", "abstraction.inference/chat@1#Start", "abstraction.inference/chat@1#Observe", "abstraction.inference/chat@1#Cancel", "abstraction.inference/embed@1#Embed"}, ResourceProfile: rights.LegacyExactResourceProfile, ResourceType: "string (legacy exact resource)",
			EnforcedBy: []string{"abstraction.facade/endpoint@1"}, Disclosure: "Access services explicitly offered by the receiving runtime to a currently paired remote runtime. Each service retains its own resource permissions. This grant permits no listener configuration or startup.",
			Lifecycle: "One receiving account; the current paired runtime key and explicitly offered service set.", FirstUse: wire.PermissionFirstUseNone, Served: true},
		{Action: NotificationPostAction, OwnerContract: "abstraction.asks/notification@1",
			Operations: []string{"abstraction.asks/notification@1#Post", "abstraction.asks/notification-operator@1#Act"}, ResourceProfile: rights.LegacyExactResourceProfile, ResourceType: "string (legacy exact resource)",
			EnforcedBy: []string{"abstraction.asks/notification@1", "abstraction.asks/notification-operator@1"}, Disclosure: "Post the caller's own one-way notification with attributed text and up to two actions; an action records application intent only. A block also refuses actions on posted notifications.",
			Lifecycle: "Every notification of one program in the receiving account; within service rate and live bounds.", FirstUse: wire.PermissionFirstUseNone, Served: true},
		{Action: "abstraction.asks/question.answer", OwnerContract: "abstraction.asks/responder@1",
			Operations: []string{"abstraction.asks/responder@1#ListAnswerable", "abstraction.asks/responder@1#Answer", "abstraction.asks/responder@1#ListChoices", "abstraction.asks/responder@1#AnswerChoice", "abstraction.asks/responder@1#RequestAnswering", "abstraction.asks/responder@1#ListActionApprovals", "abstraction.asks/responder@1#AnswerActionApproval"}, ResourceProfile: rights.LegacyExactResourceProfile, ResourceType: "string (legacy exact resource)",
			EnforcedBy: []string{"abstraction.asks/responder@1"}, Disclosure: "List answerable; apply attributed allow/refusal under enrollment and renew expiry; paired allows atomic. List shared ordinary choices and record a shared option; audited, no OA permission effect. The enrollment on apps is asked at first use and answered by the person only.",
			Lifecycle: "apps = every current and later app in receiving account; routine admitted first-use requests and the options apps share in ordinary choices only. Stays until Stop.", FirstUse: wire.PermissionFirstUseExact, Served: true},
		{Action: "abstraction.asks/question.ask", OwnerContract: "abstraction.asks/application@1",
			Operations: []string{"abstraction.asks/application@1#Ask", "abstraction.asks/application@2#Ask", "abstraction.asks/application@2#ShareChoice", "abstraction.asks/application@2#AskActionApproval"}, ResourceProfile: rights.LegacyExactResourceProfile, ResourceType: "string (legacy exact resource)",
			EnforcedBy: []string{"abstraction.asks/application@1", "abstraction.asks/application@2"}, Disclosure: "Admit or replay caller-owned question; question admission itself grants no resource authority. Admit/replay choice; supplied option IDs confer no OA permission.",
			Lifecycle: "All catalogue questions; one receiving account. Ordinary app-owned intent; one receiving account.", FirstUse: wire.PermissionFirstUseNone, Served: true},
		{Action: "abstraction.config/user.replace", OwnerContract: "abstraction.config/editor@1",
			Operations: []string{"abstraction.config/editor@1#ReplaceUser", "abstraction.config/editor@2#ReplaceUser"}, ResourceProfile: rights.LegacyExactResourceProfile, ResourceType: "string (legacy exact resource)",
			EnforcedBy: []string{"abstraction.config/editor@1", "abstraction.config/editor@2"}, Disclosure: "Atomic user-settings replace.",
			Lifecycle: "All persisted user rung values in one replace.", FirstUse: wire.PermissionFirstUseNone, Served: true},
		{Action: host.ConfigKeyReadAction, OwnerContract: "abstraction.config/reader@2",
			Operations: []string{"abstraction.config/reader@2#Read", "abstraction.config/observer@2#Observe", "abstraction.config/observer@2#ObserveKeys"}, ResourceProfile: rights.LegacyExactResourceProfile, ResourceType: "string (exact catalogue key)",
			EnforcedBy: []string{"abstraction.config/reader@2", "abstraction.config/observer@2"}, Disclosure: "Read exact registered configuration keys as a native-proven designated provider. Settings carry no credentials; metadata grants no access.",
			Lifecycle: "One current kept provider declaration, native image and account; exact keys, removed with registration. Never a person prompt.", FirstUse: wire.PermissionFirstUseNone, Served: true},
		{Action: "abstraction.credentials/apply", OwnerContract: "abstraction.credentials/applier@1",
			Operations: []string{"abstraction.credentials/applier@1#Check", "abstraction.credentials/applier@1#Apply"}, ResourceProfile: credentials.NamedUseResourceProfile, ResourceType: "abstraction.credentials.api.CredentialResource",
			EnforcedBy: []string{"abstraction.credentials/applier@1"}, Disclosure: "Use a named credential for one request through a designated service to an explicitly registered host. Check reads no secret. Apply gives headers only to the designated service.",
			Lifecycle: "One account-owned credential name slot. The grant follows rotation with the current hosts/consumers. Deleting the secret removes the grant, and a later registration under that name starts with none. It grants no holder management and freezes no current restrictions.", FirstUse: wire.PermissionFirstUseExact, Served: true},
		{Action: "abstraction.credentials/holder.manage", OwnerContract: "abstraction.credentials/holder@1",
			Operations: []string{"abstraction.credentials/holder@1#Store", "abstraction.credentials/holder@1#Rotate", "abstraction.credentials/holder@1#Revoke"}, ResourceProfile: rights.LegacyExactResourceProfile, ResourceType: "string (legacy exact resource)",
			EnforcedBy: []string{"abstraction.credentials/holder@1"}, Disclosure: "Store/replace/destroy secure-store bytes; no bytes read back.",
			Lifecycle: "Full registration/rotation/revocation of account credentials, including future names.", FirstUse: wire.PermissionFirstUseNone, Served: true},
		{Action: "abstraction.credentials/holder.read", OwnerContract: "abstraction.credentials/holder@1",
			Operations: []string{"abstraction.credentials/holder@1#List", "abstraction.credentials/holder@1#Audit"}, ResourceProfile: rights.LegacyExactResourceProfile, ResourceType: "string (legacy exact resource)",
			EnforcedBy: []string{"abstraction.credentials/holder@1"}, Disclosure: "Enumerate metadata and audit; no secret bytes returned.",
			Lifecycle: "All receiving account credential metadata/audit; future registered names included.", FirstUse: wire.PermissionFirstUseNone, Served: true},
		{Action: "abstraction.download/operator.read", OwnerContract: "abstraction.download/operator@1",
			Operations: []string{"abstraction.download/operator@1#ListDownloads", "abstraction.download/operator@1#ReadDownloadDetails"}, ResourceProfile: rights.LegacyExactResourceProfile, ResourceType: "string (legacy exact resource)",
			EnforcedBy: []string{"abstraction.download/operator@1"}, Disclosure: "Read every app's downloads with the app that asked for each.",
			Lifecycle: "All programs' downloads in the receiving account; no host, locator, credential name or path.", FirstUse: wire.PermissionFirstUseNone, Served: true},
		{Action: "abstraction.download/schedule.raise", OwnerContract: "abstraction.download/operator@1",
			Operations: []string{"abstraction.download/operator@1#RaiseOperation"}, ResourceProfile: rights.LegacyExactResourceProfile, ResourceType: "string (legacy exact resource)",
			EnforcedBy: []string{"abstraction.download/operator@1"}, Disclosure: "Move any app's download ahead of other apps' as interactive.",
			Lifecycle: "Any download in the receiving account; a raise outlives a restart and cannot be lowered.", FirstUse: wire.PermissionFirstUseNone, Served: true},
		{Action: "abstraction.download/operation.restart", OwnerContract: "abstraction.download/operator@1",
			Operations: []string{"abstraction.download/operator@1#RestartOperation"}, ResourceProfile: rights.LegacyExactResourceProfile, ResourceType: "string (legacy exact resource)",
			EnforcedBy: []string{"abstraction.download/operator@1"}, Disclosure: "Start any app's cancelled or failed download again from the bytes it kept.",
			Lifecycle: "Any ended download in the receiving account; the new download belongs to the app whose download it was.", FirstUse: wire.PermissionFirstUseExact, Served: true},
		{Action: "abstraction.download/partial.delete", OwnerContract: "abstraction.download/operator@1",
			Operations: []string{"abstraction.download/operator@1#DeletePartial"}, ResourceProfile: rights.LegacyExactResourceProfile, ResourceType: "string (legacy exact resource)",
			EnforcedBy: []string{"abstraction.download/operator@1"}, Disclosure: "Delete the bytes any app's ended download kept in OpenAbstractions' work folder.",
			Lifecycle: "Any ended download in the receiving account; the record stays and the app's own files are untouched.", FirstUse: wire.PermissionFirstUseNone, Served: true},
		{Action: "abstraction.facade/application.activate", OwnerContract: "abstraction.facade/applications@2",
			Operations: []string{"abstraction.facade/applications@2#Activate"}, ResourceProfile: rights.LegacyExactResourceProfile, ResourceType: "string (legacy exact resource)",
			EnforcedBy: []string{"abstraction.facade/applications@2"}, Disclosure: "Bring up registered app and report readiness.",
			Lifecycle: "One registered app; activation command comes from trusted descriptor.", FirstUse: wire.PermissionFirstUseNone, Served: true},
		{Action: "abstraction.facade/application.announce", OwnerContract: "abstraction.facade/applications@2",
			Operations: []string{"abstraction.facade/applications@2#Announce", "abstraction.facade/applications@2#Withdraw", "abstraction.facade/applications@3#DeclareLocalHost"}, ResourceProfile: rights.LegacyExactResourceProfile, ResourceType: "string (legacy exact resource)",
			EnforcedBy: []string{"abstraction.facade/applications@2", "abstraction.facade/applications@3"}, Disclosure: "Publish/withdraw app presence.",
			Lifecycle: "One registered application, own executable/session/presence.", FirstUse: wire.PermissionFirstUseNone, Served: true},
		{Action: "abstraction.facade/application.manage", OwnerContract: "abstraction.facade/applications@2",
			Operations: []string{"abstraction.facade/applications@2#Register", "abstraction.facade/applications@2#Remove", "abstraction.facade/applications@3#SetActivation"}, ResourceProfile: rights.LegacyExactResourceProfile, ResourceType: "string (legacy exact resource)",
			EnforcedBy: []string{"abstraction.facade/applications@2"}, Disclosure: "Register/remove application activation descriptor.",
			Lifecycle: "Whole experimental applications directory.", FirstUse: wire.PermissionFirstUseNone, Served: true},
		{Action: ApplicationMessageStartAction, OwnerContract: "abstraction.facade/messages@1",
			Operations: []string{"abstraction.facade/messages@1#Send"}, ResourceProfile: rights.LegacyExactResourceProfile, ResourceType: "string (exact approved direction, recipe and consent sentence)",
			EnforcedBy: []string{"abstraction.facade/messages@1"}, Disclosure: "Ask this registered receiver to read any of your conversations with it and work in them with the tools and access they have, also while you are away. Only you can allow this direction.",
			Lifecycle: "One native sender, or one paired computer by its pinned key, to one receiver image, enrollment and approved recipe; covers the receiver's existing conversations and its own OA conversation. A permit granted under an earlier sentence is asked again. One receiver start per hour; each attempt consumes the pair budget.", FirstUse: wire.PermissionFirstUseExact, Served: true},
		{Action: ApplicationMessageFullToolsAction, OwnerContract: "abstraction.facade/messages@1",
			Operations: []string{"abstraction.facade/messages@1#Wait"}, ResourceProfile: rights.LegacyExactResourceProfile, ResourceType: "string (exact app:<sending agent>/chat/<sender chat>, or app:<sending agent> for every chat)",
			EnforcedBy: []string{"abstraction.facade/messages@1"}, Disclosure: "Work with all of this app's tools on tasks from the named agent's chat, also while you are away. Without it such a turn may only read and reply.",
			Lifecycle: "One receiving app and one sending agent's chat, asked at first use and answered only by the person; every chat of a sender is set on the Panel's Permissions page. It lasts until the person turns it off or either app is removed.", FirstUse: wire.PermissionFirstUseExact, Served: true},
		{Action: ApplicationMessageInterruptAction, OwnerContract: "abstraction.facade/messages@1",
			Operations: []string{"abstraction.facade/messages@1#InterruptTurn"}, ResourceProfile: rights.LegacyExactResourceProfile, ResourceType: "string (exact app:<receiving agent>)",
			EnforcedBy: []string{"abstraction.facade/messages@1"}, Disclosure: "End the named agent's running step with an urgent message, so that it reads the message next. What the step wrote stays.",
			Lifecycle: "One sending app and one receiving agent, set only by the person on the receiving app's page in the Panel; never asked. It lasts until the person turns it off or either app is removed.", FirstUse: wire.PermissionFirstUseNone, Served: true},
		{Action: ApplicationMessageRetainAction, OwnerContract: "abstraction.facade/box-chats@1",
			Operations:      []string{"abstraction.facade/box-chats@1#Open", "abstraction.facade/box-chats@1#RetainChats"},
			ResourceProfile: rights.LegacyExactResourceProfile, ResourceType: "string (own exact app:<boxed app>)",
			EnforcedBy: []string{"abstraction.facade/box-chats@1"}, Disclosure: "Keep the box's own chats reachable for queued messages.",
			Lifecycle: "The verified box can update its own roster. A complete set retires absent rows. A retained row holds an address for queued messages.",
			FirstUse:  wire.PermissionFirstUseNone, Served: true},
		{Action: ApplicationMessageAction, OwnerContract: "abstraction.facade/messages@1",
			Operations: []string{"abstraction.facade/messages@1#Send"}, ResourceProfile: rights.LegacyExactResourceProfile, ResourceType: "string (exact app:<registered-agent>)",
			EnforcedBy: []string{"abstraction.facade/messages@1"}, Disclosure: "Send messages to the named agent, which receives them as tasks in its own chat and can act on them, also while you are away.",
			Lifecycle: "One exact sender program to one registered kept receiver; person-only consent. No account-wide default. Revocation ends delivery and refuses queued messages. Messages grant no rights and answer no questions.", FirstUse: wire.PermissionFirstUseExact, Served: true},
		{Action: ApplicationReceiveAction, OwnerContract: "abstraction.facade/applications@2",
			Operations: []string{"abstraction.facade/applications@2#Register", "abstraction.facade/applications@3#Register"}, ResourceProfile: rights.LegacyExactResourceProfile, ResourceType: "string (exact app:<name>)",
			EnforcedBy: []string{"abstraction.facade/applications@2", "abstraction.facade/applications@3"}, Disclosure: "Receive messages that other apps send to the named address. Only one app holds a name.",
			Lifecycle: "One program and one exact name in the receiving account. It stays until the person removes it or the app is uninstalled; an unsigned app's new file asks again.", FirstUse: wire.PermissionFirstUseExact, Served: true},
		{Action: "abstraction.facade/application.read", OwnerContract: "abstraction.facade/applications@2",
			Operations: []string{"abstraction.facade/applications@2#Observe", "abstraction.facade/applications@3#ObserveLocalHost"}, ResourceProfile: rights.LegacyExactResourceProfile, ResourceType: "string (legacy exact resource)",
			EnforcedBy: []string{"abstraction.facade/applications@2", "abstraction.facade/applications@3"}, Disclosure: "Read filtered directory/presence.",
			Lifecycle: "One app per current filtering check; account directory response includes permitted apps.", FirstUse: wire.PermissionFirstUseNone, Served: true},
		{Action: "abstraction.facade/application.register_self", OwnerContract: "abstraction.facade/applications@2",
			Operations: []string{"abstraction.facade/applications@2#Register"}, ResourceProfile: rights.LegacyExactResourceProfile, ResourceType: "string (legacy exact resource)",
			EnforcedBy: []string{"abstraction.facade/applications@2"}, Disclosure: "Register the caller's own application descriptor; the registered program receives no read, announce or activation permission from it.",
			Lifecycle: "One account; the caller's own program only. The account-wide register default permits it unless the program's own rule or the switch refuses (rights RIGHTS-R22).", FirstUse: wire.PermissionFirstUseNone, Served: true},
		{Action: "abstraction.facade/provider.manage", OwnerContract: "abstraction.facade/registry@1",
			Operations: []string{"abstraction.facade/registry@1#Declarations", "abstraction.facade/registry@1#Declare", "abstraction.facade/registry@1#Withdraw", "abstraction.facade/registry@1#Observe", "abstraction.facade/registry@2#Declarations", "abstraction.facade/registry@2#Declare", "abstraction.facade/registry@2#Withdraw", "abstraction.facade/registry@2#Observe", "abstraction.facade/registry@2#DeclarationsPinned", "abstraction.facade/registry@2#DeclarePinned", "abstraction.facade/registry@2#ReplacePinned", "abstraction.facade/registry@2#ObservePinned"}, ResourceProfile: rights.LegacyExactResourceProfile, ResourceType: "string (legacy exact resource)",
			EnforcedBy: []string{"abstraction.facade/registry@1", "abstraction.facade/registry@2"}, Disclosure: "List/edit/withdraw provider declaration; trusted add can assign provider hold/inventory.provide and operator complete rights.",
			Lifecycle: "All provider/program declarations in receiving account, including future providers.", FirstUse: wire.PermissionFirstUseNone, Served: true},
		{Action: "abstraction.inference/audit.read", OwnerContract: "abstraction.inference/operator@1",
			Operations: []string{"abstraction.inference/operator@1#Audit", "abstraction.inference/operator@1#ObserveOperator"}, ResourceProfile: rights.LegacyExactResourceProfile, ResourceType: "string (legacy exact resource)",
			EnforcedBy: []string{"abstraction.inference/operator@1"}, Disclosure: "Read retained audit.",
			Lifecycle: "All receiving account inference audit records.", FirstUse: wire.PermissionFirstUseNone, Served: true},
		{Action: "abstraction.inference/complete", OwnerContract: "abstraction.inference/chat@1",
			Operations: []string{"abstraction.inference/chat@1#Start", "abstraction.inference/chat@2#Start", "abstraction.inference/preload@1#Preload", "abstraction.inference/embed@1#Embed", "abstraction.inference/transcription@1#Start", "abstraction.inference/speech@1#Start", "abstraction.inference/live@1#Start", "abstraction.inference/image@1#Start", "abstraction.inference/image@2#Start", "abstraction.inference/video@1#Start"}, ResourceProfile: rights.LegacyExactResourceProfile, ResourceType: "string (legacy exact resource)",
			EnforcedBy: []string{"abstraction.inference/chat@1", "abstraction.inference/chat@2", "abstraction.inference/embed@1", "abstraction.inference/preload@1", "abstraction.inference/transcription@1", "abstraction.inference/speech@1", "abstraction.inference/live@1", "abstraction.inference/image@1", "abstraction.inference/image@2", "abstraction.inference/video@1"}, Disclosure: "Start model call/preload/embed/video; pin accepted provider and attribution.",
			Lifecycle: "One model server, all supported models/modalities; excludes different hosts.", FirstUse: wire.PermissionFirstUseExact, Served: true},
		{Action: "abstraction.inference/host.manage", OwnerContract: "abstraction.inference/operator@1",
			Operations: []string{"abstraction.inference/operator@1#Hosts", "abstraction.inference/operator@1#AddHost", "abstraction.inference/operator@1#RemoveHost", "abstraction.inference/operator@1#Gateway", "abstraction.inference/operator@1#SetGateway", "abstraction.inference/operator@1#Ollama", "abstraction.inference/operator@1#SetOllama", "abstraction.inference/operator@1#ObserveOperator"}, ResourceProfile: rights.LegacyExactResourceProfile, ResourceType: "string (legacy exact resource)",
			EnforcedBy: []string{"abstraction.inference/operator@1"}, Disclosure: "Read/edit server registrations and gateway; host edits write limited operator/provider permits.",
			Lifecycle: "Full model server list/config and loopback gateway settings in receiving account.", FirstUse: wire.PermissionFirstUseNone, Served: true},
		{Action: "abstraction.inference/key.issue", OwnerContract: "abstraction.inference/operator@1",
			Operations: []string{"abstraction.inference/operator@1#Keys", "abstraction.inference/operator@1#IssueKey", "abstraction.inference/operator@1#RevokeKey", "abstraction.inference/operator@1#ObserveOperator"}, ResourceProfile: rights.LegacyExactResourceProfile, ResourceType: "string (legacy exact resource)",
			EnforcedBy: []string{"abstraction.inference/operator@1"}, Disclosure: "Mint/revoke per-program gateway key; key alone grants no completion authority.",
			Lifecycle: "All program gateway keys in receiving account.", FirstUse: wire.PermissionFirstUseNone, Served: true},
		{Action: "abstraction.inference/selection.manage", OwnerContract: "abstraction.inference/selection-operator@2",
			Operations: []string{"abstraction.inference/selection-operator@2#Read", "abstraction.inference/selection-operator@2#Put", "abstraction.inference/selection-operator@2#DeletePolicy"}, ResourceProfile: rights.LegacyExactResourceProfile, ResourceType: "string (legacy exact resource)",
			EnforcedBy: []string{"abstraction.inference/selection-operator@2"}, Disclosure: "Read/write/delete named selection policy.",
			Lifecycle: "Own program's named policies in the receiving account; future policy names included.", FirstUse: wire.PermissionFirstUseNone, Served: true},
		{Action: "abstraction.inference/selection.manage_for", OwnerContract: "abstraction.inference/selection-operator@2",
			Operations: []string{"abstraction.inference/selection-operator@2#Read", "abstraction.inference/selection-operator@2#Put", "abstraction.inference/selection-operator@2#DeletePolicy", "abstraction.inference/selection-operator@2#ReadAccountDefault", "abstraction.inference/selection-operator@2#PutAccountDefault", "abstraction.inference/selection-operator@2#DeleteAccountDefault"}, ResourceProfile: rights.LegacyExactResourceProfile, ResourceType: "string (legacy exact resource)",
			EnforcedBy: []string{"abstraction.inference/selection-operator@2"}, Disclosure: "Read/write/delete another program's named selection policy and account defaults.",
			Lifecycle: "Any target program's named policies and account defaults within the receiving account; future policy names included.", FirstUse: wire.PermissionFirstUseNone, Served: true},
		{Action: "abstraction.job/acceptance.cancel", OwnerContract: "abstraction.job/operator@1",
			Operations: []string{"abstraction.job/operator@1#CancelOperation", "abstraction.job/operator@1#PauseOperation", "abstraction.job/operator@1#ResumeOperation"}, ResourceProfile: rights.LegacyExactResourceProfile, ResourceType: "string (legacy exact resource)",
			EnforcedBy: []string{"abstraction.job/operator@1"}, Disclosure: "Request cross-program cancellation, pause or resume.",
			Lifecycle: "Any operation in receiving account.", FirstUse: wire.PermissionFirstUseNone, Served: true},
		{Action: "abstraction.job/acceptance.submit", OwnerContract: "abstraction.job/acceptance@1",
			Operations: []string{"abstraction.job/acceptance@1#Submit"}, ResourceProfile: rights.LegacyExactResourceProfile, ResourceType: "string (legacy exact resource)",
			EnforcedBy: []string{"abstraction.job/acceptance@1"}, Disclosure: "Accept durable work once; no automatic retry creates fresh work.",
			Lifecycle: "One valid job kind OR every kind, including future kind names; deny on either overrides permit. First-use asks only for job:<kind>; the contract-wide acceptance check stays quiet.", FirstUse: wire.PermissionFirstUseExact, Served: true},
		{Action: "abstraction.job/inventory.read", OwnerContract: "abstraction.job/operator@1",
			Operations: []string{"abstraction.job/operator@1#ListAccountWork", "abstraction.job/operator@1#ListAccountUnits", "abstraction.job/operator@1#ReadAccountUnit", "abstraction.job/operator@1#ObserveAccountInventory"}, ResourceProfile: rights.LegacyExactResourceProfile, ResourceType: "string (legacy exact resource)",
			EnforcedBy: []string{"abstraction.job/operator@1"}, Disclosure: "Read cross-program work records.",
			Lifecycle: "All programs durable work in receiving account.", FirstUse: wire.PermissionFirstUseNone, Served: true},
		{Action: "abstraction.logging/history.read", OwnerContract: "abstraction.logging/reader@1",
			Operations: []string{"abstraction.logging/reader@1#Read", "abstraction.logging/reader@1#Usage", "abstraction.logging/observer@1#Observe", "abstraction.logging/source-reader@1#Sources", "abstraction.logging/source-reader@1#Read", "abstraction.logging/source-reader@1#StartAtEnd"}, ResourceProfile: rights.LegacyExactResourceProfile, ResourceType: "string (legacy exact resource)",
			EnforcedBy: []string{"abstraction.logging/reader@1", "abstraction.logging/observer@1", "abstraction.logging/source-reader@1"}, Disclosure: "Read or long-poll retained account history. Sources checks each source right before probe; Read/StartAtEnd recheck and invoke native source read.",
			Lifecycle: "All retained OA events of receiving account; future writing apps included. One whole native log source; no provider/program/time-window right.", FirstUse: wire.PermissionFirstUseNone, Served: true},
		{Action: "abstraction.model/lookup", OwnerContract: "abstraction.model/resolver@1",
			Operations: []string{"abstraction.model/resolver@1#Resolve"}, ResourceProfile: rights.LegacyExactResourceProfile, ResourceType: "string (legacy exact resource)",
			EnforcedBy: []string{"abstraction.model/resolver@1"}, Disclosure: "Resolve portable requests/descriptor manifest. The model manifest@1 profile is defined and unserved.",
			Lifecycle: "All model lookups in one registry; network reach can occur; manifest moves no content bytes.", FirstUse: wire.PermissionFirstUseExact, Served: true},
		{Action: "abstraction.resource/hold", OwnerContract: "abstraction.resource/leases@1",
			Operations: []string{"abstraction.resource/leases@1#Acquire", "abstraction.resource/leases@1#AcquireFree"}, ResourceProfile: rights.LegacyExactResourceProfile, ResourceType: "string (legacy exact resource)",
			EnforcedBy: []string{"abstraction.resource/leases@1"}, Disclosure: "Reserve lease; may ask holders to yield; wake inhibitor subject to platform.",
			Lifecycle: "One scarce resource; asking an app's lease back is separately service-authorized.", FirstUse: wire.PermissionFirstUseNone, Served: true},
		{Action: "abstraction.resource/lend", OwnerContract: "abstraction.resource/leases@1",
			Operations: []string{"abstraction.resource/leases@1#AddBorrower", "abstraction.resource/leases@1#RemoveBorrower", "abstraction.resource/leases@1#YieldBorrowers"}, ResourceProfile: rights.LegacyExactResourceProfile, ResourceType: "string (legacy exact resource)",
			EnforcedBy: []string{"abstraction.resource/leases@1"}, Disclosure: "Group other leases of the caller's account under the caller's own lease on this resource: they are asked to yield before it, are credited imported memory once, and can be asked to yield together.",
			Lifecycle: "One scarce resource; the caller's own holding leases only (RES-L11). Granted by the runtime to model residency on the resources its declaration names.", FirstUse: wire.PermissionFirstUseNone, Served: true},
		{Action: "abstraction.resource/table.read", OwnerContract: "abstraction.resource/table@1",
			Operations: []string{"abstraction.resource/table@1#Holders"}, ResourceProfile: rights.LegacyExactResourceProfile, ResourceType: "string (legacy exact resource)",
			EnforcedBy: []string{"abstraction.resource/table@1"}, Disclosure: "Read other programs' holder rows under the account-scoped table right.",
			Lifecycle: "One receiving account. Public capacities and own holder rows remain available without this right.", FirstUse: wire.PermissionFirstUseNone, Served: true},
		{Action: "abstraction.resource/yield", OwnerContract: "abstraction.resource/leases@1",
			Operations: []string{"abstraction.resource/leases@1#Acquire"}, ResourceProfile: rights.LegacyExactResourceProfile, ResourceType: "string (legacy exact resource)",
			EnforcedBy: []string{}, Disclosure: "No longer decided: the newest request gets the memory. Stored rules stay and have no effect.",
			Lifecycle: "One app's program as its lease names it. Nothing decides it; the runtime logs a stored rule once.", FirstUse: wire.PermissionFirstUseNone, Served: false},
		{Action: "abstraction.router/inventory.read", OwnerContract: "abstraction.router/router@1",
			Operations: []string{"abstraction.router/router@1#Models", "abstraction.router/router@1#Hosts", "abstraction.router/router@1#ObserveHosts", "abstraction.router/router@1#Offer", "abstraction.router/router@1#ObserveOffer", "abstraction.model/catalog@1#Fit", "abstraction.model/catalog@1#FitRecipes"}, ResourceProfile: rights.LegacyExactResourceProfile, ResourceType: "string (legacy exact resource)",
			EnforcedBy: []string{"abstraction.router/router@1", "abstraction.model/catalog@1"}, Disclosure: "Read inventory/offer candidates; no loading/unloading. Fit ranks the model catalogue against what runtimes serve and whether this computer holds each recipe's files; no download or selection.",
			Lifecycle: "Account-wide models/servers, credential names, routing observations. First use asks the person: an app that lists models has no other path (default-policy D5).", FirstUse: wire.PermissionFirstUseExact, Served: true},
		{Action: "abstraction.router/route", OwnerContract: "abstraction.router/router@1",
			Operations: []string{"abstraction.router/router@1#Pick"}, ResourceProfile: rights.LegacyExactResourceProfile, ResourceType: "string (legacy exact resource)",
			EnforcedBy: []string{"abstraction.router/router@1"}, Disclosure: "Select server; no execution by router.",
			Lifecycle: "Routing across all models/servers; actual inference needs complete per selected host.", FirstUse: wire.PermissionFirstUseNone, Served: true},
		{Action: "abstraction.router/resident.load", OwnerContract: "abstraction.router/residents@1",
			Operations: []string{"abstraction.router/residents@1#Load"}, ResourceProfile: rights.LegacyExactResourceProfile, ResourceType: "string (abstraction.router/residents@1)",
			EnforcedBy: []string{"abstraction.router/residents@1"}, Disclosure: "Load a model on any model server on this computer ahead of its first request; admitted as a request would be (ROUTE-R1).",
			Lifecycle: "Every model server on this computer; names no host. Operator programs but the question presenter hold it by installation; another app is asked at need and the answer persists (ROUTE-R4).", FirstUse: wire.PermissionFirstUseExact, Served: true},
		{Action: "abstraction.router/resident.unload", OwnerContract: "abstraction.router/residents@1",
			Operations: []string{"abstraction.router/residents@1#Unload"}, ResourceProfile: rights.LegacyExactResourceProfile, ResourceType: "string (abstraction.router/residents@1)",
			EnforcedBy: []string{"abstraction.router/residents@1"}, Disclosure: "Free the memory a model holds on any model server on this computer; a running call ends first and the model loads again at its next request. Past the person's keep switch only the person acts (ROUTE-R1, ROUTE-R2).",
			Lifecycle: "Every model server on this computer; names no host. Operator programs but the question presenter hold it by installation; another app is asked at need and the answer persists (ROUTE-R4).", FirstUse: wire.PermissionFirstUseExact, Served: true},
		{Action: "abstraction.storage/borrow", OwnerContract: "abstraction.storage/loan@1",
			Operations: []string{"abstraction.storage/loan@1#Borrow"}, ResourceProfile: rights.LegacyExactResourceProfile, ResourceType: "string (model:<storage manifest id>)",
			EnforcedBy: []string{"abstraction.storage/loan@1"}, Disclosure: "Borrow a model's memory for an engine the caller launches: read-only handles in the caller's process, never a path. Return and Loans reach the caller's own loans only.",
			Lifecycle: "One model by manifest id; granted to the engine-provider programs the installation registers (architect rulings 2026-11-23, A7). An application never borrows.", FirstUse: wire.PermissionFirstUseNone, Served: true},
		{Action: "abstraction.storage/content.observe", OwnerContract: "abstraction.storage/content-changes@1",
			Operations: []string{"abstraction.storage/content-changes@1#Observe", "abstraction.storage/content-changes@1#List"}, ResourceProfile: rights.LegacyExactResourceProfile, ResourceType: "string (legacy exact resource)",
			EnforcedBy: []string{"abstraction.storage/content-changes@1"}, Disclosure: "Read/list changes only for readable digests.",
			Lifecycle: "Account store changes, filtered by content.read per digest.", FirstUse: wire.PermissionFirstUseNone, Served: true},
		{Action: "abstraction.storage/content.read", OwnerContract: "abstraction.storage/content-reader@1",
			Operations: []string{"abstraction.storage/content-reader@1#Open", "abstraction.storage/content-reader@1#Read", "abstraction.storage/content-reader@1#Missing", "abstraction.storage/inventory@1#List", "abstraction.storage/inventory@1#ListStore", "abstraction.storage/inventory@1#Holders", "abstraction.storage/inventory@1#Unheld", "abstraction.storage/inventory@1#Find"}, ResourceProfile: rights.LegacyExactResourceProfile, ResourceType: "string (legacy exact resource)",
			EnforcedBy: []string{"abstraction.storage/content-reader@1", "abstraction.storage/inventory@1"}, Disclosure: "Open/read verified-by-consumer content through bounded chunks. Missing answers which readable digests the store lacks. List/find/holders/unheld composed inventory.",
			Lifecycle: "Exact digest OR caller-owned published profile bytes. Composed stores/files/holders; content.read filters objects/manifests. ListStore limits data source selection, not authority.", FirstUse: wire.PermissionFirstUseNone, Served: true},
		{Action: "abstraction.storage/content.remove", OwnerContract: "abstraction.storage/content-remover@1",
			Operations: []string{"abstraction.storage/content-remover@1#Remove"}, ResourceProfile: rights.LegacyExactResourceProfile, ResourceType: "string (legacy exact resource)",
			EnforcedBy: []string{"abstraction.storage/content-remover@1"}, Disclosure: "Remove verified unheld content and OA's model files through the Panel operator.",
			Lifecycle: "A bound Panel operator requires the exact account right, which its first removal asks for once, and confirmed removal; a store's own rule refuses only when denied. Held or in-use content is refused.", FirstUse: wire.PermissionFirstUseExact, Served: true},
		{Action: "abstraction.storage/content.write", OwnerContract: "abstraction.storage/content-writer@1",
			Operations: []string{"abstraction.storage/content-writer@1#Begin", "abstraction.storage/content-writer@1#Append", "abstraction.storage/content-writer@1#Commit"}, ResourceProfile: rights.LegacyExactResourceProfile, ResourceType: "string (legacy exact resource)",
			EnforcedBy: []string{"abstraction.storage/content-writer@1"}, Disclosure: "Begin/append/commit verified bytes; Abort cleans caller upload.",
			Lifecycle: "One upload or typed profile; write right supplies no unrelated read permission.", FirstUse: wire.PermissionFirstUseConsumingPaired, Served: true},
		{Action: "abstraction.storage/holds.manage", OwnerContract: "abstraction.storage/holds@1",
			Operations: []string{"abstraction.storage/holds@1#Hold", "abstraction.storage/holds@1#Release", "abstraction.storage/holds@1#Renew"}, ResourceProfile: holdsSelfResourceProfile, ResourceType: "string (literal self)",
			EnforcedBy: []string{"abstraction.storage/holds@1"}, Disclosure: "Declare, release or renew the authenticated bound program's own holds in the owner account.",
			Lifecycle: "Only the literal resource self. The contract permits the bound program by default and honors explicit refusal. A hold does not confer cross-program authority.", FirstUse: wire.PermissionFirstUseNone, Served: true},
		{Action: "abstraction.storage/inventory.provide", OwnerContract: "abstraction.storage/inventory-source@1",
			Operations: []string{"abstraction.storage/inventory-source@1#Describe", "abstraction.storage/inventory-source@1#Snapshot", "abstraction.storage/inventory-source@1#Observe", "abstraction.storage/inventory-source@1#Verify", "abstraction.storage/inventory-source@1#Remove"}, ResourceProfile: rights.LegacyExactResourceProfile, ResourceType: "string (legacy exact resource)",
			EnforcedBy: []string{"abstraction.storage/inventory-source@1"}, Disclosure: "Describe/snapshot/observe/verify/remove source index/files under owned provider contract.",
			Lifecycle: "Provider-owned declared store; trusted runtime peer, no arbitrary app peer.", FirstUse: wire.PermissionFirstUseNone, Served: true},
		{Action: "abstraction.storage/inventory.read", OwnerContract: "abstraction.storage/inventory@1",
			Operations: []string{"abstraction.storage/inventory@1#List", "abstraction.storage/inventory@1#ListStore", "abstraction.storage/inventory@1#Holders", "abstraction.storage/inventory@1#Unheld", "abstraction.storage/inventory@1#Find"}, ResourceProfile: rights.LegacyExactResourceProfile, ResourceType: "string (legacy exact resource)",
			EnforcedBy: []string{"abstraction.storage/inventory@1"}, Disclosure: "List/find/holders/unheld composed inventory.",
			Lifecycle: "Composed stores/files/holders; content.read filters objects/manifests. ListStore limits data source selection, not authority.", FirstUse: wire.PermissionFirstUseNone, Served: true},
		{Action: "abstraction.storage/operator.read", OwnerContract: "abstraction.storage/operator@1",
			Operations: []string{"abstraction.storage/operator@1#List", "abstraction.storage/operator@1#ListStore", "abstraction.storage/operator@1#Holders", "abstraction.storage/operator@1#Unheld", "abstraction.storage/operator@1#Find"}, ResourceProfile: rights.LegacyExactResourceProfile, ResourceType: "string (legacy exact resource)",
			EnforcedBy: []string{"abstraction.storage/operator@1"}, Disclosure: "List every composed inventory record with no digest filter; no content bytes.",
			Lifecycle: "Composed stores/files/holders of the receiving account; content.read still decides every byte read.", FirstUse: wire.PermissionFirstUseNone, Served: true},
		{Action: "abstraction.storage/lend", OwnerContract: "abstraction.storage/lend@1",
			Operations: []string{"abstraction.storage/lend@1#Lend", "abstraction.storage/lend@1#Unlend", "abstraction.storage/lend@1#Lends"}, ResourceProfile: rights.LegacyExactResourceProfile, ResourceType: "string (legacy exact resource)",
			EnforcedBy: []string{"abstraction.storage/lend@1"}, Disclosure: "Lend/unlend authorized model link/copy; observe filtered lend ledger.",
			Lifecycle: "One engine; all existing lends to that engine; Lends returns permitted engines only.", FirstUse: wire.PermissionFirstUseExact, Served: true},
	}
	definitions = append(definitions, applicationPermissionDefinitions()...)
	catalogue, err := rights.NewDefinitionCatalog(definitions, map[string]func(string) bool{
		rights.LegacyExactResourceProfile:   legacyResource,
		credentials.NamedUseResourceProfile: credentialResource,
		holdsSelfResourceProfile:            func(resource string) bool { return resource == "self" },
	}, rights.WithExclusiveActions(ExclusiveActions...))
	if err != nil {
		panic(err)
	}
	return catalogue
}

// PermissionDefinitions returns immutable metadata copies for shared explanation.
func PermissionDefinitions() []wire.PermissionDefinition {
	rows := permissionDefinitions.Definitions()
	for _, d := range savedSecretDefinitions(false) {
		if d.Definition.Action != credentials.ActionApply {
			rows = append(rows, d.Definition)
		}
	}
	return rows
}
func PermissionDefinition(action string) (wire.PermissionDefinition, bool) {
	if d, ok := permissionDefinitions.Lookup(action); ok {
		return d, true
	}
	for _, d := range savedSecretDefinitions(false) {
		if d.Definition.Action == action {
			return d.Definition, true
		}
	}
	return wire.PermissionDefinition{}, false
}

// FirstUseMode includes the existing consuming paired profile restrictions.
func FirstUseMode(action, resource string) wire.PermissionFirstUse {
	if action == ApplicationMessageStartAction {
		if _, ok := MessageStartResource(resource); !ok {
			return wire.PermissionFirstUseNone
		}
	}
	if action == ApplicationMessageAction && !applicationMessageResource(resource) && !pairedMessageResource(resource) {
		return wire.PermissionFirstUseNone
	}
	if action == ApplicationMessageFullToolsAction {
		if _, _, ok := MessageFullToolsResource(resource); !ok {
			return wire.PermissionFirstUseNone
		}
	}
	if action == ApplicationReceiveAction && !applicationMessageResource(resource) {
		return wire.PermissionFirstUseNone
	}
	if action == JobSubmitAction && resource == "abstraction.job/acceptance@1" {
		return wire.PermissionFirstUseNone
	}
	// Removal is asked once, for the account; a store's rule is the
	// person's own edit (storage STO-W16).
	if action == ContentRemoveAction && resource != ContentRemoveAccount {
		return wire.PermissionFirstUseNone
	}
	// Answering is asked at first use only as the enrollment, on apps (asks
	// ASK-R10); an exact delegation is an operator's rule, never a question.
	// The pair rule on app:<name> lets one agent answer that app's action
	// approvals; it too is asked at first use.
	if action == rights.MetaAnswerAction && !rights.IsMetaRule(action, resource) {
		return wire.PermissionFirstUseNone
	}
	mode := permissionDefinitions.FirstUse(action, resource)
	if mode == wire.PermissionFirstUseConsumingPaired && !Paired(action, resource) {
		return wire.PermissionFirstUseNone
	}
	return mode
}

// The catalogue admits only the application's existing bounded name grammar;
// the receiving directory separately proves current registration/enrollment.
func applicationMessageResource(resource string) bool {
	name, ok := strings.CutPrefix(resource, "app:")
	if !ok || len(name) < 1 || len(name) > 64 {
		return false
	}
	for i, c := range []byte(name) {
		if c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || i > 0 && (c == '_' || c == '-') {
			continue
		}
		return false
	}
	return true
}

func pairedMessageResource(resource string) bool {
	value, ok := strings.CutPrefix(resource, "peer:")
	if !ok {
		return false
	}
	key, target, ok := strings.Cut(value, "/")
	if !ok || len(key) != 64 || !applicationMessageResource(target) {
		return false
	}
	for _, c := range key {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

func FirstUseActions() []string {
	var result []string
	for _, definition := range permissionDefinitions.Definitions() {
		if definition.Served && definition.FirstUse == wire.PermissionFirstUseExact {
			result = append(result, definition.Action)
		}
	}
	return result
}
