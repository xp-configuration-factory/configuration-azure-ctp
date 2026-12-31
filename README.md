# configuration-azure-ctp

Provisions an Azure AKS cluster configured as an Upbound control plane, with UXP
installed, and optionally wires backup (Azure Blob), enterprise license, provider
VPA, Knative, k8gb global failover, and ArgoCD. cert-manager is always installed.

It has one API, `ControlPlane` (`azure.platform.upbound.io/v1alpha1`), implemented
with a Go composition function ([`functions/ctp`](functions/ctp)). It is the Azure
analog of `configuration-aws-ctp`.

Translation of AWS → Azure concepts:

| AWS                                    | Azure                                                       |
| -------------------------------------- | ----------------------------------------------------------- |
| EKS cluster + NodeGroup                | AKS KubernetesCluster with its default node pool            |
| VPC + Subnets                          | ResourceGroup + VirtualNetwork + Subnet                     |
| `region`                               | `location`                                                  |
| `instanceType` (t3.medium)             | `vmSize` (Standard_D2s_v3)                                  |
| IRSA (OIDC + IAM Role + Policy + SA)   | Workload Identity (UserAssignedIdentity + FederatedIdentityCredential + RoleAssignment) |
| S3 Bucket                              | StorageAccount + Container (Blob)                           |
| `eks.amazonaws.com/role-arn` SA anno   | `azure.workload.identity/client-id` SA annotation           |
| `arn:aws:s3:::name`                    | Storage account resource ID + container name                |

## Installation

Add it as a dependency of an existing project:

```bash
up dependency add xpkg.upbound.io/upbound/configuration-azure-ctp
```

Or install it directly onto a control plane that runs Crossplane v2.0.3 or later,
with a version from the [releases](https://github.com/upbound/configuration-azure-ctp/releases):

```yaml
apiVersion: pkg.crossplane.io/v1
kind: Configuration
metadata:
  name: configuration-azure-ctp
spec:
  package: xpkg.upbound.io/upbound/configuration-azure-ctp:<version>
```

Its dependencies are installed with it; [`upbound.yaml`](upbound.yaml) lists them
with their versions.

To try a change of your own, build the package and run it on a local KIND cluster:

```bash
up project build
up project run --local
```

### The ControlPlane is namespaced

The `ControlPlane` XR is namespaced (`apis/ctp/definition.yaml` `scope:
Namespaced`), and everything it touches co-locates in that same namespace:
the credentials Secret, the Azure `ProviderConfig`, all composed managed
resources, and the AKS kubeconfig connection secret (written by the AKS
sub-XR into the XR's namespace).

Choose an RBAC-restricted namespace to keep cluster-admin kubeconfigs and
cloud credentials out of `default`. This repo's examples use `platform` -
create it first:

```bash
kubectl apply -f examples/install/namespace.yaml
```

A `ControlPlane` applied with no `metadata.namespace` goes into the namespace of
your kubectl context, which is `default` unless you changed it.

In-cluster add-on namespaces (`crossplane-system`, `cert-manager`, `k8gb`,
`argocd`, etc.) are unaffected - those are fixed namespaces inside the
downstream AKS cluster, not the XR's namespace on the management cluster.

### Upper (management) cluster: configure the Azure provider

The management cluster running this package needs an Azure `ProviderConfig`
(namespaced) so the providers can authenticate. It must live in the **same
namespace as the `ControlPlane` XR** (`platform` in this repo's examples) -
a namespaced `ProviderConfig` only resolves resources from its own
namespace. See [`examples/install/`](examples/install/README.md) for three flavors:

* `azure-providerconfig-secret.yaml` — service principal in a Secret (use this on
  local KIND / any cluster without a trusted OIDC issuer).
* `azure-providerconfig-upbound.yaml` — Upbound's federated OIDC broker
  (use this when the management plane runs on Upbound Cloud Spaces).
* `azure-providerconfig-oidc.yaml` — generic `OIDCTokenFile` (use this when the
  management plane is self-hosted UXP on AKS/EKS/GKE with Workload Identity
  already wired).

Gather the values you'll need for any of the three:

```bash
# Subscription + tenant — needed by every flavor
az account show --query '{subscriptionId:id, tenantId:tenantId, name:name}' -o table

# Service principal for the Secret flavor (long-lived credentials, dev-only)
SUB_ID=$(az account show --query id -o tsv)
az ad sp create-for-rbac --json-auth \
  --name upbound-azure-ctp-dev \
  --role Contributor \
  --scopes /subscriptions/$SUB_ID > sp.json
# Copy examples/install/azure-credentials.yaml.example to azure-credentials.yaml beside
# it, and paste sp.json there under stringData.credentials. Then delete sp.json: it
# holds the client secret. git ignores both files.
# NOTE: Contributor alone is NOT sufficient for a ControlPlane with a backup or with
# k8gb: see "Required Azure permissions" below.

# UserAssignedIdentity clientID for the Upbound / OIDCTokenFile flavors
az identity create \
  --name upbound-crossplane \
  --resource-group <rg> \
  --location <loc>
az identity show \
  --name upbound-crossplane \
  --resource-group <rg> \
  --query '{clientId:clientId, principalId:principalId}' -o table
```

Apply the chosen ProviderConfig (and the credentials secret if you used the
Secret flavor) once, then proceed to applying `ControlPlane` XRs.

### Required Azure permissions

`Contributor` on the subscription is enough for a `ControlPlane` with neither
`backup.enabled` nor `k8gb.enabled` set to `"yes"`. Each of the two composes a
`RoleAssignment`, which `Contributor` may not create: it takes
`User Access Administrator` as well, or `Owner` in place of both.
[The table in `examples/install/README.md`](examples/install/README.md#required-azure-permissions)
has the role for each operation.

**Symptom if RBAC is insufficient:** the `RoleAssignment` MR sits at
`Synced=False` with a Kubernetes Warning event like:

```text
async create failed: ... 403 Forbidden ... AuthorizationFailed:
The client '<sp-client-id>' does not have authorization to perform
action 'Microsoft.Authorization/roleAssignments/write' over scope ...
```

**Two fixes**, pick whichever fits your security posture:

```bash
# Look up the SP's client ID (same value as appId / clientId from sp.json)
SP_CLIENT_ID=<your-sp-client-id>
SUB_ID=$(az account show --query id -o tsv)

# Option A — least-privilege: grant User Access Administrator on just the
# resource group that the ControlPlane creates, once it is there. Its name is
# <id>-rg, with the ControlPlane's spec.parameters.id. To provision several
# control planes, grant the role on the subscription instead.
az role assignment create \
  --assignee $SP_CLIENT_ID \
  --role "User Access Administrator" \
  --scope /subscriptions/$SUB_ID/resourceGroups/<id>-rg

# Option B — broader, simpler: grant Owner on the whole subscription.
# Owner = Contributor + role-assignment authority.
az role assignment create \
  --assignee $SP_CLIENT_ID \
  --role Owner \
  --scope /subscriptions/$SUB_ID
```

If the `RoleAssignment` that fails is `<id>-backup-source-role`, which reads the
backup in `backup.installFrom`, its scope is the storage account of that backup.
Grant the role there.

A new role can take
[up to 10 minutes](https://learn.microsoft.com/en-us/azure/role-based-access-control/troubleshooting)
to work. After that, Crossplane's next reconcile of the `RoleAssignment` MR will succeed — no manual XR
action required.

### UXP enterprise license: apply ONLY as a Secret on the management cluster

When `spec.parameters.license.secretRef` is set on a `ControlPlane` XR, the
composition copies the license payload from a Secret on the management
(upper) cluster into a Secret on the newly-created downstream (inner) AKS
cluster, then creates a `License` CR there. The downstream cluster's UXP
license-controller validates the signature against the downstream cluster's
node count / cluster type.

**Apply the license JSON ONLY as a Kubernetes Secret on the management
cluster.**

**Use a separate license key for every downstream control plane.** The
[UXP license management docs](https://docs.upbound.io/manuals/uxp/howtos/license-management/#add-a-license)
state: "You may not re-use licenses across multiple Upbound Crossplane
clusters." Each `ControlPlane` XR creates its own downstream UXP cluster, so
do not point two `ControlPlane` XRs at the same license Secret, and do not
re-use the management cluster's own license. Store one Secret per downstream
control plane on the management cluster, each holding a distinct license:

```bash
kubectl create secret generic uxp-license-<controlplane-name> \
  --from-file=license.json=./license-<controlplane-name>.json \
  -n crossplane-system \
  --dry-run=client -o yaml | kubectl apply -f -
```

Then each `ControlPlane` XR references its own Secret:

```yaml
spec:
  parameters:
    license:
      secretRef:
        name: uxp-license-<controlplane-name>
        namespace: crossplane-system
```

A `ControlPlane` whose license Secret another `ControlPlane` owns reports a
`LicenseConflict` condition and gets no license. A license it already has installed is kept,
from the Secret it was installed from, until the conflict is resolved.

- The condition is in `status.controlplane.conditions`, not `status.conditions`. Its
  message names the owner as `namespace/name`.
- The owner is the `ControlPlane` holding the license, recorded in
  `status.controlplane.license`. Among several holders, or with none, the oldest by
  `metadata.creationTimestamp` owns it, with `namespace/name` breaking ties. A `ControlPlane`
  being deleted holds no claim.
- Two `ControlPlane`s reconciled at the same moment can both install the license before
  either records its claim. The one that does not own the Secret then reports
  `LicenseConflict` and keeps its license.
- To resolve it, point the `ControlPlane` reporting the conflict at its own Secret.
- Only references to the same Secret are detected: two Secrets holding the same license
  JSON are not, and neither are AWS or GCP `ControlPlane`s on the same management
  cluster, since only `azure.platform.upbound.io` `ControlPlane`s are compared.
- `ControlPlane`s are compared across all namespaces, so the message can name one in
  another namespace, and k8gb peers on the same `dnsZone` get each other's geo tags
  across namespaces. This assumes a single-tenant management cluster.

**Upgrading with `ControlPlane`s that share a Secret:** earlier releases never ran this
check. After the upgrade every sharer but the oldest reports `LicenseConflict` and keeps
its installed license; give each its own Secret and license to clear it.

**Do NOT run `up uxp license apply <license.json>` on the management cluster**
when the license is intended for a downstream control plane. That command
creates **both** a Secret (which is what we need) AND a `License` CR on the
management cluster itself. The License CR on the management cluster is
useless to the composition — the composition only reads the Secret — but
the management cluster's UXP license-controller will still validate the CR
against its own node count / cluster type, and you'll see a (cosmetic)
`LicenseInvalid` status on the management cluster that doesn't reflect what
will happen on the downstream cluster.

If you've already run `up uxp license apply` on the management cluster, you
can safely delete the management-side License CR without breaking anything:

```bash
kubectl delete license.licensing.upbound.io/uxp
```

The composition continues to read the Secret as the source of truth.

#### License-validity gating

The license's embedded `restrictions.clusterType` (e.g. `SingleNodeKind` for
dev licenses) is checked on the **downstream cluster** during validation. A
dev license restricted to single-node Kind clusters will fail validation on
a multi-node AKS regardless of `nodes.count`, because the cluster-type check
is "is this a Kind cluster" — not just "is it single-node". To run the full
backup / VPA / Knative enterprise features on an AKS-backed `ControlPlane`,
you need a license whose embedded claims do not include a Kind-only
restriction. Inspect the embedded claims with:

```bash
kubectl get secret -n crossplane-system uxp-license-<controlplane-name> \
  -o jsonpath='{.data.license\.json}' | base64 -d | python3 -m json.tool
```

Look for `restrictions.clusterType` in the output.

## Inner (AKS) cluster: what you get out of the box

When this composition provisions an AKS cluster, the cluster is configured with:

* `oidcIssuerEnabled: true` — AKS publishes an OIDC issuer URL that Azure AD
  trusts natively. Use it as the `Issuer` field on any Federated Credential you
  create on a UserAssignedIdentity.
* `workloadIdentityEnabled: true` — the Workload Identity mutating webhook
  is installed, so any pod labelled `azure.workload.identity/use: "true"`
  receives a projected SA token automatically.
* UXP installed in `crossplane-system`. With `spec.parameters.backup.enabled:
  "yes"` its controller already uses Workload Identity to reach the backups: the
  UXP chart annotates its service account (`functions/ctp/uxp.go`), and
  `functions/ctp/backupaccess.go` composes the identity with its Federated
  Credential and its role.

This composition deliberately does **not** install Azure providers or a
generic Azure `ProviderConfig` inside the inner cluster: a control plane
created with this package may be used to manage resources in Azure, AWS,
GCP, on-prem, or any mix. Choosing and configuring the right providers is
the user's call. Everything they need is already on the cluster — issuer,
webhook, identity primitives — so wiring Workload Identity for any future
provider is a `kubectl apply` away.

To grab the AKS cluster's OIDC issuer for follow-on Federated Credential
setup, read it from the `AKS` that the `ControlPlane` composes. It is named after
`spec.parameters.id` and is in the namespace of the `ControlPlane`:

```bash
ISSUER=$(kubectl get aks.azure.platform.upbound.io \
  <id> -n <namespace> -o jsonpath='{.status.aks.oidcUrl}')
echo "$ISSUER"
```

Then create your federated credential, e.g. for a provider on the inner UXP,
which runs its providers in `crossplane-system`:

```bash
az identity federated-credential create \
  --identity-name <your-identity> \
  --resource-group <rg> \
  --name <some-name> \
  --issuer "$ISSUER" \
  --subject 'system:serviceaccount:crossplane-system:<provider-sa>' \
  --audiences api://AzureADTokenExchange
```

## Restoring a backup

> **Before upgrading:** earlier versions of this package composed a `Restore` that UXP refuses, so
> `backup.installFrom` did nothing. Now it restores. If a `ControlPlane` that is in use has
> `installFrom` set, **remove it before the upgrade**: otherwise the old backup overwrites what is in
> that control plane. With a backup in its own storage account that happens on the upgrade, with one
> in another account as soon as `storageAccountId` is set.

To change the VM size, or after losing a control plane, provision a new `ControlPlane` that starts
from a backup of the old one:

```yaml
backup:
  enabled: "yes"
  location: newcontrolplane/uxp-backups
  installFrom:
    location: oldcontrolplane/uxp-backups
    storageAccountId: /subscriptions/<subscription-id>/resourceGroups/<old-id>-rg/providers/Microsoft.Storage/storageAccounts/oldcontrolplane
    name: my-backup--20260504-040000
```

- **`name`** is the run to restore: the name of its folder in the container, which UXP also reports
  in the old control plane
  (`kubectl get backups.admin.uxp.upbound.io <backup> -o jsonpath='{.status.backupDirectory}'`).
  Without the time UXP takes the latest run of that name, which after an earlier restore
  [can be an incomplete one](https://help.upbound.io/articles/3070632783-how-do-i-back-up-and-restore-a-crossplane-v2-control-plane-with-velero).
- **`storageAccountId`** is the resource ID of the storage account in `location`:
  `az storage account show --name oldcontrolplane --query id --output tsv`. Azure grants access by
  this ID, and the name alone doesn't say which resource group and subscription the account is in.
  Leave it out only when the backup is in the storage account of the control plane's own
  `backup.location`. Where it is missing, nothing is restored, and `status.controlplane.conditions`
  has `RestoreSourceUnknown`. The `ControlPlane` can become Ready all the same.
- **Access to the old backup.** The new control plane's identity gets `Storage Blob Data Reader` on
  that storage account: it lists and reads the backups, and can't change or delete them. For that,
  the principal of the `ProviderConfig` has to be allowed to assign roles on the account (see
  "Required Azure permissions"). Mind this when it is in another subscription.
- **The old control plane**, if it still runs, has to stop reconciling first. Otherwise both manage
  the same cloud resources. But don't delete it before the restore has completed: with
  `managementMode: Full`, the default, its storage account is deleted with it, and the backup too.
- **UXP** has to be the same version in both control planes, with a license for
  [backup and restore](https://docs.upbound.io/manuals/uxp/howtos/backup-and-restore/).
- **It happens once.** The `Restore` is created when UXP runs with its identity, has the access and a
  requested license, and is never changed or replaced afterwards. A restore overwrites what is in the
  control plane, so don't add `installFrom` to one that is in use.
- **The result** is in the new cluster: `kubectl get restores.admin.uxp.upbound.io`. The
  `ControlPlane` is Ready when the `Restore` exists, not when it has completed.
- **What it doesn't bring back.** The schedule from `backup.schedule` leaves UXP's own `Backup`,
  `BackupSchedule` and `Restore` objects out of its backups, because they can run again in the middle
  of a later restore. The new control plane gets a schedule only from its own `backup.schedule`. A
  `BackupSchedule` that you made yourself is missing after the restore: apply it again. A `Backup` that
  you made yourself is missing too, but the restore leaves its snapshot in the old container.
- **Other backups can still have these objects**: those from before this exclusion, and those from a
  `Backup` or `BackupSchedule` of your own, unless it has the same list in its `spec`:

  ```yaml
  excludedResources:
    - backups.admin.uxp.upbound.io
    - backupschedules.admin.uxp.upbound.io
    - restores.admin.uxp.upbound.io
  ```

  [UXP 2.2.7-up.2, 2.3.7-up.2 and 2.4.3-up.2](https://docs.upbound.io/reference/release-notes/uxp/)
  and later leave these objects out of every backup, and skip them when restoring an older one.
- **If it fails at first**, that can be Azure: a new role assignment can take
  [up to 10 minutes](https://learn.microsoft.com/en-us/azure/role-based-access-control/troubleshooting)
  to work, and the `Restore` can be there before that. UXP counts its retries in `status.retries`. If
  the phase stays `Failed`, delete the `Restore` in the new cluster and create it again yourself, with
  the same name and `spec`, while `installFrom` is still set. The `ControlPlane` doesn't create a
  second one.
- **Once it has completed**, remove `installFrom`. The `Restore` stays as it is, and the access to the
  old storage account is taken away. With `managementMode: Provision` nothing is deleted in Azure, so
  remove that role assignment yourself. A management cluster that adopts the control plane anew and
  still finds `installFrom` restores again if the `Restore` is no longer in the cluster.

## Add-ons

Optional platform add-ons layered on top of UXP. **cert-manager** is installed
unconditionally on every control plane: Knative needs it, and ArgoCD for the
certificate of its UI. The **Envoy Gateway** (Kubernetes Gateway API) data plane
is installed only when `k8gb` or `argocd` is enabled; it provisions no Azure load
balancer until a `Gateway` exists.

### Provider VPA and Knative

Both need a UXP license. With `license` set, they are installed once it is ready.

* `providerVerticalPodAutoscaling.enabled: "yes"` installs the Vertical Pod
  Autoscaler and lets UXP scale its providers with it. `minCpu`, `maxCpu`,
  `minMemory` and `maxMemory` are optional and bound what each container of a
  provider gets. They have to be Kubernetes quantities, such as `100m` or `4000Mi`.
* `knative.enabled: "yes"` installs Knative Serving, on which UXP runs functions
  that scale to zero.

### k8gb (global failover)

When `k8gb.enabled: "yes"`, the control plane becomes a **producer** in the fleet
GSLB architecture (see the
[design in `configuration-aws-ctp`](https://github.com/upbound/configuration-aws-ctp/blob/main/docs/gslb-dns-architecture.md)):
it installs the k8gb operator and CoreDNS exposed through an Azure Standard Load
Balancer serving `:53`, and surfaces `coreDNSEndpoint`, `nsName`, `glueAddresses`
and `delegationRecord` in `status.controlplane.k8gb` for the parent-side FleetGslb
aggregator to consume. `coreDNSEndpoint` is informational (the observed LB IP);
`nsName` is the k8gb NS name for this cluster; `glueAddresses` has the reserved
static IP backing the NS glue; `delegationRecord` is a ready-to-use multi-line
NS + A record delegation for FleetGslb to write to the parent zone.

Parameters: `dnsZone` (load-balanced zone) and `parentZone`, both required, and
`clusterGeoTag` (defaults to `azure-<location>-<id>`). `strategy` has no effect:
this configuration creates no `Gslb` resources. See
`examples/controlplane/with-k8gb.yaml`. Unlike AWS EKS, AKS's native cloud provider
gives the CoreDNS Service a UDP-capable Standard LB, so no load-balancer-controller
add-on is needed. GSLB is not yet functional end-to-end - nothing writes the NS
delegation until FleetGslb exists.

**CoreDNS is pinned to a static Public IP.** `glueAddresses` must stay stable
across LB recreates (chart upgrades, node pool changes, etc.), so the
composition reserves a static Azure Standard `PublicIP` (`<id>-k8gb-ip`) in the
cluster's resource group, `<id>-rg`. Two annotations on the CoreDNS Service,
`service.beta.kubernetes.io/azure-pip-name` and
`service.beta.kubernetes.io/azure-load-balancer-resource-group`, make the Azure
cloud provider put that address on the load balancer.

The cluster needs a role for that. The composition grants the AKS cluster's
SystemAssigned identity **Network Contributor** on `<id>-rg` (the `RoleAssignment`
`<id>-k8gb-ip-role`). The scope is the resource group and not just the address,
because the Azure cloud provider lists Public IPs per resource group; `<id>-rg`
holds only what belongs to this control plane. The k8gb Helm `Release` is first
installed once that role is Ready.

`glueAddresses` and `delegationRecord` appear once k8gb is deployed and its Service
has the reserved address. From then on they stay, also while a later upgrade fails,
until k8gb is switched off or the `PublicIP` or the Service reports another address.

On teardown, `Usage`s keep the Public IP and the role until the k8gb `Release`, and
with it the load balancer, is gone.

The CoreDNS Service serves **UDP and TCP :53** (`use_tcp: true` on the k8gb
chart's CoreDNS zone), as k8gb requires. Mixed-protocol LoadBalancer Services
are GA since Kubernetes 1.26; the Azure cloud provider creates one LB rule per
port and protocol on the reserved Public IP.

**Upgrading control planes with k8gb enabled:** v0.1.0 created the
CoreDNS Service UDP-only, and the Helm upgrade cannot add TCP 53 to it: Service
ports merge on `port`, so the TCP entry merges into the UDP one
([kubernetes/kubernetes#105610](https://github.com/kubernetes/kubernetes/issues/105610)).
Run once per existing child cluster after the upgrade:

```bash
kubectl -n k8gb patch svc k8gb-coredns --type=json \
  -p '[{"op":"add","path":"/spec/ports/-","value":{"name":"tcp-5353","port":53,"protocol":"TCP","targetPort":5353}}]'
```

Later Helm upgrades then leave both ports in place.

### ArgoCD

When `argocd.enabled: "yes"`, ArgoCD is installed with a UI exposed via an
Envoy Gateway `Gateway`/`HTTPRoute` (`argocd.hostname`, TLS terminated with a
self-signed cert-manager Certificate) and a root app-of-apps `Application`
pointing at the public git repo `argocd.url`. See
`examples/controlplane/with-argocd.yaml`.

## Examples

See `examples/controlplane/`:

* `basic.yaml` — minimal AKS control plane with UXP (Kubernetes 1.34, 3×
  `Standard_D2s_v3` nodes, `eastus`).
* `with-zones.yaml` — the node pool spread across availability zones.
* `with-backup.yaml` — backup with Workload Identity and a schedule, enterprise
  license, provider VPA with CPU and memory bounds, and Knative.
* `with-k8gb.yaml` — k8gb global-failover producer (operator + CoreDNS via an
  Azure Standard LB + the `status.controlplane.k8gb` contract).
* `with-argocd.yaml` — ArgoCD add-on (UI Gateway/HTTPRoute + root app-of-apps).
* `uxp-ctp-1.yaml` — opinionated production-style example (5
  `Standard_D4s_v3` nodes, 15-min backup schedule, license, Knative).

`spec.parameters.version` accepts the Kubernetes versions `1.32`, `1.33`, `1.34`
(default) and `1.35`. What AKS offers varies by region and over time, and a version
that is out of standard support needs AKS Long-Term Support, which this package
doesn't turn on. Check before you set it:

```bash
az aks get-versions --location <loc> -o table
```

## Testing

The tests are Go programs that `up` runs on your machine, so they need Go, besides
Docker. The composition tests render the composition and check what it composes,
without a cloud or a control plane:

```bash
up project build
up test run tests/test-controlplane
```

They don't show that Azure accepts it. For that there is an end-to-end test, which
provisions a real control plane with a backup, k8gb and ArgoCD, waits until it is
Ready and deletes it. It has no license, so it covers neither Knative nor the
provider VPA, and takes no backup.

```bash
up test run tests/e2etest-controlplane --e2e
```

It creates its own namespace (`platform`) and Azure `ProviderConfig`, which logs in
through Upbound's OIDC identity, so it runs on an Upbound Space. To run it in your
own organization, put your client, tenant and subscription IDs and a storage account
name of your own into `tests/e2etest-controlplane/main.go`, and give the identity:

* a Federated Credential with the subject
  `mcp:<organization>/configuration-azure-ctp-uptest-controlplane:provider:provider-azure`
  ([issuer and audience](examples/install/README.md#upbound-federated-oidc-setup));
* the [permissions above](#required-azure-permissions), those for a backup and k8gb
  included.

In CI, e2e runs in the merge queue, and before that on a pull request labeled
`run-e2e-tests` once a reviewer approves the run (see `.github/workflows/e2e.yaml`).

## Dynamic provisioning

Beyond the throwaway correctness test above, the same `up test run --e2e`
machinery doubles as a provisioning pipeline for *persistent* control planes.
Two layers are involved: a disposable local KIND control plane that
`up test run --e2e --local` creates automatically (the bootstrap that runs this
package - no Upbound) and the AKS+UXP control plane it provisions (the product
that stays running). The bootstrap solves Crossplane's chicken-and-egg problem: a throwaway
control plane whose only job is to birth, then re-adopt, the real one.

Each control plane's lifecycle is driven by its own
`spec.parameters.managementMode`:

- `Full` (default): the standard Crossplane lifecycle including deletion, and what
  you get if you omit `managementMode`. The provisioning pipeline does not act on
  it - a plain control plane behaves like any other managed resource.
- `Provision`: create + adopt + update, never delete - opt in for a persistent
  control plane. With the deterministic `id`, a run finds the Azure resources of an
  earlier one by name, reconciles them to the XR, and orphans them on teardown. State
  lives in the persistent Azure resources and their naming, not in the bootstrap, so
  the next run re-adopts by `id` and applies any changes. For a control plane with a
  backup or k8gb this doesn't work yet, see
  [`controlplanes/README.md`](controlplanes/README.md#backup-and-k8gb).
- `ObserveOnly`: adopt and watch without changing anything in Azure (safe take-over),
  also orphaned on teardown.
- `Deprovision`: the pipeline's explicit decommission signal - adopt and delete
  (`Create`/`Observe`/`Delete`, no `Update`, so a drifted cluster is torn down
  rather than reconciled first). It doesn't delete the backup storage. `up test`'s
  teardown returns before the ~15-min Azure cascade finishes, so the pipeline keeps
  KIND alive (`--skip-control-plane-cleanup`) and polls until it drains; `az group
  delete -n <id>-rg` is the blunt alternative, which deletes the backups too.

Declare one control plane per file under `controlplanes/<name>.yaml` (just the
`ControlPlane` XR, with its `managementMode`). Two E2E tests, Go programs, load
this folder and split it by explicit mode: `tests/provision/reconcile` takes the
`Provision`/`ObserveOnly` control planes (provision/adopt/orphan) and
`tests/provision/decommission` takes the `Deprovision` ones (adopt then delete). A file
without an explicit `managementMode` is ignored by both passes, so a stray file
can't trigger an accidental decommission. Each makes a `source: Secret`
ProviderConfig and the `azure-creds` Secret from the environment variable
`UP_CLOUD_CREDENTIALS`.
`.github/workflows/provision.yaml` is a single manual job that classifies the
files and runs the reconcile and/or decommission pass accordingly. See
`controlplanes/README.md` to add or run one. Immutable AKS fields
(`nodes.vmSize`, `nodes.availabilityZones`) reprovision via the backup +
`installFrom` path, not in place.

## Known caveats

1. **`BackupSchedule` does not run on create** — UXP's controller waits
   for the next cron boundary before its first run. Manual `Backup` CRs
   work immediately but don't update the Schedule's `lastBackup`.
2. **The storage of the backups follows `managementMode`.** Under `Full`, the
   default, the storage account and its container are deleted, with the backups in
   them, when the `ControlPlane` is deleted and also when `backup.enabled` is
   switched off. They live in the resource group `<id>-rg`, which Azure won't
   delete while it still holds them. Copy the backups elsewhere first if you need
   them. The other modes never delete them.
3. **`backup.location` can't be changed once the storage exists.** The backups
   still go to the storage in use, nothing is moved or deleted, and the condition
   `BackupLocationImmutable` in `status.controlplane.conditions` names both
   locations until the old value is back. Without a location nothing is backed up,
   and the condition `BackupLocationMissing` says so.
4. **The license of the inner cluster** must not be restricted to
   `SingleNodeKind`, or the enterprise features (backup execution, provider VPA,
   Knative) stay off. See [License-validity gating](#license-validity-gating).
