package main

import (
	"fmt"
	"slices"

	"k8s.io/utils/ptr"

	"github.com/crossplane/function-sdk-go/resource"

	managedidentityv1beta1 "dev.upbound.io/models/io/upbound/m/azure/managedidentity/v1beta1"
)

// The webhook of AKS workload identity gives a token to the pods that have this
// label and whose service account names the client id of an identity.
const (
	workloadIdentityLabel    = "azure.workload.identity/use"
	workloadIdentityClientID = "azure.workload.identity/client-id"
	// clientIDAnnotation is its field path in a service account.
	clientIDAnnotation = "metadata.annotations[" + workloadIdentityClientID + "]"
)

// backupAccess gives UXP's controller access to the storage account of its
// backups: a managed identity that its service account acts as, through AKS
// workload identity. The same identity may read the one that it restores from.
type backupAccess struct{ noValidate }

func (backupAccess) Build(in *input) (built, error) {
	if !in.backup.enabled {
		return built{}, nil
	}
	serviceAccountAnnotations := map[string]any{}
	if in.backupClientID != "" {
		serviceAccountAnnotations[workloadIdentityClientID] = in.backupClientID
	}
	models := map[resource.Name]any{
		keyBackupIdentity: &managedidentityv1beta1.UserAssignedIdentity{
			Metadata: named(in.azureID(keyBackupIdentity, backupIdentityID(in))),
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
					Issuer:   known(in.oidcIssuer),
					Subject:  ptr.To("system:serviceaccount:" + uxpNamespace + ":" + uxpController),
				},
			},
		},
		// These two patch what the chart of UXP installed. The second labels the
		// controller's pods for the webhook, which the chart has no value for. It
		// restarts them before the identity has a client id, so the pod that can log
		// in comes with the id in the values of uxp-release (uxp.go). That sets the
		// annotation of the service account too. Both stay all the same: an older
		// version gave them Delete in their policies, and until that is gone from a
		// control plane, leaving them out deletes what they patch.
		keyBackupServiceAccount: patched(in, map[string]any{
			"apiVersion": "v1",
			"kind":       "ServiceAccount",
			"metadata": map[string]any{
				"name":        uxpController,
				"namespace":   uxpNamespace,
				"annotations": serviceAccountAnnotations,
				"labels":      map[string]any{workloadIdentityLabel: "true"},
			},
		}),
		keyControllerRestart: patched(in, map[string]any{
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
		keyBackupRole: roleAssignment(in, keyBackupRole, "Storage Blob Data Contributor", in.backupGrant),
	}
	var messages []string
	if in.backup.foreignAccount() {
		messages = sourceRole(in, models)
	}

	var waitsFor []string
	if !in.deployed[keyUXPRelease] {
		waitsFor = append(waitsFor, deployment(keyUXPRelease))
	}
	if in.oidcIssuer == "" {
		waitsFor = append(waitsFor, "aks reports its OIDC issuer")
	}
	messages = slices.Concat(
		messages,
		gate(in, models, in.backup.located, locationSet, keyBackupRole),
		gate(in, models, len(waitsFor) == 0, enumerate(waitsFor),
			keyBackupIdentity, keyBackupFederation, keyBackupRole, keyBackupSourceRole, keyBackupServiceAccount, keyControllerRestart),
		gate(in, models, in.resourceGroupID != "", "the network's resource group reports its id", keyBackupIdentity),
		gate(in, models, in.backupGrant.complete(),
			"backup-identity reports its principal id and backup-storage-account its id", keyBackupRole),
		replaceRole(in, models, keyBackupRole, in.backupGrant),
		gate(in, models, in.sourceGrant.principalID != "", "backup-identity reports its principal id", keyBackupSourceRole),
	)
	resources, err := toComposedResources(in, models)
	return built{resources: resources, messages: messages}, err
}

// backupIdentityID is the ID in Azure of the backup's identity, empty while that of
// its resource group is unknown.
func backupIdentityID(in *input) string {
	if in.resourceGroupID == "" {
		return ""
	}
	return in.resourceGroupID + "/providers/Microsoft.ManagedIdentity/userAssignedIdentities/" + in.objectName(keyBackupIdentity)
}

// sourceRole adds the role that lets UXP's controller read the storage account to
// restore from, which is none of this control plane's. It has no business writing
// there. Where nothing says where the account is, there is no role.
func sourceRole(in *input, models map[resource.Name]any) []string {
	if in.sourceGrant.scope == "" {
		return []string{fmt.Sprintf("%s: composed once backup.installFrom.storageAccountId has the resource ID of the storage account %s",
			keyBackupSourceRole, in.backup.restoreFrom.account)}
	}
	models[keyBackupSourceRole] = roleAssignment(in, keyBackupSourceRole, "Storage Blob Data Reader", in.sourceGrant)
	return replaceRole(in, models, keyBackupSourceRole, in.sourceGrant)
}
