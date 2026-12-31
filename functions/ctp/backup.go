package main

import (
	"cmp"
	"strings"

	"k8s.io/utils/ptr"

	"github.com/crossplane/function-sdk-go/resource"

	kubernetesv1alpha1 "dev.upbound.io/models/io/crossplane/m/kubernetes/v1alpha1"
	storagev1beta1 "dev.upbound.io/models/io/upbound/m/azure/storage/v1beta1"
)

const backupAPI = "admin.uxp.upbound.io/v1beta1"

// backup is the storage account and the container for UXP's backups, and their
// configuration in the cluster. The Objects don't wait for UXP: they fail until it
// has installed its CRDs, and provider-kubernetes tries again.
type backup struct{ noValidate }

func (backup) Build(in *input) (built, error) {
	if !in.backup.enabled {
		return built{}, nil
	}
	models := map[resource.Name]any{
		keyBackupStorageAccount: backupStorageAccount(in),
		keyBackupContainer:      backupContainer(in),
		keyBackupConfig:         backupConfig(in, backupConfigName(in), in.backup.location),
		keyBackupRBAC:           object(in, storeConfigsRole()),
		keyBackupRBACBinding:    object(in, storeConfigsRoleBinding()),
	}
	if in.backup.schedule != "" {
		models[keyBackupSchedule] = object(in, map[string]any{
			"apiVersion": backupAPI,
			"kind":       "BackupSchedule",
			"metadata":   map[string]any{"name": in.id + "-schedule"},
			"spec": map[string]any{
				"schedule":  in.backup.schedule,
				"configRef": map[string]any{"name": backupConfigName(in)},
				// These can run again in the control plane that is restored from
				// the backup: a Restore puts an older state back, a Backup or a
				// BackupSchedule saves a snapshot of the half-restored state.
				"excludedResources": []any{
					"backups.admin.uxp.upbound.io",
					"backupschedules.admin.uxp.upbound.io",
					"restores.admin.uxp.upbound.io",
				},
			},
		})
	}
	messages := gate(in, models, in.backup.located, locationSet,
		keyBackupStorageAccount, keyBackupContainer, keyBackupConfig, keyBackupSchedule)
	resources, err := toComposedResources(in, models)
	return built{resources: resources, edges: backupStorageEdges(models), messages: messages}, err
}

// locationSet is what a gate waits for that backup.location opens.
const locationSet = "backup.location names a storage account and a container"

// backupStorageEdges order the deletion of what is composed of the storage. Without
// a location there may be no name for the rest.
func backupStorageEdges(models map[resource.Name]any) []usageEdge {
	if models[keyBackupStorageAccount] == nil {
		return nil
	}
	edges := []usageEdge{{
		Key: "usage-backup-storage-network", Of: keyNetwork, By: keyBackupStorageAccount,
		Reason: "Backup StorageAccount must be deleted before the network's resource group",
	}}
	if models[keyBackupContainer] != nil {
		edges = append(edges, usageEdge{
			Key: "usage-backup-container-storage", Of: keyBackupStorageAccount, By: keyBackupContainer,
			Reason: "Backup Container must be deleted before its StorageAccount",
		})
	}
	return edges
}

// readStorage finds the storage that is in use, and makes it the location when the XR
// has none, or another one. The provider moves neither a storage account nor a
// container. An account that was left behind would keep the network's resource group
// from being deleted, and one that was replaced would take the backups with it. So
// everything goes on with the storage in use.
//
// It comes after backupGrant, whose scope is the Account's storage account, and makes
// it that of the one in use.
func (in *input) readStorage() {
	in.backup.accountObject = in.observedString(keyBackupStorageAccount, "metadata.name")

	// What the provider reports exists in Azure. The external name can be one that the
	// provider has refused, or that it never got a storage account for.
	reported := blobContainer{
		account: in.observedString(keyBackupContainer, "status.atProvider.storageAccountName"),
		// The ID is the container's URL.
		container: lastSegment(in.observedString(keyBackupContainer, "status.atProvider.id")),
	}
	// The Account can be for another storage account than the Container: earlier versions
	// renamed it with the location, and the provider created the new one when it
	// restarted. The backups are where the container is.
	if reported.account == "" || reported.container == "" {
		reported.account = cmp.Or(accountOf(in.backupGrant.scope), reported.account)
	}
	// Both storage accounts were made in the network's resource group, so their IDs differ
	// in the name only.
	if scope := in.backupGrant.scope; scope != "" {
		in.backupGrant.scope = strings.TrimSuffix(scope, accountOf(scope)) + reported.account
	}

	location := in.backup.location
	otherAccount := reported.account != "" && reported.account != location.account
	otherContainer := reported.container != "" && reported.container != location.container
	if in.backup.located && !otherAccount && !otherContainer {
		return
	}

	// Earlier versions left the external names empty when they had no location, and such
	// a resource goes by its own name.
	const config = "spec.forProvider.manifest.spec.objectStorage"
	in.backup.location = blobContainer{
		account: cmp.Or(
			reported.account,
			in.observedString(keyBackupStorageAccount, "metadata.annotations["+externalNameAnnotation+"]"),
			in.backup.accountObject,
			in.observedString(keyBackupContainer, "spec.forProvider.storageAccountNameRef.name"),
			in.observedString(keyBackupConfig, config+".config.storage_account"),
		),
		container: cmp.Or(
			reported.container,
			in.observedString(keyBackupContainer, "metadata.annotations["+externalNameAnnotation+"]"),
			in.observedString(keyBackupConfig, config+".bucket"),
			in.observedString(keyBackupContainer, "metadata.name"),
			location.container,
		),
	}
	in.backup.region = cmp.Or(
		in.observedString(keyBackupStorageAccount, "status.atProvider.location"),
		in.observedString(keyBackupStorageAccount, "spec.forProvider.location"),
		in.backup.region,
	)
	if in.backup.located {
		in.backup.refused = location
	}
}

func backupConfigName(in *input) string { return in.id + "-backup" }

// backupStoragePolicies are the management policies of the storage account and
// its container. Full deletes them like everything else: they are in the resource
// group of the network, which Azure doesn't delete while something is in it. No
// other mode deletes them, so the backups survive.
func backupStoragePolicies(in *input) []string {
	if in.managementMode == modeDeprovision {
		// Create stays as on every other resource, so that a missing account doesn't
		// keep the XR from becoming ready.
		return []string{"Observe", "Create"}
	}
	return in.managementPolicies()
}

func backupStorageAccount(in *input) *storagev1beta1.Account {
	return &storagev1beta1.Account{
		Metadata: annotated(map[string]string{externalNameAnnotation: in.backup.location.account}),
		Spec: &storagev1beta1.AccountSpec{
			ManagementPolicies: policyItems[storagev1beta1.AccountSpecManagementPoliciesItem](backupStoragePolicies(in)),
			ProviderConfigRef:  azureProviderConfig[storagev1beta1.AccountSpecProviderConfigRef](in),
			ForProvider: &storagev1beta1.AccountSpecForProvider{
				// It may be in another region than its resource group.
				Location: ptr.To(in.backup.region),
				ResourceGroupNameSelector: &storagev1beta1.AccountSpecForProviderResourceGroupNameSelector{
					MatchLabels: inNetworkResourceGroup(in),
				},
				AccountTier:            ptr.To("Standard"),
				AccountReplicationType: ptr.To("LRS"),
				AccountKind:            ptr.To("StorageV2"),
			},
		},
	}
}

func backupContainer(in *input) *storagev1beta1.Container {
	account := &storagev1beta1.ContainerSpecForProviderStorageAccountNameRef{
		Name: ptr.To(in.accountObjectName()),
	}
	// The provider looks the name of the storage account up once. It may have done so
	// for a location that never got its storage account. Once there is a container, the
	// provider refuses another one.
	resolved := in.observedString(keyBackupContainer, "spec.forProvider.storageAccountName")
	if resolved != "" && resolved != in.backup.location.account && in.observedString(keyBackupContainer, "status.atProvider.id") == "" {
		account.Policy = &storagev1beta1.ContainerSpecForProviderStorageAccountNameRefPolicy{
			Resolve: ptr.To(storagev1beta1.ContainerSpecForProviderStorageAccountNameRefPolicyResolveAlways),
		}
	}
	return &storagev1beta1.Container{
		Metadata: annotated(map[string]string{externalNameAnnotation: in.backup.location.container}),
		Spec: &storagev1beta1.ContainerSpec{
			ManagementPolicies: policyItems[storagev1beta1.ContainerSpecManagementPoliciesItem](backupStoragePolicies(in)),
			ProviderConfigRef:  azureProviderConfig[storagev1beta1.ContainerSpecProviderConfigRef](in),
			ForProvider: &storagev1beta1.ContainerSpecForProvider{
				StorageAccountNameRef: account,
				ContainerAccessType:   ptr.To("private"),
			},
		},
	}
}

// backupConfig tells UXP where a container is. InjectedIdentity is the managed
// identity of UXP's controller.
//
// The key is storage_account, that of thanos-io/objstore, which gets the config as
// it is. UXP's own error message says storage_account_name.
//
// user_assigned_id has to stay unset. With it objstore asks the metadata service of
// the virtual machine for a token, which is for an identity that is attached to the
// machine. Without it objstore takes the token that AKS workload identity gives to
// the pod (backupaccess.go).
func backupConfig(in *input, name string, at blobContainer) *kubernetesv1alpha1.Object {
	return object(in, map[string]any{
		"apiVersion": backupAPI,
		"kind":       "BackupConfig",
		"metadata":   map[string]any{"name": name},
		"spec": map[string]any{
			"objectStorage": map[string]any{
				"provider":    "Azure",
				"bucket":      at.container,
				"credentials": map[string]any{"source": "InjectedIdentity"},
				"config":      map[string]any{"storage_account": at.account},
			},
		},
	})
}

// configured is the container of the BackupConfig key as it is in the cluster.
func (in *input) configured(key resource.Name) blobContainer {
	const storage = "status.atProvider.manifest.spec.objectStorage"
	return blobContainer{
		account:   in.observedString(key, storage+".config.storage_account"),
		container: in.observedString(key, storage+".bucket"),
	}
}

const storeConfigsRoleName = "upbound-backup-storeconfigs"

// storeConfigsRole lets UXP's controller read StoreConfigs. A backup exports
// every Crossplane resource, and the role that the chart gives the controller
// leaves these out, so without it a backup fails.
func storeConfigsRole() map[string]any {
	return map[string]any{
		"apiVersion": "rbac.authorization.k8s.io/v1",
		"kind":       "ClusterRole",
		"metadata":   map[string]any{"name": storeConfigsRoleName},
		"rules": []any{
			map[string]any{
				"apiGroups": []any{"secrets.crossplane.io"},
				"resources": []any{"storeconfigs"},
				"verbs":     []any{"get", "list"},
			},
		},
	}
}

func storeConfigsRoleBinding() map[string]any {
	return map[string]any{
		"apiVersion": "rbac.authorization.k8s.io/v1",
		"kind":       "ClusterRoleBinding",
		"metadata":   map[string]any{"name": storeConfigsRoleName},
		"roleRef": map[string]any{
			"apiGroup": "rbac.authorization.k8s.io",
			"kind":     "ClusterRole",
			"name":     storeConfigsRoleName,
		},
		"subjects": []any{
			map[string]any{"kind": "ServiceAccount", "name": uxpController, "namespace": uxpNamespace},
		},
	}
}
