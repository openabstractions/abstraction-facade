//go:build darwin

package supervision

import (
	"slices"
	"testing"

	"golang.org/x/sys/unix"
)

// A group's members that have ended and wait only to be reaped do not count:
// confirmEmpty reads a group of ended members as empty.
func TestGroupMembersLeaveOutEndedMembers(t *testing.T) {
	member := func(pid int32, stat int8) unix.KinfoProc {
		var p unix.KinfoProc
		p.Proc.P_pid = pid
		p.Proc.P_stat = stat
		return p
	}
	for _, c := range []struct {
		name  string
		procs []unix.KinfoProc
		want  []int
	}{
		{"none", nil, nil},
		{"ended", []unix.KinfoProc{member(10, zombieState)}, nil},
		{"running", []unix.KinfoProc{member(11, 2)}, []int{11}},
		{"ended and running", []unix.KinfoProc{member(10, zombieState), member(11, 2)}, []int{11}},
		{"skipped", []unix.KinfoProc{member(12, 2)}, nil},
	} {
		if got := runningMembers(c.procs, map[int]bool{12: true}); !slices.Equal(got, c.want) {
			t.Errorf("%s: members %v, want %v", c.name, got, c.want)
		}
	}
}
