package main

import (
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/crossplane/function-sdk-go/resource"
)

// What isn't <storage account>/<container> is as good as none.
func TestParseBlobContainer(t *testing.T) {
	for location, want := range map[string]blobContainer{
		"myctpbackups/uxp-backups": {"myctpbackups", "uxp-backups"},
		"0a/-":                     {"0a", "-"},
		"":                         {},
		"myctpbackups":             {},
		"myctpbackups/":            {},
		"/uxp-backups":             {},
		"my-ctp-backups/uxp":       {},
		"MyCtpBackups/uxp":         {},
		"myctpbackups/UXP":         {},
		"myctpbackups/uxp_backups": {},
		"myctpbackups/uxp/daily":   {},
		"myctpbackups/uxp ":        {},
		"https://myctpbackups/uxp": {},
	} {
		if got := parseBlobContainer(location); got != want {
			t.Errorf("container of %q: want %v, got %v", location, want, got)
		}
	}
}

// There is nothing to restore from a location that is no container.
func TestMalformedRestoreLocation(t *testing.T) {
	rsp := run(t, installingFrom(obj{"location": "oldbackups", "name": "b1"}), options{observed: settled()})
	for _, key := range []resource.Name{keyBackupRestore, keyBackupSourceConfig, keyBackupSourceRole} {
		if isComposed(rsp, key) {
			t.Errorf("%s is composed", key)
		}
	}
}

// The defaults that don't depend on the XRD.
func TestDefaults(t *testing.T) {
	rsp := run(t, obj{"id": "my-ctp", "location": "westeurope", "nodes": obj{"availabilityZones": []any{}}}, options{})
	want := obj{
		"network": obj{
			"id": "my-ctp", "region": "westeurope", "providerConfigName": "default", "managementPolicies": []any{"*"},
			"addressRange": "10.224.0.0/16", "generalSubnetRange": "10.224.0.0/24",
		},
		"aks": obj{
			"id": "my-ctp", "region": "westeurope", "providerConfigName": "default", "managementPolicies": []any{"*"},
			"version": "1.34", "nodes": obj{"count": 2.0, "instanceType": "Standard_D2s_v3"},
		},
		"uxp": "2.2.1-up.1",
	}
	got := obj{
		"network": at(rsp, keyNetwork, "spec", "parameters"),
		"aks":     at(rsp, keyCluster, "spec", "parameters"),
		"uxp":     at(rsp, keyUXPRelease, "spec", "forProvider", "chart", "version"),
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("defaults (-want +got):\n%s", diff)
	}
}

// The storage account is where the cluster is, unless the XR says otherwise.
func TestBackupRegion(t *testing.T) {
	for region, want := range map[string]string{"": "westeurope", "northeurope": "northeurope"} {
		backup := with(everything()["backup"].(obj), obj{"bucketRegion": region})
		rsp := run(t, with(everything(), obj{"backup": backup}), options{})
		if got := at(rsp, keyBackupStorageAccount, "spec", "forProvider", "location"); got != want {
			t.Errorf("bucketRegion %q: want %v, got %v", region, want, got)
		}
	}
}
