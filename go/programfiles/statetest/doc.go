// Package statetest gives tests a temporary folder whose DACL names only
// the account, SYSTEM and Administrators, as a provider's state folder has.
// A programfiles record proves files only in such a folder (Decision 2,
// research/fast-load/PROPOSAL.md), and the account's own temporary folder
// may carry other principals' entries (the Claude desktop package grants
// its capability full control of AppData on the owner's machine). Call
// ProtectTemp first in TestMain and run its result last.
package statetest
