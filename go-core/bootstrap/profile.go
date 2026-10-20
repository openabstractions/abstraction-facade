package bootstrap

import "github.com/openabstractions/abstraction-identity/go/profile"

// ProfileView is the process profile view shared with storage layout.
type ProfileView = profile.View

// CurrentProfileView returns the shared process profile probe's cached answer.
func CurrentProfileView() (ProfileView, error) { return profile.Current() }
