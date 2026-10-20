package client

import api "github.com/openabstractions/abstraction-job/go/abstraction/job/acceptance"

// The fakes predate SubmitSet, SubmitWithExtensions, Children and Tree and
// answer as an earlier provider would.
func (h *jobHandler) SubmitWithExtensions(api.SubmissionWithExtensions) (api.AcceptanceResult, error) {
	return api.AcceptanceResult{}, &api.ServiceError{Code: api.ServiceErrorCodeUnknownMethod}
}
func (h *jobHandler) SubmitSet(api.JobSet) (api.SetAcceptance, error) {
	return api.SetAcceptance{}, &api.ServiceError{Code: api.ServiceErrorCodeUnknownMethod}
}
func (h *operationHandler) Children(api.RequestIdentity, string) (api.InventoryPage, error) {
	return api.InventoryPage{}, &api.ServiceError{Code: api.ServiceErrorCodeUnknownMethod}
}
func (h *operationHandler) Tree(api.RequestIdentity) (api.WorkTree, error) {
	return api.WorkTree{}, &api.ServiceError{Code: api.ServiceErrorCodeUnknownMethod}
}
