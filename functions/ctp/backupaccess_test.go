package main

import (
	"testing"

	"github.com/google/go-cmp/cmp"
)

// The role needs two values that Azure assigns, and the provider can't look them
// up. Without one of them there is no role.
func TestBackupRoleWaitsForItsValues(t *testing.T) {
	account := resourceGroup + "/providers/Microsoft.Storage/storageAccounts/myctpbackups"
	granted := obj{"principalId": "backup-principal", "scope": account, "roleDefinitionName": "Storage Blob Data Contributor"}
	cases := map[string]struct {
		observed observations
		want     any
	}{
		"Both":        {settled(), granted},
		"NoPrincipal": {settled().but(keyBackupIdentity, obj{"atProvider": obj{"clientId": "backup-client"}}), nil},
		"NoAccount":   {settled().but(keyBackupStorageAccount, obj{}), nil},
		"NotCreated":  {settled().but(keyBackupIdentity, nil).but(keyBackupStorageAccount, nil), nil},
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

// The service account is patched before the identity has a client id, and gets it
// as soon as there is one.
func TestBackupServiceAccountNamesTheIdentity(t *testing.T) {
	cases := map[string]struct {
		observed    observations
		annotations any
		status      any
	}{
		"Reported": {settled(), obj{"azure.workload.identity/client-id": "backup-client"}, "backup-client"},
		"NotYet":   {settled().but(keyBackupIdentity, obj{}), obj{}, nil},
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

// The account has another key in a Restore than in a BackupConfig. An additional
// user_assigned_id would turn workload identity off.
func TestBackupStorage(t *testing.T) {
	rsp := run(t, everything(), options{observed: settled()})
	storage := func(container string, config obj) obj {
		return obj{"provider": "Azure", "bucket": container, "credentials": obj{"source": "InjectedIdentity"}, "config": config}
	}
	manifest := []string{"spec", "forProvider", "manifest", "spec"}
	want := []any{
		storage("uxp", obj{"storage_account": "myctpbackups"}),
		storage("uxp-old", obj{"endpoint": "oldbackups.blob.core.windows.net"}),
	}
	got := []any{
		at(rsp, keyBackupConfig, append(manifest, "objectStorage")...),
		at(rsp, keyBackupRestore, append(manifest, "backupLocation")...),
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("storage of the BackupConfig and of the Restore (-want +got):\n%s", diff)
	}
}
