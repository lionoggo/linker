package profile

import (
	"strings"
	"testing"
)

func TestCheckLANAuth(t *testing.T) {
	for _, tc := range []struct {
		user, pass string
		noPass     bool
		ok         bool
	}{
		{"phone", "pw", false, true},
		{"phone", "", true, true}, // a profile restored without its password
		{"phone", "", false, false},
		{"", "pw", false, false},
		{"a:b", "pw", false, false},
		{strings.Repeat("u", MaxLANUser), "pw", false, true},
		{strings.Repeat("u", MaxLANUser+1), "pw", false, false},
		{"phone", strings.Repeat("p", MaxLANPassword+1), false, false},
		{"phone", "tab\there", false, false},
		{"ph\x00ne", "pw", false, false},
		{"phone", "\xff\xfe", false, false},
		{"电话", "密码 with spaces:and/slashes@", false, true},
	} {
		if err := CheckLANAuth(tc.user, tc.pass, tc.noPass); (err == nil) != tc.ok {
			t.Errorf("%q/%q (no password allowed %v): %v", tc.user, tc.pass, tc.noPass, err)
		}
	}
	// In a profile (checked on Resolve, which every save goes through):
	// refused when broken, kept when only the password is gone.
	resolve := func(y string) error {
		p, err := Parse([]byte(y))
		if err != nil {
			return err
		}
		_, err = p.Resolve(nil)
		return err
	}
	if err := resolve("allow_lan: true\nlan_auth: {username: \"a:b\", password: x}\n"); err == nil || !strings.Contains(err.Error(), "lan_auth") {
		t.Errorf("a colon in the LAN username: %v", err)
	}
	if err := resolve("allow_lan: true\nlan_auth: {username: phone}\n"); err != nil {
		t.Errorf("a profile whose LAN password is missing: %v", err)
	}
}
