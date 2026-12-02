//go:build windows

package service

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

func TestAuditFileWindowsACL(t *testing.T) {
	path := filepath.Join(t.TempDir(), "access.log")
	if err := os.WriteFile(path, []byte("keep"), 0o666); err != nil {
		t.Fatal(err)
	}
	if err := secureAuditLogFile(path); err != nil {
		t.Fatal(err)
	}
	actual, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatal(err)
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	expected, err := windows.SecurityDescriptorFromString("D:P(A;;FA;;;" + user.User.Sid.String() + ")")
	if err != nil {
		t.Fatal(err)
	}
	control, _, err := actual.Control()
	if err != nil {
		t.Fatal(err)
	}
	dacl, _, err := actual.DACL()
	if err != nil {
		t.Fatal(err)
	}
	actualText, expectedText := actual.String(), expected.String()
	a, e := strings.IndexByte(actualText, '('), strings.IndexByte(expectedText, '(')
	if control&windows.SE_DACL_PROTECTED == 0 || dacl == nil || dacl.AceCount != 1 || a < 0 || e < 0 || actualText[a:] != expectedText[e:] {
		t.Fatal("audit file ACL does not restrict access to service account")
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != "keep" {
		t.Fatal("log contents changed")
	}
}

func TestAuditFileWindowsRejectsForeignOwner(t *testing.T) {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	foreign, err := windows.StringToSid("S-1-5-21-111111-222222-333333-4444")
	if err != nil {
		t.Fatal(err)
	}
	if auditOwnerAllowed(foreign, user.User.Sid) {
		t.Fatal("foreign ordinary owner accepted")
	}
	if !auditOwnerAllowed(user.User.Sid, user.User.Sid) {
		t.Fatal("service account owner rejected")
	}
	for _, kind := range []windows.WELL_KNOWN_SID_TYPE{windows.WinLocalSystemSid, windows.WinBuiltinAdministratorsSid} {
		sid, err := windows.CreateWellKnownSid(kind)
		if err != nil {
			t.Fatal(err)
		}
		if !auditOwnerAllowed(sid, user.User.Sid) {
			t.Fatal("trusted system owner rejected")
		}
	}
}
