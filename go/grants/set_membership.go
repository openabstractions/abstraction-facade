package grants

// setMembership decides, per action, whether a permission may join a set one
// command asks for in one question. A permission joins only when its effect
// stays inside the app's own work; one that acts for the person, reaches
// another app or computer, changes OpenAbstractions for every app, or reads
// or manages the person's saved keys is asked alone. Every served action has
// an entry; an action outside the served definitions is alone.
var setMembership = map[string]bool{
	// joins
	RouterInventoryAction:                     true,
	"abstraction.router/route":                true,
	CompleteAction:                            true,
	"abstraction.inference/selection.manage":  true,
	JobSubmitAction:                           true,
	ModelLookupAction:                         true,
	"abstraction.credentials/apply":           true,
	ContentWriteAction:                        true,
	ContentReadAction:                         true,
	"abstraction.storage/inventory.read":      true,
	"abstraction.storage/borrow":              true,
	"abstraction.resource/hold":               true,
	"abstraction.facade/application.announce": true,
	"abstraction.asks/question.ask":           true,
	// alone
	"abstraction.facade/application.manage":        false,
	"abstraction.facade/application.activate":      false,
	"abstraction.facade/remote.serve":              false,
	"abstraction.inference/selection.manage_for":   false,
	"abstraction.resource/lend":                    false,
	"abstraction.router/resident.load":             false,
	"abstraction.router/resident.unload":           false,
	LendAction:                                     false,
	"abstraction.config/user.replace":              false,
	"abstraction.config/key.read":                  false,
	"abstraction.credentials/holder.manage":        false,
	"abstraction.credentials/holder.read":          false,
	"abstraction.credentials/secret.read":          false,
	"abstraction.credentials/secret.create":        false,
	"abstraction.credentials/secret.rotate":        false,
	"abstraction.credentials/secret.revoke":        false,
	"abstraction.credentials/secret.metadata.read": false,
	"abstraction.asks/question.answer":             false,
	NotificationPostAction:                         false,
	ApplicationMessageAction:                       false,
	ApplicationMessageStartAction:                  false,
	ApplicationMessageFullToolsAction:              false,
	ApplicationMessageInterruptAction:              false,
	ApplicationMessageRetainAction:                 false,
	ApplicationReceiveAction:                       false,
	"abstraction.facade/application.read":          false,
	"abstraction.facade/application.register_self": false,
	"abstraction.facade/provider.manage":           false,
	"abstraction.inference/host.manage":            false,
	"abstraction.inference/key.issue":              false,
	"abstraction.inference/audit.read":             false,
	"abstraction.download/operator.read":           false,
	"abstraction.storage/operator.read":            false,
	"abstraction.download/schedule.raise":          false,
	"abstraction.download/operation.restart":       false,
	"abstraction.download/partial.delete":          false,
	"abstraction.job/acceptance.cancel":            false,
	"abstraction.job/inventory.read":               false,
	"abstraction.logging/history.read":             false,
	"abstraction.resource/table.read":              false,
	"abstraction.resource/yield":                   false,
	"abstraction.storage/content.observe":          false,
	ContentRemoveAction:                            false,
	"abstraction.storage/holds.manage":             false,
	"abstraction.storage/inventory.provide":        false,
	applicationCommandPrefix + "read":              false,
	applicationCommandPrefix + "reveal":            false,
	applicationCommandPrefix + "propose":           false,
	applicationCommandPrefix + "edit":              false,
	applicationCommandPrefix + "commit":            false,
	applicationCommandPrefix + "spend":             false,
	applicationCommandPrefix + "destroy":           false,
	applicationCommandPrefix + "send":              false,
}

// JoinsSet reports whether a permission on action may join a set one command
// asks for in one question. Every other permission is asked alone.
func JoinsSet(action string) bool { return setMembership[action] }
