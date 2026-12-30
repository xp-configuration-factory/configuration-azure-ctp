package main

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	fnv1 "github.com/crossplane/function-sdk-go/proto/v1"
	"github.com/crossplane/function-sdk-go/resource"
)

const (
	usageStorageNetwork   resource.Name = "usage-backup-storage-network"
	usageContainerStorage resource.Name = "usage-backup-container-storage"
)

// needStorage are the resources that can't be without the storage account or the
// container.
var needStorage = []resource.Name{
	keyBackupStorageAccount, keyBackupContainer, keyBackupConfig, keyBackupSchedule, keyBackupRole,
}

// backingUp are parameters with some of those of their backup replaced; nil removes
// one.
func backingUp(parameters obj, changes obj) obj {
	return with(parameters, obj{"backup": with(parameters["backup"].(obj), changes)})
}

// withoutLocation are the parameters with backup.location taken out.
func withoutLocation(parameters obj) obj { return backingUp(parameters, obj{"location": nil}) }

// composedBy is everything there as the function composes it for these parameters,
// with its spec and its annotations.
func composedBy(t *testing.T, parameters obj) observations {
	t.Helper()
	out := settled()
	rsp := run(t, parameters, options{observed: out})
	for key, r := range out {
		if !isComposed(rsp, key) {
			delete(out, key)
			continue
		}
		r["spec"], r["metadata"] = at(rsp, key, "spec"), at(rsp, key, "metadata")
	}
	return out
}

// identified is the metadata and the spec of everything that is composed.
func identified(rsp *fnv1.RunFunctionResponse) map[string]any {
	out := map[string]any{}
	for name := range rsp.GetDesired().GetResources() {
		key := resource.Name(name)
		out[name] = obj{"metadata": at(rsp, key, "metadata"), "spec": at(rsp, key, "spec")}
	}
	return out
}

// noEmptyNames fails when a resource has an empty name, or names an empty one.
func noEmptyNames(t *testing.T, rsp *fnv1.RunFunctionResponse) {
	t.Helper()
	for name, r := range identified(rsp) {
		bs, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		for _, empty := range []string{`"name":""`, `"bucket":""`, `"storage_account":""`, `"crossplane.io/external-name":""`} {
			if strings.Contains(string(bs), empty) {
				t.Errorf("%s has %s", name, empty)
			}
		}
	}
}

// locationMissing is the message of the condition BackupLocationMissing, or empty
// without one.
func locationMissing(t *testing.T, rsp *fnv1.RunFunctionResponse) string {
	t.Helper()
	conditions, _ := status(rsp, "conditions").([]any)
	for _, c := range conditions {
		if dig(c, "type") != "BackupLocationMissing" {
			continue
		}
		if diff := cmp.Diff([]any{"True", "MissingField"}, []any{dig(c, "status"), dig(c, "reason")}); diff != "" {
			t.Errorf("status and reason of the condition (-want +got):\n%s", diff)
		}
		message, _ := dig(c, "message").(string)
		if !strings.Contains(message, "spec.parameters.backup.location") {
			t.Errorf("the message doesn't name the field: %q", message)
		}
		return message
	}
	return ""
}

func hasContainerRef(rsp *fnv1.RunFunctionResponse) bool {
	s, _ := status(rsp, "backup").(map[string]any)
	_, ok := s["containerRef"]
	return ok
}

// Without a location nothing is composed that needs the storage. The rest of the
// backup is, and so is a restore from another storage account.
func TestBackupWithoutLocation(t *testing.T) {
	there := composedBy(t, everything())
	for _, key := range needStorage {
		there = there.but(key, nil)
	}
	for name, parameters := range map[string]obj{
		"Missing":     withoutLocation(everything()),
		"NoContainer": backingUp(everything(), obj{"location": "myctpbackups"}),
	} {
		t.Run(name, func(t *testing.T) {
			rsp := run(t, parameters, options{observed: there})
			for _, key := range slices.Concat(needStorage, []resource.Name{usageStorageNetwork, usageContainerStorage}) {
				if isComposed(rsp, key) {
					t.Errorf("%s is composed", key)
				}
			}
			for key := range there {
				if !isComposed(rsp, key) {
					t.Errorf("%s isn't composed", key)
				}
			}
			noEmptyNames(t, rsp)
			if locationMissing(t, rsp) == "" {
				t.Error("no condition says that the location is missing")
			}
			if status(rsp, "backup", "enabled") != "yes" || hasContainerRef(rsp) {
				t.Errorf("status.controlplane.backup: want it enabled and without a containerRef, got %v", status(rsp, "backup"))
			}
			const located = "composed once backup.location names a storage account and a container"
			want := []string{
				"backup-storage-account, backup-container, backup-config and backup-schedule: " + located,
				"backup-role: " + located,
			}
			if diff := cmp.Diff(want, messages(rsp, fnv1.Severity_SEVERITY_NORMAL)); diff != "" {
				t.Errorf("messages (-want +got):\n%s", diff)
			}
		})
	}
}

// Crossplane deletes what is missing from the desired state, and in the mode Full the
// backups go with the storage account. So a location that is taken out takes nothing
// with it: neither the storage nor UXP's access to it. What isn't there waits for a
// location.
func TestLocationTakenOut(t *testing.T) {
	fromOwn := installingFrom(obj{"location": "myctpbackups/uxp", "name": "b1"})
	for source, parameters := range map[string]obj{"OtherSource": everything(), "OwnSource": fromOwn} {
		parameters = backingUp(parameters, obj{"bucketRegion": "northeurope"})
		there := composedBy(t, parameters)
		before := run(t, parameters, options{observed: there})
		for name, tc := range map[string]struct {
			gone   []resource.Name
			usages []resource.Name // that order the deletion of those
		}{
			"AllThere":    {},
			"NoAccount":   {[]resource.Name{keyBackupStorageAccount}, []resource.Name{usageStorageNetwork, usageContainerStorage}},
			"NoContainer": {[]resource.Name{keyBackupContainer}, []resource.Name{usageContainerStorage}},
			"NoConfig":    {[]resource.Name{keyBackupConfig}, nil},
			"NoSchedule":  {[]resource.Name{keyBackupSchedule}, nil},
			"NoRole":      {[]resource.Name{keyBackupRole}, nil},
			"OnlyTheContainer": {
				[]resource.Name{keyBackupStorageAccount, keyBackupConfig, keyBackupSchedule, keyBackupRole},
				[]resource.Name{usageStorageNetwork, usageContainerStorage},
			},
			"OnlyTheConfig": {
				[]resource.Name{keyBackupStorageAccount, keyBackupContainer, keyBackupSchedule, keyBackupRole},
				[]resource.Name{usageStorageNetwork, usageContainerStorage},
			},
		} {
			t.Run(source+"/"+name, func(t *testing.T) {
				observed, want := there, identified(before)
				for _, key := range slices.Concat(tc.gone, tc.usages) {
					observed = observed.but(key, nil)
					delete(want, string(key))
				}
				rsp := run(t, backingUp(parameters, obj{"location": nil, "bucketRegion": nil}), options{observed: observed})
				if slices.Contains(tc.gone, keyBackupStorageAccount) == isComposed(rsp, keyBackupStorageAccount) {
					t.Error("backup-storage-account: composed when it isn't there, or not when it is")
				}
				if diff := cmp.Diff(want, identified(rsp)); diff != "" {
					t.Errorf("composed (-with the location +without):\n%s", diff)
				}
				if got := status(rsp, "backup", "containerRef"); got != "myctpbackups/uxp" {
					t.Errorf("status.controlplane.backup.containerRef: want the container in use, got %v", got)
				}
				if m := locationMissing(t, rsp); !strings.Contains(m, "myctpbackups/uxp") {
					t.Errorf("the message doesn't name the container in use: %q", m)
				}
			})
		}
	}
}

// The role alone still says which storage account is the control plane's own, but
// nothing says which container.
func TestLocationTakenOutWithOnlyTheRole(t *testing.T) {
	sibling := installingFrom(obj{"location": "myctpbackups/other", "name": "b1"})
	there := composedBy(t, sibling)
	for _, key := range []resource.Name{keyBackupStorageAccount, keyBackupContainer, keyBackupConfig, keyBackupSchedule} {
		there = there.but(key, nil)
	}
	rsp := run(t, withoutLocation(sibling), options{observed: there})
	if diff := cmp.Diff(there[keyBackupRole]["spec"], at(rsp, keyBackupRole, "spec")); diff != "" {
		t.Errorf("backup-role (-there +composed):\n%s", diff)
	}
	if m := messages(rsp, fnv1.Severity_SEVERITY_NORMAL); slices.ContainsFunc(m, func(m string) bool { return strings.HasPrefix(m, "backup-source-role") }) {
		t.Errorf("the control plane's own storage account needs no backup-source-role, but it is waited for: %q", m)
	}
	if hasContainerRef(rsp) {
		t.Errorf("status.controlplane.backup.containerRef: want none, got %v", status(rsp, "backup", "containerRef"))
	}
}

// Which storage is in use, the external names say.
func TestStorageInUse(t *testing.T) {
	there := composedBy(t, everything())
	for key, name := range map[resource.Name]string{keyBackupStorageAccount: "otheraccount", keyBackupContainer: "other-container"} {
		there = there.but(key, there[key]["status"].(obj))
		there[key]["metadata"] = with(there[key]["metadata"].(obj), obj{"annotations": obj{externalNameAnnotation: name}})
	}
	storage := func(parameters obj) []any {
		rsp := run(t, parameters, options{observed: there})
		return []any{
			annotation(rsp, keyBackupStorageAccount, externalNameAnnotation),
			annotation(rsp, keyBackupContainer, externalNameAnnotation),
			at(rsp, keyBackupContainer, "spec", "forProvider", "storageAccountNameRef", "name"),
			at(rsp, keyBackupConfig, "spec", "forProvider", "manifest", "spec", "objectStorage", "config", "storage_account"),
			at(rsp, keyBackupConfig, "spec", "forProvider", "manifest", "spec", "objectStorage", "bucket"),
			at(rsp, usageStorageNetwork, "spec", "by", "resourceRef", "name"),
			at(rsp, usageContainerStorage, "spec", "of", "resourceRef", "name"),
			status(rsp, "backup", "containerRef"),
		}
	}
	const account, container = "otheraccount", "other-container"
	want := []any{account, container, account, account, container, account, account, account + "/" + container}
	if diff := cmp.Diff(want, storage(withoutLocation(everything()))); diff != "" {
		t.Errorf("storage without a location (-want +got):\n%s", diff)
	}
	// A location that is set wins.
	want = []any{"myctpbackups", "uxp", "myctpbackups", "myctpbackups", "uxp", "myctpbackups", "myctpbackups", "myctpbackups/uxp"}
	if diff := cmp.Diff(want, storage(everything())); diff != "" {
		t.Errorf("storage with a location (-want +got):\n%s", diff)
	}
}

// Earlier versions composed the storage without names, and Crossplane gave the
// Account one that no storage account can have. What they left stays, and nothing
// takes it for storage in use.
func TestStorageWithoutNames(t *testing.T) {
	const generated = "my-xr-0123456789ab"
	there := composedBy(t, everything()).but(keyBackupRole, nil)
	for _, key := range []resource.Name{keyBackupStorageAccount, keyBackupContainer} {
		there[key]["metadata"].(obj)["annotations"] = obj{externalNameAnnotation: ""}
		there[key]["status"] = obj{}
	}
	there[keyBackupStorageAccount]["metadata"].(obj)["name"] = generated
	dig(there[keyBackupContainer], "spec", "forProvider", "storageAccountNameRef").(map[string]any)["name"] = ""
	storage := dig(there[keyBackupConfig], "spec", "forProvider", "manifest", "spec", "objectStorage").(map[string]any)
	storage["bucket"], storage["config"] = "", obj{"storage_account": ""}

	rsp := run(t, withoutLocation(everything()), options{observed: there})
	for key := range there {
		if !isComposed(rsp, key) {
			t.Errorf("%s isn't composed", key)
		}
	}
	noEmptyNames(t, rsp)
	if m := locationMissing(t, rsp); m == "" || strings.Contains(m, generated) {
		t.Errorf("want a message that doesn't name %s, got %q", generated, m)
	}
	if hasContainerRef(rsp) {
		t.Errorf("status.controlplane.backup.containerRef: want none, got %v", status(rsp, "backup", "containerRef"))
	}
}

// The condition is there only while the backup is on and its location is missing.
func TestNoLocationMissing(t *testing.T) {
	for name, parameters := range map[string]obj{
		"Located":   everything(),
		"BackupOff": with(everything(), obj{"backup": obj{"enabled": "no"}}),
		"NoBackup":  with(everything(), obj{"backup": nil}),
	} {
		for state, observed := range map[string]observations{"First": nil, "Settled": settled()} {
			t.Run(name+"/"+state, func(t *testing.T) {
				if m := locationMissing(t, run(t, parameters, options{observed: observed})); m != "" {
					t.Errorf("the condition says: %q", m)
				}
			})
		}
	}
}
