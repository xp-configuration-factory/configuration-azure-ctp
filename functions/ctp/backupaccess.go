package main

import (
	"strings"

	"k8s.io/utils/ptr"

	"github.com/crossplane/function-sdk-go/resource"

	managedidentityv1beta1 "dev.upbound.io/models/io/upbound/m/azure/managedidentity/v1beta1"
)

// The webhook of AKS workload identity gives a token to the pods that have this
// label and whose service account names the client id of an identity.
const (
	workloadIdentityLabel    = "azure.workload.identity/use"
	workloadIdentityClientID = "azure.workload.identity/client-id"
)

// backupAccess gives UXP's controller access to the storage account of its
// backups: a managed identity that its service account acts as, through AKS
// workload identity. It also restores a backup, which needs that access.
type backupAccess struct{ noValidate }

func (backupAccess) Build(in *input) (built, error) {
	if !in.backup.enabled {
		return built{}, nil
	}
	restores := in.backup.restoreFrom != blobContainer{} && in.backup.restoreName != ""
	if !in.deployed[keyUXPRelease] || in.oidcIssuer == "" {
		return built{messages: []string{backupAccessWaits(in, restores)}}, nil
	}

	serviceAccountAnnotations := map[string]any{}
	if in.backupClientID != "" {
		serviceAccountAnnotations[workloadIdentityClientID] = in.backupClientID
	}
	models := map[resource.Name]any{
		keyBackupIdentity: &managedidentityv1beta1.UserAssignedIdentity{
			Spec: &managedidentityv1beta1.UserAssignedIdentitySpec{
				ProviderConfigRef: azureProviderConfig[managedidentityv1beta1.UserAssignedIdentitySpecProviderConfigRef](in),
				ForProvider: &managedidentityv1beta1.UserAssignedIdentitySpecForProvider{
					Name:     ptr.To(in.objectName(keyBackupIdentity)),
					Location: ptr.To(in.location),
					ResourceGroupNameSelector: &managedidentityv1beta1.UserAssignedIdentitySpecForProviderResourceGroupNameSelector{
						MatchLabels: inNetworkResourceGroup(in),
					},
				},
			},
		},
		// Azure trusts a token that this cluster issued for UXP's controller.
		keyBackupFederation: &managedidentityv1beta1.FederatedIdentityCredential{
			Spec: &managedidentityv1beta1.FederatedIdentityCredentialSpec{
				ProviderConfigRef: azureProviderConfig[managedidentityv1beta1.FederatedIdentityCredentialSpecProviderConfigRef](in),
				ForProvider: &managedidentityv1beta1.FederatedIdentityCredentialSpecForProvider{
					ResourceGroupNameSelector: &managedidentityv1beta1.FederatedIdentityCredentialSpecForProviderResourceGroupNameSelector{
						MatchLabels: inNetworkResourceGroup(in),
					},
					ParentIDRef: &managedidentityv1beta1.FederatedIdentityCredentialSpecForProviderParentIDRef{
						Name: ptr.To(in.objectName(keyBackupIdentity)),
					},
					Audience: &[]string{"api://AzureADTokenExchange"},
					Issuer:   ptr.To(in.oidcIssuer),
					Subject:  ptr.To("system:serviceaccount:" + uxpNamespace + ":" + uxpController),
				},
			},
		},
		// These two patch what the chart of UXP installed: the first gives the
		// controller its identity, the second labels its pods for the webhook, which
		// also restarts them.
		keyBackupServiceAccount: object(in, map[string]any{
			"apiVersion": "v1",
			"kind":       "ServiceAccount",
			"metadata": map[string]any{
				"name":        uxpController,
				"namespace":   uxpNamespace,
				"annotations": serviceAccountAnnotations,
				"labels":      map[string]any{workloadIdentityLabel: "true"},
			},
		}),
		keyControllerRestart: object(in, map[string]any{
			"apiVersion": "apps/v1",
			"kind":       "Deployment",
			"metadata": map[string]any{
				"name":      uxpController,
				"namespace": uxpNamespace,
				// Literal text: nothing evaluates it.
				"annotations": map[string]any{"kubectl.kubernetes.io/restartedAt": "{{ now }}"},
			},
			"spec": map[string]any{
				"template": map[string]any{
					"metadata": map[string]any{"labels": map[string]any{workloadIdentityLabel: "true"}},
				},
			},
		}),
	}
	var messages []string
	if in.backupGrant != nil {
		models[keyBackupRole] = roleAssignment(in, "Storage Blob Data Contributor", in.backupGrant)
	} else {
		messages = append(messages, "backup-role: composed once backup-identity reports its principal id and backup-storage-account its id")
	}
	if restores {
		models[keyBackupRestore] = object(in, map[string]any{
			"apiVersion": backupAPI,
			"kind":       "Restore",
			"metadata":   map[string]any{"name": in.id + "-restore"},
			"spec": map[string]any{
				"backupRef": map[string]any{"name": in.backup.restoreName},
				// The account is an endpoint here, not a storage_account as in the
				// BackupConfig.
				"backupLocation": backupStorage(in.backup.restoreFrom.container,
					map[string]any{"endpoint": in.backup.restoreFrom.account + ".blob.core.windows.net"}),
			},
		})
	}
	resources, err := toComposedResources(in, models)
	return built{resources: resources, messages: messages}, err
}

// backupAccessWaits is the message while UXP or the cluster's issuer is missing.
func backupAccessWaits(in *input, restores bool) string {
	waiting := []string{
		string(keyBackupIdentity), string(keyBackupFederation), string(keyBackupRole),
		string(keyBackupServiceAccount), string(keyControllerRestart),
	}
	if restores {
		waiting = append(waiting, string(keyBackupRestore))
	}
	var reasons []string
	if !in.deployed[keyUXPRelease] {
		reasons = append(reasons, "uxp-release is deployed")
	}
	if in.oidcIssuer == "" {
		reasons = append(reasons, "aks reports its OIDC issuer")
	}
	return strings.Join(waiting, ", ") + ": composed once " + strings.Join(reasons, " and ")
}
