package statetest

import (
	"os"
	"path/filepath"

	"golang.org/x/sys/windows"
)

// ProtectTemp makes a temporary folder with a protected DACL for the
// account, SYSTEM and Administrators, points TMP, TEMP and GOTMPDIR at it and returns
// what removes it. A process that inherited one keeps it.
func ProtectTemp() func() {
	if os.Getenv("OA_TEST_PROTECTED_TEMP") != "" {
		return func() {}
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return func() {}
	}
	dir, err := os.MkdirTemp("", "oa-test-state-")
	if err != nil {
		return func() {}
	}
	sd, err := windows.SecurityDescriptorFromString("D:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)(A;OICI;FA;;;" + user.User.Sid.String() + ")")
	if err == nil {
		dacl, _, derr := sd.DACL()
		if derr == nil {
			err = windows.SetNamedSecurityInfo(dir, windows.SE_FILE_OBJECT,
				windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, dacl, nil)
		}
	}
	if err != nil {
		//unchecked: test setup; a leftover temporary folder is the system's to clear
		os.RemoveAll(dir)
		return func() {}
	}
	names := []string{"TMP", "TEMP", "GOTMPDIR"}
	old := map[string]string{}
	for _, name := range names {
		if value, ok := os.LookupEnv(name); ok {
			old[name] = value
		}
		//unchecked: test setup; the variable names a folder just made
		os.Setenv(name, dir)
	}
	//unchecked: test setup; the marker is advisory
	os.Setenv("OA_TEST_PROTECTED_TEMP", dir)
	return func() {
		for _, name := range names {
			if value, ok := old[name]; ok {
				//unchecked: test teardown restores the old value
				os.Setenv(name, value)
			} else {
				//unchecked: test teardown restores the previous absence
				os.Unsetenv(name)
			}
		}
		//unchecked: test teardown; the marker is advisory
		os.Unsetenv("OA_TEST_PROTECTED_TEMP")
		//unchecked: test teardown; a leftover temporary folder is the system's to clear
		os.RemoveAll(filepath.Clean(dir))
	}
}
