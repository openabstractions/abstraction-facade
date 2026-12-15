package bootstrap

// layout registers the machine's development trust list folder with
// identity when it loads, so every program that starts through bootstrap
// reads development-signed images against that list.
import _ "github.com/openabstractions/abstraction-storage/go/layout"
