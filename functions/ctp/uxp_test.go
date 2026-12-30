package main

import (
	"testing"

	"github.com/google/go-cmp/cmp"
)

// UXP's controller restarts whenever the client id in the values of its release
// changes, so the id must not go while nothing reports it. Another one waits for
// the service account, or the upgrade would fail on the id that is there.
func TestBackupIdentityInUXPValues(t *testing.T) {
	const reported = "backup-client" // by settled
	annotated := func(id string) obj { return obj{"annotations": obj{"azure.workload.identity/client-id": id}} }
	released := func(o observations, id string) observations {
		o = o.but(keyUXPRelease, reports(keyUXPRelease))
		o[keyUXPRelease]["spec"] = obj{"forProvider": obj{"values": obj{"upbound": obj{"manager": obj{
			"customAnnotations": obj{"azure.workload.identity/client-id": id},
		}}}}}
		return o
	}
	onServiceAccount := func(o observations, id string) observations {
		return o.but(keyBackupServiceAccount, obj{"atProvider": obj{"manifest": obj{"metadata": annotated(id)}}})
	}
	silent := settled().but(keyBackupIdentity, obj{})
	off := with(everything(), obj{"backup": obj{"enabled": "no"}})
	cases := map[string]struct {
		parameters obj
		observed   observations
		want       any
	}{
		"NothingObserved": {everything(), nil, nil},
		"NotYetReported":  {everything(), silent, nil},
		"Reported":        {everything(), settled(), reported},
		"Lost":            {everything(), released(silent, "kept"), "kept"},
		"IdentityGone":    {everything(), released(settled().but(keyBackupIdentity, nil), "kept"), "kept"},
		"BackupOff":       {off, released(settled(), reported), nil},

		"New":                       {everything(), released(settled(), "old"), reported},
		"NewNotOnServiceAccount":    {everything(), onServiceAccount(released(settled(), "old"), "old"), "old"},
		"NewOnServiceAccount":       {everything(), onServiceAccount(released(settled(), "old"), reported), reported},
		"FirstOverAnotherLeftThere": {everything(), onServiceAccount(settled(), "old"), nil},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			rsp := run(t, tc.parameters, options{observed: tc.observed})
			var want any
			if tc.want != nil {
				want = obj{"azure.workload.identity/client-id": tc.want}
			}
			got := at(rsp, keyUXPRelease, "spec", "forProvider", "values", "upbound", "manager", "customAnnotations")
			if diff := cmp.Diff(want, got); diff != "" {
				t.Errorf("customAnnotations of the controller (-want +got):\n%s", diff)
			}
		})
	}
}

// The service account gets a new client id at once, and doesn't go back to the
// one that the release still has when the identity stops reporting.
func TestNewBackupIdentityStaysOnServiceAccount(t *testing.T) {
	there := installed(t) // with the id in the specs of the release and of backup-sa
	there[keyBackupServiceAccount]["spec"] = specs(run(t, everything(), options{
		observed: there.but(keyBackupIdentity, obj{"atProvider": obj{"clientId": "new"}}),
	}))[keyBackupServiceAccount]
	rsp := run(t, everything(), options{observed: there.but(keyBackupIdentity, obj{})})
	want := any(obj{"azure.workload.identity/client-id": "new"})
	if diff := cmp.Diff(want, at(rsp, keyBackupServiceAccount, "spec", "forProvider", "manifest", "metadata", "annotations")); diff != "" {
		t.Errorf("annotations (-want +got):\n%s", diff)
	}
}
