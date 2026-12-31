# Install examples

These manifests configure the Azure provider on the upper (management) cluster
where the `configuration-azure-ctp` package is installed. Create the `platform`
namespace, then pick one of the three credential flavors and apply it once
before applying a `ControlPlane` XR. The commands below run in this directory.

| File                              | Source                  | When to use                                                                 |
| --------------------------------- | ----------------------- | --------------------------------------------------------------------------- |
| `azure-providerconfig-secret.yaml`    | `Secret`            | Quickest to set up. Long-lived service-principal secret. Local dev / KIND.  |
| `azure-providerconfig-upbound.yaml`   | `Upbound` (OIDC)    | **Recommended** for Upbound Cloud Spaces control planes — federated, secretless. |
| `azure-providerconfig-oidc.yaml`      | `OIDCTokenFile`     | Self-hosted UXP on a cluster (AKS/EKS/GKE) with Azure Workload Identity already wired. |

All three install a namespaced `ProviderConfig` named `default` in the
`platform` namespace, so apply only one of them. The name is the default of
`spec.parameters.providerConfigName` on the `ControlPlane` XR; override that to
use a different name. The namespace has to be the one of the XR: the composed
managed resources are created there and look up the `ProviderConfig` in it. The
XRs in `examples/controlplane/` use `platform` too.

## Create the namespace

```bash
kubectl apply -f namespace.yaml
```

## Secret-based setup

```bash
cp azure-credentials.yaml.example azure-credentials.yaml
# edit azure-credentials.yaml with your service principal JSON
kubectl apply -f azure-credentials.yaml
kubectl apply -f azure-providerconfig-secret.yaml
```

The comments in `azure-credentials.yaml.example` show how to create the service
principal. Don't commit `azure-credentials.yaml`: it holds the client secret. The
`.gitignore` in this directory excludes it.

## Upbound federated OIDC setup

One-time Azure-side setup. Steps 1 and 2 are needed once, step 3 for every
Upbound control plane that uses the identity:

1. Create a UserAssignedIdentity.
2. Grant it the roles it needs (see "Required Azure permissions" below).
3. Add a Federated Credential on the identity:
   * Issuer  = `https://proidc.upbound.io`
   * Subject = `mcp:<organization>/<control plane>:provider:provider-azure`, with
     your Upbound organization and the name of the control plane this package is
     installed on. All Azure providers on it use this one subject. Azure compares
     it exactly and expands no wildcards.
   * Audience = `api://AzureADTokenExchange`
4. Copy `clientID`, `tenantID`, `subscriptionID` into
   `azure-providerconfig-upbound.yaml` and apply:

```bash
kubectl apply -f azure-providerconfig-upbound.yaml
```

[Upbound's provider authentication docs][upbound-oidc] show these steps for an
App Registration, which works as well as a UserAssignedIdentity. Azure allows 20
Federated Credentials on either.

[upbound-oidc]: https://docs.upbound.io/manuals/packages/providers/authentication/#azure-upbound-oidc

## OIDCTokenFile setup

Used for self-hosted UXP. See the comments in
`azure-providerconfig-oidc.yaml` — you must pre-wire Workload Identity on the
upper cluster yourself. Then fill in the three IDs and apply the manifest.

## Required Azure permissions

The principal that authenticates the providers needs these roles. `Contributor`
is enough only for a `ControlPlane` with neither a backup nor k8gb: both compose a
`RoleAssignment`, which takes `Microsoft.Authorization/roleAssignments/write`.

| Operation | When | Role required |
| --- | --- | --- |
| Create the resource group, the virtual network with its subnet, and the AKS cluster | always | `Contributor` on the subscription |
| Reserve the public IP address of k8gb | `k8gb.enabled: "yes"` | `Contributor` on the subscription |
| Let the AKS cluster's identity use that address (`Network Contributor` on the resource group) | `k8gb.enabled: "yes"` | `User Access Administrator` on the subscription |
| Create the storage account with its container, and the backup's identity with its Federated Credential | `backup.enabled: "yes"` | `Contributor` on the subscription |
| Let the backup's identity write to the storage account (`Storage Blob Data Contributor`) | `backup.enabled: "yes"` | `User Access Administrator` on the subscription |
| Let it read the storage account in `backup.installFrom.location` (`Storage Blob Data Reader`) | `backup.installFrom` names another storage account | `User Access Administrator` on that storage account |

The roles are on the subscription because every `ControlPlane` creates a resource
group of its own. `Role Based Access Control Administrator` works in place of
`User Access Administrator`, and `Owner` in place of both roles.

## Note on the AKS cluster's own Workload Identity

This configuration *creates* AKS clusters with `oidcIssuerEnabled: true` and
`workloadIdentityEnabled: true`. With `backup.enabled: "yes"` it also wires a
UserAssignedIdentity + FederatedIdentityCredential for the UXP controller on the
new cluster, which writes the backups (see `functions/ctp/backupaccess.go`). That
is independent of the ProviderConfig manifests in this directory, which
authenticate the *upper* cluster's provider pods to Azure.
