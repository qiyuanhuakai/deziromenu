//go:build windows

package ntfshelper

import (
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

// TestV014_HelperPipeSDDLMediumIntegrityLabel verifies that the NTFS helper Named Pipe SDDL
// explicitly includes the Medium Mandatory Integrity Label S:(ML;;NW;;;ME) so standard-user
// (Medium-integrity) deziromenud.exe can connect cleanly to an elevated (High-integrity)
// deziromenu-ntfs-helper.exe without ERROR_ACCESS_DENIED.
func TestV014_HelperPipeSDDLMediumIntegrityLabel(t *testing.T) {
	elevSDDL := HelperPipeSDDL(true, "")
	if !strings.Contains(elevSDDL, "S:(ML;;NW;;;ME)") {
		t.Fatalf("elevated HelperPipeSDDL missing Medium Mandatory Integrity Label S:(ML;;NW;;;ME): %q", elevSDDL)
	}
	if !strings.Contains(elevSDDL, "(A;;GRGW;;;AU)") {
		t.Fatalf("elevated HelperPipeSDDL missing Authenticated Users RW ACE: %q", elevSDDL)
	}
	if _, err := windows.SecurityDescriptorFromString(elevSDDL); err != nil {
		t.Fatalf("windows.SecurityDescriptorFromString(elevated SDDL) failed: %v (sddl=%q)", err, elevSDDL)
	}

	userSDDL := HelperPipeSDDL(false, "S-1-5-21-100-200-300-1001")
	if !strings.Contains(userSDDL, "S:(ML;;NW;;;ME)") {
		t.Fatalf("unprivileged HelperPipeSDDL missing Medium Mandatory Integrity Label S:(ML;;NW;;;ME): %q", userSDDL)
	}
	if _, err := windows.SecurityDescriptorFromString(userSDDL); err != nil {
		t.Fatalf("windows.SecurityDescriptorFromString(user SDDL) failed: %v (sddl=%q)", err, userSDDL)
	}

	// Verify buildHelperPipeSecurityAttributes succeeds on the live Windows host too.
	sa, err := buildHelperPipeSecurityAttributes()
	if err != nil || sa == nil || sa.SecurityDescriptor == nil {
		t.Fatalf("buildHelperPipeSecurityAttributes failed: sa=%+v err=%v", sa, err)
	}
}
