package main

import (
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	fnv1 "github.com/crossplane/function-sdk-go/proto/v1"
	"github.com/crossplane/function-sdk-go/resource"
)

// restoreWaitsFor is what the Restore of everything waits for.
const restoreWaitsFor = "uxp-release is ready with the client id of the backup's identity, backup-identity, backup-federation, " +
	"controller-restart, backup-source-role and backup-source-config are ready, the last two for oldbackups/uxp-old, " +
	"and a requested license is installed"

// beforeRestore is everything there but the Restore.
func beforeRestore(t *testing.T) observations {
	t.Helper()
	return installed(t).but(keyBackupRestore, nil).ready(keyUXPRelease, reports(keyUXPRelease), 2)
}

// ready has this resource ready with what the provider reports for it. The condition
// is about this generation of the spec, and the current one is 2.
func (o observations) ready(key resource.Name, reported obj, generation int) observations {
	c := with(condition("Ready", "True"), obj{"observedGeneration": generation})
	out := o.but(key, with(reported, obj{"conditions": []any{c}}))
	out[key]["metadata"] = with(o[key]["metadata"].(obj), obj{"generation": 2})
	return out
}

// unready has this resource as it was, but not yet usable.
func (o observations) unready(key resource.Name) observations {
	return o.but(key, with(o[key]["status"].(obj), obj{"conditions": []any{condition("Ready", "False")}}))
}

// deleting has this resource as it was, but on its way out.
func (o observations) deleting(key resource.Name) observations {
	out := o.but(key, o[key]["status"].(obj))
	out[key]["metadata"] = with(o[key]["metadata"].(obj), obj{"deletionTimestamp": "2026-01-01T00:00:00Z"})
	return out
}

// installingFrom are the parameters of everything with another installFrom.
func installingFrom(from obj) obj {
	return with(everything(), obj{"backup": with(everything()["backup"].(obj), obj{"installFrom": from})})
}

// The Restore waits for everything that UXP needs to read the backup.
func TestRestoreGate(t *testing.T) {
	before := beforeRestore(t)
	noSource := before.but(keyBackupSourceConfig, nil).but(keyBackupSourceRole, nil)
	own := installingFrom(obj{"location": "myctpbackups/uxp", "name": "b1"})
	sibling := installingFrom(obj{"location": "myctpbackups/other", "name": "b1"})
	siblingConfig := before.but(keyBackupSourceRole, nil).ready(keyBackupSourceConfig, configFor("myctpbackups", "other"), 2)
	uxpWith := func(id any) observations {
		o := before.ready(keyUXPRelease, reports(keyUXPRelease), 2)
		o[keyUXPRelease]["spec"] = obj{"forProvider": obj{"values": obj{"upbound": obj{"manager": obj{
			"customAnnotations": obj{"azure.workload.identity/client-id": id},
		}}}}}
		return o
	}
	unknownID := uxpWith(nil).ready(keyBackupIdentity, obj{}, 2)
	unknownID = unknownID.ready(keyBackupServiceAccount, obj{}, 2)
	unknownID[keyBackupServiceAccount]["spec"] = obj{}
	otherPrincipal := obj{"atProvider": obj{"principalId": "before", "scope": sourceAccount}}
	cases := map[string]struct {
		parameters obj
		observed   observations
		want       bool
	}{
		"Open":               {everything(), before, true},
		"OpenForOwn":         {own, noSource, true},
		"OpenForSibling":     {sibling, siblingConfig, true}, // another container in the own account
		"OwnNoLocation":      {withoutLocation(own), noSource, true},
		"SiblingNoLocation":  {withoutLocation(sibling), siblingConfig, true},
		"NoLicenseRequested": {with(everything(), obj{"license": nil}), before.but(keyLicense, nil), true},
		"RoleInOtherCase": {
			everything(), before.ready(keyBackupSourceRole, roleOn(strings.Replace(sourceAccount, "resourceGroups", "resourcegroups", 1)), 2), true,
		},

		"UXPNotReady":         {everything(), before.unready(keyUXPRelease), false},
		"UXPReadyFromBefore":  {everything(), before.ready(keyUXPRelease, reports(keyUXPRelease), 1), false},
		"UXPWithoutClientID":  {everything(), uxpWith(nil), false},
		"UXPWithOtherID":      {everything(), uxpWith("before"), false},
		"UXPWithClientID":     {everything(), uxpWith("backup-client"), true},
		"ClientIDUnknown":     {everything(), unknownID, false},
		"IdentityNotReady":    {everything(), before.unready(keyBackupIdentity), false},
		"FederationNotReady":  {everything(), before.unready(keyBackupFederation), false},
		"PodLabelNotReady":    {everything(), before.unready(keyControllerRestart), false},
		"SourceRoleNotReady":  {everything(), before.unready(keyBackupSourceRole), false},
		"SourceNotReady":      {everything(), before.unready(keyBackupSourceConfig), false},
		"SourceNotThere":      {everything(), noSource, false},
		"OwnRoleNotReady":     {own, noSource.unready(keyBackupRole), false},
		"OwnConfigNotReady":   {own, noSource.unready(keyBackupConfig), false},
		"SiblingConfigNeeded": {sibling, noSource, false},
		"LicenseNotReady":     {everything(), before.unready(keyLicense), false},

		// Ready, but UXP can't read the container of the backup with it.
		"OwnRoleForOther":         {own, noSource.ready(keyBackupRole, roleOn(sourceAccount), 2), false},
		"OwnRoleForUnknown":       {own, noSource.ready(keyBackupRole, obj{}, 2), false},
		"OwnRoleGoes":             {own, noSource.deleting(keyBackupRole), false},
		"OwnAccountIsAnother":     {own, noSource.ready(keyBackupStorageAccount, obj{"atProvider": obj{"id": sourceAccount}}, 2).ready(keyBackupRole, roleOn(sourceAccount), 2), false},
		"OwnConfigForOther":       {own, noSource.ready(keyBackupConfig, configFor("myctpbackups", "before"), 2), false},
		"OwnConfigForOtherToo":    {own, noSource.ready(keyBackupConfig, configFor("before", "uxp"), 2), false},
		"OwnConfigForUnknown":     {own, noSource.ready(keyBackupConfig, obj{}, 2), false},
		"SourceRoleForOther":      {everything(), before.ready(keyBackupSourceRole, roleOn(strings.Replace(sourceAccount, "old-ctp-rg", "another-rg", 1)), 2), false},
		"SourceRoleForOtherID":    {everything(), before.ready(keyBackupSourceRole, otherPrincipal, 2), false},
		"SourceRoleGoes":          {everything(), before.deleting(keyBackupSourceRole), false},
		"SourceConfigForOther":    {everything(), before.ready(keyBackupSourceConfig, configFor("before", "uxp-old"), 2), false},
		"OwnForOtherButNotNeeded": {everything(), before.ready(keyBackupRole, roleOn(sourceAccount), 2), true},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			rsp := run(t, tc.parameters, options{observed: tc.observed})
			if got := isComposed(rsp, keyBackupRestore); got != tc.want {
				t.Errorf("Restore composed: want %v, got %v", tc.want, got)
			}
			waits := slices.ContainsFunc(messages(rsp, fnv1.Severity_SEVERITY_NORMAL), func(m string) bool {
				return strings.HasPrefix(m, "backup-restore: composed once ")
			})
			if waits == tc.want {
				t.Errorf("message about the Restore: want %v, got %v", !tc.want, waits)
			}
		})
	}
}

// restoreObject is the Object of the Restore, as it is observed.
func restoreObject(o observations, policies []any, manifest, status obj) observations {
	out := settled().but(keyBackupRestore, status)[keyBackupRestore]
	out["spec"] = obj{"managementPolicies": policies, "forProvider": obj{"manifest": manifest}}
	o = o.but(keyBackupRestore, nil)
	o[keyBackupRestore] = out
	return o
}

// A second Restore would put an old state over the current one. So the Object
// never updates or deletes the Restore, and creates none once there was one. In
// mode ObserveOnly it creates none at all, and what was observed is in use.
func TestRestoreHappensOnce(t *testing.T) {
	create, observe := []any{"Observe", "Create"}, []any{"Observe"}
	there := reports(keyBackupRestore)
	before := beforeRestore(t)
	cases := map[string]struct {
		mode     string
		observed observations
		want     any
	}{
		"First":          {"Full", before, create},
		"FirstProvision": {"Provision", before, create},
		// The Restore isn't there yet: UXP has refused it, or its CRD is missing.
		"NotCreatedYet":       {"Full", restoreObject(before, create, nil, obj{}), create},
		"FromEarlierVersion":  {"Full", restoreObject(before, []any{"*"}, nil, obj{}), create},
		"Created":             {"Full", restoreObject(before, create, nil, there), observe},
		"Watched":             {"Full", restoreObject(before, observe, nil, there), observe},
		"DeletedInTheCluster": {"Full", restoreObject(before, observe, nil, obj{}), observe},
		"ObserveOnly":         {"ObserveOnly", before, observe},
		"NothingOnTheWayOut":  {"Deprovision", before, nil},
		"ThereOnTheWayOut":    {"Deprovision", restoreObject(before, observe, nil, there), nil},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			rsp := run(t, with(everything(), obj{"managementMode": tc.mode}), options{observed: tc.observed})
			if diff := cmp.Diff(tc.want, at(rsp, keyBackupRestore, "spec", "managementPolicies")); diff != "" {
				t.Errorf("management policies of the Restore (-want +got):\n%s", diff)
			}
		})
	}
}

// Earlier versions composed a Restore that UXP refuses. Its Object stays, but it
// gets a Restore that UXP accepts only when that can work. A valid one follows the
// XR.
func TestRestoreFromEarlierVersion(t *testing.T) {
	restore := func(spec obj) obj {
		return obj{"apiVersion": "admin.uxp.upbound.io/v1beta1", "kind": "Restore", "metadata": obj{"name": "my-ctp-restore"}, "spec": spec}
	}
	refused := restore(obj{"backupRef": obj{"name": "b1"}, "backupLocation": obj{"provider": "Azure", "bucket": "uxp-old"}})
	misnamed := restore(obj{"configRef": obj{"name": "my-ctp-backup-source"}, "backupName": "b0"})
	valid := restore(obj{"configRef": obj{"name": "my-ctp-backup-source"}, "backupName": "b1"})
	open := beforeRestore(t)
	closed := open.unready(keyBackupSourceRole)
	noID := installingFrom(obj{"location": "oldbackups/uxp-old", "name": "b1"})
	for name, tc := range map[string]struct {
		parameters obj
		observed   observations
		there      obj
		want       obj
		messages   []string
	}{
		"Waits":    {everything(), closed, refused, refused, []string{"backup-restore: replaced once " + restoreWaitsFor}},
		"Restores": {everything(), open, refused, valid, nil},
		"NoSourceID": {noID, open.but(keyBackupSourceRole, nil), refused, refused, []string{
			"backup-source-role: composed once backup.installFrom.storageAccountId has the resource ID of the storage account oldbackups",
			"backup-restore: replaced once " + restoreWaitsFor,
		}},
		"NameCorrected": {everything(), closed, misnamed, valid, nil},
	} {
		t.Run(name, func(t *testing.T) {
			rsp := run(t, tc.parameters, options{observed: restoreObject(tc.observed, []any{"*"}, tc.there, obj{})})
			if diff := cmp.Diff(any(tc.want), at(rsp, keyBackupRestore, "spec", "forProvider", "manifest")); diff != "" {
				t.Errorf("manifest (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(tc.messages, messages(rsp, fnv1.Severity_SEVERITY_NORMAL)); diff != "" {
				t.Errorf("messages (-want +got):\n%s", diff)
			}
		})
	}
}

// Where the storage account of the backup is, only the XR says, or the role that is
// there. Without it there is no role, no Restore, and a condition that says so.
func TestRestoreSource(t *testing.T) {
	from := func(location string, id any) obj {
		return installingFrom(with(obj{"location": location, "name": "b1"}, obj{"storageAccountId": id}))
	}
	const other = "/subscriptions/other/resourceGroups/old-ctp-rg/providers/Microsoft.Storage/storageAccounts/before"
	granted := func(scope string) obj {
		return obj{"principalId": "backup-principal", "roleDefinitionName": "Storage Blob Data Reader", "scope": scope}
	}
	before := beforeRestore(t)
	first := before.but(keyBackupSourceRole, nil)
	forOther := before.ready(keyBackupSourceRole, roleOn(other), 2)
	forOther[keyBackupSourceRole]["spec"] = obj{"forProvider": granted(other)}
	cases := map[string]struct {
		parameters obj
		observed   observations
		role       any
		unknown    bool
	}{
		"Given":        {everything(), first, granted(sourceAccount), false},
		"Missing":      {from("oldbackups/uxp-old", nil), first, nil, true},
		"OfAnother":    {from("oldbackups/uxp-old", other), first, nil, true},
		"NotLikeNamed": {from("backups/uxp-old", sourceAccount), first, nil, true}, // oldbackups ends in backups
		"Own":          {from("myctpbackups/uxp", nil), first, nil, false},
		"OwnSibling":   {from("myctpbackups/other", nil), first, nil, false},
		"TakenOut":     {from("oldbackups/uxp-old", nil), before, granted(sourceAccount), false},
		// A role can't be changed. It goes, and then the right one comes.
		"Moved":           {everything(), forOther, nil, false},
		"MovedAndMissing": {from("oldbackups/uxp-old", nil), forOther, nil, true},
		"NewIdentity": {
			everything(), before.but(keyBackupIdentity, obj{"atProvider": obj{"clientId": "backup-client", "principalId": "new"}}), nil, false,
		},
		"Restored": {from("another/uxp-old", nil), installed(t), nil, false},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			rsp := run(t, tc.parameters, options{observed: tc.observed})
			if diff := cmp.Diff(tc.role, at(rsp, keyBackupSourceRole, "spec", "forProvider")); diff != "" {
				t.Errorf("role (-want +got):\n%s", diff)
			}
			conditions, _ := status(rsp, "conditions").([]any)
			unknown := slices.ContainsFunc(conditions, func(c any) bool {
				return dig(c, "type") == "RestoreSourceUnknown" && dig(c, "status") == "True"
			})
			if unknown != tc.unknown {
				t.Errorf("condition RestoreSourceUnknown: want %v, got %v", tc.unknown, unknown)
			}
			if unknown && isComposed(rsp, keyBackupRestore) {
				t.Error("a Restore is composed")
			}
		})
	}
}

// Nothing about a restore is there when it isn't asked for, and nothing about
// another container or account when the backup is in the control plane's own.
func TestNoRestore(t *testing.T) {
	source := []resource.Name{keyBackupSourceConfig, keyBackupSourceRole}
	backup := everything()["backup"].(obj)
	for name, tc := range map[string]struct {
		parameters obj
		absent     []resource.Name
	}{
		"NoInstallFrom": {with(everything(), obj{"backup": with(backup, obj{"installFrom": nil})}), append(source, keyBackupRestore)},
		"BackupOff":     {with(everything(), obj{"backup": with(backup, obj{"enabled": "no"})}), append(source, keyBackupRestore)},
		"OwnContainer":  {installingFrom(obj{"location": "myctpbackups/uxp", "name": "b1"}), source},
		"OwnAccount":    {installingFrom(obj{"location": "myctpbackups/other", "name": "b1"}), source[1:]},
	} {
		t.Run(name, func(t *testing.T) {
			rsp := run(t, tc.parameters, options{observed: settled()})
			for _, key := range tc.absent {
				if isComposed(rsp, key) {
					t.Errorf("%s is composed", key)
				}
			}
		})
	}
}
