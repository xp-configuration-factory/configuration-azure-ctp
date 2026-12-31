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

// named has another external name and otherwise the status it had.
func (o observations) named(key resource.Name, external string) observations {
	out := o.but(key, o[key]["status"].(obj))
	out[key]["metadata"] = with(o[key]["metadata"].(obj), obj{"annotations": obj{externalNameAnnotation: external}})
	return out
}

// storageUse is everything that names the storage account or the container: where they
// are in Azure, and which Account the others refer to.
type storageUse struct {
	Account, Container         any // in Azure
	ConfigAccount, ConfigStore any
	ContainerRef               any // in the status
	Of, UsageBy, UsageOf       any // the metadata.name of the Account
}

func storageUseOf(rsp *fnv1.RunFunctionResponse) storageUse {
	config := []string{"spec", "forProvider", "manifest", "spec", "objectStorage"}
	return storageUse{
		Account:       annotation(rsp, keyBackupStorageAccount, externalNameAnnotation),
		Container:     annotation(rsp, keyBackupContainer, externalNameAnnotation),
		ConfigAccount: at(rsp, keyBackupConfig, append(config, "config", "storage_account")...),
		ConfigStore:   at(rsp, keyBackupConfig, append(config, "bucket")...),
		ContainerRef:  status(rsp, "backup", "containerRef"),
		Of:            at(rsp, keyBackupContainer, "spec", "forProvider", "storageAccountNameRef", "name"),
		UsageBy:       at(rsp, usageStorageNetwork, "spec", "by", "resourceRef", "name"),
		UsageOf:       at(rsp, usageContainerStorage, "spec", "of", "resourceRef", "name"),
	}
}

// using is the storageUse of a backup that goes to this container, whose Account has
// the metadata.name object.
func using(account, container, object string) storageUse {
	return storageUse{account, container, account, container, account + "/" + container, object, object, object}
}

// Without a location, the storage in use is what the provider reports. The external
// name can be one that never got its storage account, and counts only while nothing is
// reported.
func TestStorageInUse(t *testing.T) {
	there := composedBy(t, everything()).named(keyBackupStorageAccount, "otheraccount").named(keyBackupContainer, "other-container")
	silent := there.but(keyBackupStorageAccount, obj{}).but(keyBackupContainer, obj{}).but(keyBackupRole, nil)
	for name, tc := range map[string]struct {
		observed observations
		want     storageUse
	}{
		"Reported": {there, using("myctpbackups", "uxp", "myctpbackups")},
		"Silent":   {silent, using("otheraccount", "other-container", "myctpbackups")},
	} {
		t.Run(name, func(t *testing.T) {
			got := storageUseOf(run(t, withoutLocation(everything()), options{observed: tc.observed}))
			if diff := cmp.Diff(tc.want, got); diff != "" {
				t.Errorf("storage (-want +got):\n%s", diff)
			}
		})
	}
}

// locationImmutable is the message of the condition BackupLocationImmutable, or empty
// without one.
func locationImmutable(t *testing.T, rsp *fnv1.RunFunctionResponse) string {
	t.Helper()
	conditions, _ := status(rsp, "conditions").([]any)
	for _, c := range conditions {
		if dig(c, "type") != "BackupLocationImmutable" {
			continue
		}
		if diff := cmp.Diff([]any{"True", "ImmutableField"}, []any{dig(c, "status"), dig(c, "reason")}); diff != "" {
			t.Errorf("status and reason of the condition (-want +got):\n%s", diff)
		}
		message, _ := dig(c, "message").(string)
		return message
	}
	return ""
}

// Azure renames neither, and storage that is left behind keeps the resource group of the
// network. So a location that is changed changes nothing but the condition, in any mode:
// what is composed is what is composed for the location before.
func TestLocationChanged(t *testing.T) {
	before := backingUp(everything(), obj{"bucketRegion": "northeurope"})
	for _, mode := range []string{modeFull, modeProvision, modeObserveOnly, modeDeprovision} {
		before := with(before, obj{"managementMode": mode})
		there := composedBy(t, before)
		// What an earlier version of the function did to the storage: the provider refused
		// it, but the specs have it.
		renamed := there.named(keyBackupStorageAccount, "newbackups").named(keyBackupContainer, "new")
		renamed[keyBackupStorageAccount]["spec"] = obj{"forProvider": obj{"location": "eastus"}}
		renamed[keyBackupStorageAccount]["status"] = obj{"atProvider": obj{"id": ownAccount, "location": "northeurope"}}
		for state, observed := range map[string]observations{
			"AllThere":            there,
			"Renamed":             renamed,
			"NoAccount":           there.but(keyBackupStorageAccount, nil),
			"AccountSilent":       there.but(keyBackupStorageAccount, obj{}),
			"NoConfig":            there.but(keyBackupConfig, nil),
			"NoRole":              there.but(keyBackupRole, nil),
			"AccountSilentNoRole": there.but(keyBackupStorageAccount, obj{}).but(keyBackupRole, nil),
		} {
			want := run(t, before, options{observed: observed})
			for _, location := range []string{"newbackups/new", "newbackups/uxp", "myctpbackups/new"} {
				t.Run(mode+"/"+state+"/"+location, func(t *testing.T) {
					rsp := run(t, backingUp(before, obj{"location": location, "bucketRegion": "eastus"}), options{observed: observed})
					wanted := identified(want)
					if state == "NoAccount" {
						// Nothing says any more which region it was in.
						dig(wanted[string(keyBackupStorageAccount)], "spec", "forProvider").(map[string]any)["location"] = "eastus"
					}
					if diff := cmp.Diff(wanted, identified(rsp)); diff != "" {
						t.Errorf("composed (-for the location before +now):\n%s", diff)
					}
					if got := status(rsp, "backup", "containerRef"); got != "myctpbackups/uxp" {
						t.Errorf("status.controlplane.backup.containerRef: want the container in use, got %v", got)
					}
					m := locationImmutable(t, rsp)
					if !strings.Contains(m, "myctpbackups/uxp") || !strings.Contains(m, location) {
						t.Errorf("the message doesn't name both locations: %q", m)
					}
				})
			}
		}
	}
}

// The container of the location before isn't there yet. In the same storage account the
// new one takes its place. In another one it doesn't: the storage account stays.
func TestLocationChangedWithoutContainer(t *testing.T) {
	there := composedBy(t, everything())
	for name, tc := range map[string]struct {
		observed  observations
		location  string
		want      storageUse
		immutable bool
	}{
		"NewContainer":       {there.but(keyBackupContainer, obj{}), "myctpbackups/new", using("myctpbackups", "new", "myctpbackups"), false},
		"NewAccount":         {there.but(keyBackupContainer, obj{}), "newbackups/new", using("myctpbackups", "uxp", "myctpbackups"), true},
		"NewAccountOnlyRole": {there.but(keyBackupContainer, obj{}).but(keyBackupStorageAccount, obj{}), "newbackups/new", using("myctpbackups", "uxp", "myctpbackups"), true},
		"NothingButAccount": {
			there.but(keyBackupContainer, nil).but(keyBackupConfig, nil), "newbackups/new", using("myctpbackups", "new", "myctpbackups"), true,
		},
	} {
		t.Run(name, func(t *testing.T) {
			rsp := run(t, backingUp(everything(), obj{"location": tc.location}), options{observed: tc.observed})
			if diff := cmp.Diff(tc.want, storageUseOf(rsp)); diff != "" {
				t.Errorf("storage (-want +got):\n%s", diff)
			}
			if m := locationImmutable(t, rsp); (m != "") != tc.immutable {
				t.Errorf("condition BackupLocationImmutable: want %v, got %q", tc.immutable, m)
			}
		})
	}
}

// Azure has refused the storage account, for one because somebody else has its name, or
// an earlier version composed it without a location. Then no storage is in use, and the
// location that the user sets has to work. Crossplane never renames the Account, so what
// refers to it goes by the name that it has.
func TestLocationSetBeforeStorage(t *testing.T) {
	const generated = "my-xr-0123456789ab"
	parameters := backingUp(everything(), obj{"location": "newbackups/new", "bucketRegion": "eastus"})
	taken := composedBy(t, everything()).but(keyBackupRole, nil).but(keyBackupStorageAccount, obj{}).but(keyBackupContainer, obj{})
	// The provider looks the name of the storage account up once, and keeps it.
	taken[keyBackupContainer]["spec"] = obj{"forProvider": obj{"storageAccountName": "myctpbackups"}}
	resolved := taken.but(keyBackupContainer, obj{})
	resolved[keyBackupContainer]["spec"] = obj{"forProvider": obj{"storageAccountName": "newbackups"}}
	nameless := taken.named(keyBackupStorageAccount, "").named(keyBackupContainer, "")
	nameless[keyBackupStorageAccount]["metadata"].(obj)["name"] = generated
	nameless[keyBackupContainer]["spec"] = obj{"forProvider": obj{"storageAccountNameRef": obj{"name": ""}}}

	for name, tc := range map[string]struct {
		observed observations
		object   string
		policy   any
	}{
		"NameTaken":    {taken, "myctpbackups", obj{"resolve": "Always"}},
		"NameResolved": {resolved, "myctpbackups", nil},
		"Nameless":     {nameless, generated, nil},
	} {
		t.Run(name, func(t *testing.T) {
			rsp := run(t, parameters, options{observed: tc.observed})
			if diff := cmp.Diff(using("newbackups", "new", tc.object), storageUseOf(rsp)); diff != "" {
				t.Errorf("storage (-want +got):\n%s", diff)
			}
			if got := at(rsp, keyBackupStorageAccount, "spec", "forProvider", "location"); got != "eastus" {
				t.Errorf("region of the storage account: want eastus, got %v", got)
			}
			if diff := cmp.Diff(tc.policy, at(rsp, keyBackupContainer, "spec", "forProvider", "storageAccountNameRef", "policy")); diff != "" {
				t.Errorf("policy of the reference to the storage account (-want +got):\n%s", diff)
			}
			if m := locationImmutable(t, rsp); m != "" {
				t.Errorf("no storage is in use, but the condition says: %q", m)
			}
		})
	}
}

// An earlier version renamed the storage when the location changed, and the provider
// has restarted since: the Account is for a new storage account, and the Container is
// still in the one before, with the backups. That one is in use, whatever the XR says
// now, and so is the role for it. Putting its location back clears the condition.
func TestContainerInOtherAccount(t *testing.T) {
	newAccount := strings.Replace(ownAccount, "myctpbackups", "newbackups", 1)
	parameters := backingUp(everything(), obj{"schedule": "@hourly"})
	there := composedBy(t, parameters).named(keyBackupStorageAccount, "newbackups").
		but(keyBackupStorageAccount, obj{"atProvider": obj{"id": newAccount}})
	// Only its spec has the new storage account: Azure can't change a role.
	there[keyBackupRole]["spec"] = obj{"forProvider": obj{"principalId": "backup-principal", "scope": newAccount}}

	for state, observed := range map[string]observations{
		"AllThere":      there,
		"NoRole":        there.but(keyBackupRole, nil),
		"AccountSilent": there.but(keyBackupStorageAccount, obj{}),
		"NoAccount":     there.but(keyBackupStorageAccount, nil),
	} {
		for name, tc := range map[string]struct {
			container string // that the Container reports
			location  any    // the XR's
			immutable bool
		}{
			"PutBack":               {"uxp", "myctpbackups/uxp", false},
			"PutBackOtherContainer": {"new", "myctpbackups/uxp", true},
			"NotPutBack":            {"uxp", "newbackups/uxp", true},
			"NotPutBackBoth":        {"new", "newbackups/new", true},
			"Third":                 {"uxp", "thirdbackups/third", true},
			"TakenOut":              {"uxp", nil, false},
		} {
			t.Run(state+"/"+name, func(t *testing.T) {
				observed := observed.but(keyBackupContainer, containerIn("myctpbackups", tc.container)).named(keyBackupContainer, tc.container)
				rsp := run(t, backingUp(parameters, obj{"location": tc.location}), options{observed: observed})
				want := using("myctpbackups", tc.container, "myctpbackups")
				if state == "NoAccount" && tc.location == nil {
					// Without a location, a part that is missing isn't composed.
					want.Account, want.UsageBy, want.UsageOf = nil, nil, nil
				}
				if diff := cmp.Diff(want, storageUseOf(rsp)); diff != "" {
					t.Errorf("storage (-want +got):\n%s", diff)
				}
				scope := any(ownAccount)
				if state == "NoRole" && tc.location == nil {
					scope = nil
				}
				if got := at(rsp, keyBackupRole, "spec", "forProvider", "scope"); got != scope {
					t.Errorf("scope of backup-role: want %v, got %v", scope, got)
				}
				m := locationImmutable(t, rsp)
				if (m != "") != tc.immutable {
					t.Errorf("condition BackupLocationImmutable: want %v, got %q", tc.immutable, m)
				}
				if tc.immutable && (!strings.HasSuffix(m, "back to myctpbackups/"+tc.container+".") || !strings.Contains(m, tc.location.(string))) {
					t.Errorf("the message doesn't name both locations: %q", m)
				}
			})
		}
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

// The conditions about the location are there only while the backup is on and its
// location is missing or another one than that of the storage in use.
func TestNoLocationCondition(t *testing.T) {
	for name, parameters := range map[string]obj{
		"Located":   everything(),
		"BackupOff": with(everything(), obj{"backup": obj{"enabled": "no"}}),
		"Off":       backingUp(everything(), obj{"enabled": "no", "location": "newbackups/new"}),
		"NoBackup":  with(everything(), obj{"backup": nil}),
	} {
		for state, observed := range map[string]observations{"First": nil, "Settled": settled()} {
			t.Run(name+"/"+state, func(t *testing.T) {
				rsp := run(t, parameters, options{observed: observed})
				if m := locationMissing(t, rsp) + locationImmutable(t, rsp); m != "" {
					t.Errorf("the condition says: %q", m)
				}
			})
		}
	}
}
