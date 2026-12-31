package main

import (
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	fnv1 "github.com/crossplane/function-sdk-go/proto/v1"
	"github.com/crossplane/function-sdk-go/resource"
)

// Azure can't change the principal or the scope of a role assignment. So one that is
// for another goes, and is composed anew after that. Taking a role away for no reason
// would lock the identity out, so one that may be the right one stays as it is.
func TestRoleForAnotherIsReplaced(t *testing.T) {
	there := installed(t)
	for _, key := range []resource.Name{keyBackupRole, keyBackupSourceRole, keyK8gbIPRole} {
		granted := dig(there[key], "status", "atProvider").(obj)
		principal, scope := granted["principalId"].(string), granted["scope"].(string)
		reporting := func(reported obj) observations {
			return there.but(key, with(there[key]["status"].(obj), obj{"atProvider": reported}))
		}
		forAnother := reporting(with(granted, obj{"principalId": "before"}))
		// Nothing says for whom the role should be.
		unknown := forAnother.silent().but(key, forAnother[key]["status"].(obj))
		for _, role := range []resource.Name{keyBackupRole, keyBackupSourceRole, keyK8gbIPRole} {
			delete(unknown[role], "spec")
		}

		cases := map[string]struct {
			mode     string
			observed observations
			replaced bool
		}{
			"AnotherPrincipal": {"Full", forAnother, true},
			"AnotherScope":     {"Full", reporting(with(granted, obj{"scope": scope + "-before"})), true},
			"Provision":        {"Provision", forAnother, true},
			"Deprovision":      {"Deprovision", forAnother, true},

			"Same":                 {"Full", there, false},
			"OtherCase":            {"Full", reporting(obj{"principalId": strings.ToUpper(principal), "scope": strings.ToLower(scope)}), false},
			"NothingReported":      {"Full", reporting(obj{}), false},
			"PrincipalNotReported": {"Full", reporting(obj{"scope": scope + "-before"}), false},
			"ScopeNotReported":     {"Full", reporting(obj{"principalId": "before"}), false},
			"WantedUnknown":        {"Full", unknown, false},
			// Nothing would create the new one, and the role that is there would be lost from sight.
			"ObserveOnly": {"ObserveOnly", forAnother, false},
		}
		for name, tc := range cases {
			t.Run(string(key)+"/"+name, func(t *testing.T) {
				rsp := run(t, with(everything(), obj{"managementMode": tc.mode}), options{observed: tc.observed})
				var gone []resource.Name
				for name := range there {
					if !isComposed(rsp, name) && name != keyBackupRestore {
						gone = append(gone, name)
					}
				}
				var want []resource.Name
				if tc.replaced {
					want = []resource.Name{key}
				}
				if diff := cmp.Diff(want, gone); diff != "" {
					t.Errorf("no longer composed (-want +got):\n%s", diff)
				}
				says := slices.ContainsFunc(messages(rsp, fnv1.Severity_SEVERITY_NORMAL), func(m string) bool {
					return strings.HasPrefix(m, string(key)+": composed for principal "+principal+" on "+scope+" once the one for ")
				})
				if says != tc.replaced {
					t.Errorf("message about the replacement: want %v, got %v", tc.replaced, says)
				}
				if got := at(rsp, key, "spec", "forProvider"); !tc.replaced && name != "WantedUnknown" {
					if diff := cmp.Diff(dig(there[key], "spec", "forProvider"), got); diff != "" {
						t.Errorf("role (-before +now):\n%s", diff)
					}
				}
			})
		}
	}
}
