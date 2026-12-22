package vm

import "testing"

// TestSandboxAttributeNames checks which extended attributes the code of a
// sandbox may change.
func TestSandboxAttributeNames(t *testing.T) {
	for attr, want := range map[string]error{
		"user.a": nil, "user.": nil, "system.posix_acl_access": nil, "system.posix_acl_default": nil,
		"security.capability": errSandboxForbidden, "security.selinux": errSandboxForbidden, "trusted.a": errSandboxForbidden,
		"system.other": errSandboxForbidden, "user": errSandboxForbidden, "": errSandboxForbidden, "USER.a": errSandboxForbidden,
	} {
		if err := sandbox_xattr_check(attr); err != want {
			t.Errorf("the attribute %q: %v, want %v", attr, err, want)
		}
	}
}
