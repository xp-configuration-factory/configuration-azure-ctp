package main

import (
	"testing"

	"github.com/google/go-cmp/cmp"
)

// The role needs two values that Azure assigns, and the provider can't look them
// up. Without one of them there is no role, but one that is there keeps its own.
// For another value it goes: Azure can't change it.
func TestBackupRoleWaitsForItsValues(t *testing.T) {
	const accounts = resourceGroup + "/providers/Microsoft.Storage/storageAccounts/"
	granted := obj{"principalId": "backup-principal", "scope": accounts + "myctpbackups", "roleDefinitionName": "Storage Blob Data Contributor"}
	noPrincipal, noAccount := obj{"atProvider": obj{"clientId": "backup-client"}}, obj{}
	newPrincipal, newAccount := obj{"atProvider": obj{"principalId": "new"}}, obj{"atProvider": obj{"id": accounts + "new"}}
	first, there := settled().but(keyBackupRole, nil), installed(t)
	cases := map[string]struct {
		observed observations
		want     any
	}{
		"Both":        {first, granted},
		"NoPrincipal": {first.but(keyBackupIdentity, noPrincipal), nil},
		"NoAccount":   {first.but(keyBackupStorageAccount, noAccount), nil},
		"NotCreated":  {first.but(keyBackupIdentity, nil).but(keyBackupStorageAccount, nil), nil},

		"InstalledNoPrincipal":   {there.but(keyBackupIdentity, noPrincipal), granted},
		"InstalledNoAccount":     {there.but(keyBackupStorageAccount, noAccount), granted},
		"InstalledNeither":       {there.but(keyBackupIdentity, nil).but(keyBackupStorageAccount, nil), granted},
		"InstalledNewPrincipal":  {there.but(keyBackupIdentity, newPrincipal), nil},
		"ThenGoneOnNewPrincipal": {there.but(keyBackupIdentity, newPrincipal).but(keyBackupRole, nil), with(granted, obj{"principalId": "new"})},
		"InstalledNewAccount":    {there.but(keyBackupStorageAccount, newAccount).but(keyBackupContainer, obj{}), nil},
		"ThenGoneOnNewAccount": {
			there.but(keyBackupStorageAccount, newAccount).but(keyBackupContainer, obj{}).but(keyBackupRole, nil),
			with(granted, obj{"scope": accounts + "new"}),
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			rsp := run(t, everything(), options{observed: tc.observed})
			if diff := cmp.Diff(tc.want, at(rsp, keyBackupRole, "spec", "forProvider")); diff != "" {
				t.Errorf("role (-want +got):\n%s", diff)
			}
		})
	}
}

// The service account is patched before the identity has a client id, gets it as
// soon as there is one, and keeps it.
func TestBackupServiceAccountNamesTheIdentity(t *testing.T) {
	cases := map[string]struct {
		observed    observations
		annotations any
		status      any
	}{
		"Reported": {settled(), obj{"azure.workload.identity/client-id": "backup-client"}, "backup-client"},
		"NotYet":   {settled().but(keyBackupIdentity, obj{}), obj{}, nil},
		"Lost":     {installed(t).but(keyBackupIdentity, obj{}), obj{"azure.workload.identity/client-id": "backup-client"}, "backup-client"},
		"New":      {installed(t).but(keyBackupIdentity, obj{"atProvider": obj{"clientId": "new"}}), obj{"azure.workload.identity/client-id": "new"}, "new"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			rsp := run(t, everything(), options{observed: tc.observed})
			if diff := cmp.Diff(tc.annotations, at(rsp, keyBackupServiceAccount, "spec", "forProvider", "manifest", "metadata", "annotations")); diff != "" {
				t.Errorf("annotations (-want +got):\n%s", diff)
			}
			if got := status(rsp, "backup", "identityClientId"); got != tc.status {
				t.Errorf("status: want %v, got %v", tc.status, got)
			}
		})
	}
}

// The key is storage_account. An additional user_assigned_id would turn workload
// identity off.
func TestBackupStorage(t *testing.T) {
	rsp := run(t, everything(), options{observed: settled()})
	config := func(name, account, container string) obj {
		return obj{
			"apiVersion": "admin.uxp.upbound.io/v1beta1", "kind": "BackupConfig", "metadata": obj{"name": name},
			"spec": obj{"objectStorage": obj{
				"provider": "Azure", "bucket": container, "credentials": obj{"source": "InjectedIdentity"}, "config": obj{"storage_account": account},
			}},
		}
	}
	want := []any{config("my-ctp-backup", "myctpbackups", "uxp"), config("my-ctp-backup-source", "oldbackups", "uxp-old")}
	got := []any{
		at(rsp, keyBackupConfig, "spec", "forProvider", "manifest"),
		at(rsp, keyBackupSourceConfig, "spec", "forProvider", "manifest"),
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("BackupConfigs (-want +got):\n%s", diff)
	}
}

// The issuer is the cluster's, also when it changes. The credential keeps its own
// only while the cluster reports none.
func TestBackupFederationIssuer(t *testing.T) {
	cases := map[string]struct {
		cluster obj
		want    any
	}{
		"Reported": {reports(keyCluster), "https://issuer.example.org/"},
		"Lost":     {obj{}, "https://issuer.example.org/"},
		"New":      {obj{"aks": obj{"oidcUrl": "https://new.example.org/"}}, "https://new.example.org/"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			rsp := run(t, everything(), options{observed: installed(t).but(keyCluster, tc.cluster)})
			if got := at(rsp, keyBackupFederation, "spec", "forProvider", "issuer"); got != tc.want {
				t.Errorf("issuer: want %v, got %v", tc.want, got)
			}
		})
	}
}
