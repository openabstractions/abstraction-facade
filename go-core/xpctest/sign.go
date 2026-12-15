//go:build oa_xpctest

package xpctest

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
)

// signScript is macos_sign_exec.sh, under scripts/ in the source tree and
// under tools/ in the published split.
var signScript = []string{filepath.Join("scripts", "macos_sign_exec.sh"), filepath.Join("tools", "macos_sign_exec.sh")}

// SignProgram signs a program a test built, on macOS, the way gotest.py signs
// the test binary: hardened runtime and library validation, which program
// proof over XPC requires. It finds macos_sign_exec.sh in the working
// directory or the nearest folder above it that holds one. Other systems
// need no signature and return nil.
func SignProgram(program string) error {
	if runtime.GOOS != "darwin" {
		return nil
	}
	script, err := findSignScript()
	if err != nil {
		return err
	}
	if out, err := exec.Command("/bin/sh", script, "--sign-only", program).CombinedOutput(); err != nil {
		return fmt.Errorf("xpctest: sign %s: %w\n%s", program, err, out)
	}
	return nil
}

func findSignScript() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		for _, name := range signScript {
			candidate := filepath.Join(dir, name)
			if info, err := os.Stat(candidate); err == nil && info.Mode().IsRegular() {
				return candidate, nil
			}
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", errors.New("xpctest: macos_sign_exec.sh is in no folder above the test's working directory")
		}
		dir = parent
	}
}
