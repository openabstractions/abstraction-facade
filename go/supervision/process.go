// Package supervision starts provider processes with an owned process tree.
package supervision

import (
	"errors"
	"os"
	"time"
)

var ErrUnsupported = errors.New("supervision: process-tree containment unavailable on this platform")

// ErrInherit is Start's refusal of an Options.Inherit list: a handle that is
// zero, closed, not inheritable or named twice.
var ErrInherit = errors.New("supervision: inherited handle refused")

// ErrNetworkDeny is Start's refusal of Options.DenyNetwork: the kernel
// refused the deny, or the platform has none for this start. The program
// never starts without the deny instead.
var ErrNetworkDeny = errors.New("supervision: the kernel's network deny is unavailable")

// Options describes a foreign child. Callers retain ownership of standard files.
// ForceTimeout bounds descendant confirmation after Stop or natural parent exit.
//
// Inherit names further handles the child receives at the same values,
// beside its standard handles. Each MUST be an open, inheritable
// handle of this process, named once; Start refuses any other before it
// creates anything. The caller keeps ownership and may close them once Start
// returns, since the child holds its own copies. The child inherits no other
// handle of this process.
type Options struct {
	Executable string
	// Args uses Windows CommandLineToArgvW quoting. Programs with another
	// parser, such as cmd.exe and batch files, require WindowsCmdLine. On
	// Linux and macOS Args are passed unquoted after the program, which is
	// argv[0].
	Args []string
	// WindowsCmdLine is the full Windows command line, including argv[0],
	// passed unchanged to CreateProcess. It requires empty Args. Executable
	// still selects the application; the command line cannot select another
	// executable. Linux and macOS refuse it by name.
	WindowsCmdLine string
	// Image, when set, is the open regular file the program runs from on
	// Linux: Start executes that descriptor, numbered above the child's
	// descriptor table and closed on exec, so a path renamed or replaced
	// after the caller opened the file cannot change what runs. Executable
	// stays its path and argv[0]. Windows and macOS refuse it by name.
	Image                 *os.File
	Env                   []string
	Dir                   string
	Stdin, Stdout, Stderr *os.File
	Inherit               []uintptr
	ForceTimeout          time.Duration
	// ProcessMemoryLimit, when not zero, is the committed memory each
	// process of the tree may hold, in bytes; Windows sets it on the job
	// (JOB_OBJECT_LIMIT_PROCESS_MEMORY) and a process asking for more is
	// refused the allocation.
	ProcessMemoryLimit uint64
	// Container, when not empty, is the string form of one AppContainer's
	// SID (S-1-15-2- and seven numbers): the child starts inside that
	// AppContainer, with no capability but AppCapability's, in the same
	// CreateProcess that puts it in the job. Its profile must
	// exist, and Env must name LOCALAPPDATA, which Windows requires of a
	// contained start. Start refuses any other SID with ErrContainer before
	// it creates anything, and never starts the child uncontained instead.
	Container string
	// AppCapability, when not empty, names the box app whose capability the
	// contained start carries: AppCapabilitySID(AppCapability). Only a box
	// whose declaration carries the ancestor-attributes widening names it
	// (ruling 49 item 1); the per-machine install names that capability on
	// the system drive's root and the profiles folder (provider kit KIT-S7).
	// Start refuses, with ErrContainer, an AppCapability without Container
	// and a name that is no box app name.
	AppCapability string
	// PreferSystemImages makes a contained start resolve DLL names in
	// System32 before the program's own folder
	// (PROCESS_CREATION_MITIGATION_POLICY_IMAGE_LOAD_PREFER_SYSTEM32_ALWAYS_ON).
	// Box programs set it. Engines keep the default, because they may ship
	// their own, newer runtime DLLs. It has no effect without Container.
	PreferSystemImages bool
	// AllowBreakaway lets a process of the tree leave the job when it starts
	// a child with CREATE_BREAKAWAY_FROM_JOB (JOB_OBJECT_LIMIT_BREAKAWAY_OK;
	// silent breakaway is never set). The runtime host sets it for the OA
	// service, whose owned application launch outlives a service restart,
	// and the service sets it on an application host's retained start, so a
	// retained start of that host leaves the host's job. Providers, engines
	// and contained starts keep the default; Start refuses it with Container.
	AllowBreakaway bool
	// HoldJob gives a retained start's first process an inherited handle to
	// its own job with JOB_OBJECT_QUERY access alone
	// (RetainedProcess.HeldJob). A later program then proves the process's
	// job through it with OpenHeldJob after the starter has ended (Windows).
	// Start refuses it without a retained start, and on Linux and macOS by
	// name.
	HoldJob bool
	// InheritConsole keeps this process's console for a user-owned interactive
	// child. The default creates a hidden child, as provider launches require.
	// It creates no new console and changes no process-tree ownership.
	InheritConsole bool
	// DenyNetwork starts the program where the kernel refuses every network
	// socket it or a child opens; AF_UNIX path sockets and inherited
	// descriptors cross the deny. Linux starts it in its own user and
	// network namespace, macOS under a sandbox profile denying network. On
	// Windows the AppContainer is the deny, and DenyNetwork without
	// Container is refused with ErrNetworkDeny.
	DenyNetwork bool
	// BeforeRun, when set, runs once the first process exists, suspended and
	// already in its job, before its first instruction (Windows). It receives
	// a handle to the job with JOB_OBJECT_QUERY access alone, which is the
	// callee's to keep and close whatever it returns. An OA box records it
	// there, so every process of the box is proven a member of the box's job
	// from its first call (architect ruling 40, second addendum). An error
	// ends the start: the job is terminated and Start returns the error.
	// Start refuses it with a retained start and with AllowBreakaway, and
	// on Linux and macOS by name.
	BeforeRun func(job uintptr) error
}

// appCapabilityPrefix starts the name Windows derives an app's capability
// from: openabstractions.app.<app> (AppCapabilitySID).
const appCapabilityPrefix = "openabstractions.app."

// validCapabilityApp reports whether app is a box app name: lower-case
// letters, digits and hyphens, at most 40 (identity ValidBoxApp).
func validCapabilityApp(app string) bool {
	if app == "" || len(app) > 40 {
		return false
	}
	for _, r := range app {
		if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '-' {
			return false
		}
	}
	return true
}

// ContainerCapabilityName names the capability every contained start
// carried before 0.9.0. No start carries it now; installs before 0.9.0
// named its SID on the system drive's root and the profiles folder, and the
// provider kit's root writer takes those entries back (KIT-S7).
//
// Deprecated: no contained start carries it; a box carries its app's
// capability (AppCapabilitySID) when its declaration asks for it.
const ContainerCapabilityName = "openabstractions.sandbox"

// ContainerCapabilitySID is the SID Windows derives from
// ContainerCapabilityName.
//
// Deprecated: no contained start carries it (ContainerCapabilityName).
const ContainerCapabilitySID = "S-1-15-3-1024-2690631898-1187214994-1895821874-1646876578-2465084366-4249851427-1120737608-701649861"

// ErrContainer is Start's refusal of an Options.Container that is not one
// AppContainer's SID, of an AppCapability that is no box app name or comes
// without a container, or of a contained start whose environment does not
// name LOCALAPPDATA.
var ErrContainer = errors.New("supervision: contained start refused")
