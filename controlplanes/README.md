# Provisioned control planes

Each `*.yaml` here is one persistent Azure AKS+UXP control plane, declared as a
`ControlPlane` XR (the desired state) - just the XR, no `E2ETest` boilerplate and
no credentials.

Each file's `spec.parameters.managementMode` decides its lifecycle. The
provisioning pipeline makes two passes over this folder, keying on the **explicit**
mode (a file without a `managementMode` is ignored by both):

- **reconcile** - control planes set to `Provision` (created/adopted/updated) or
  `ObserveOnly` (adopted), then orphaned on teardown.
- **decommission** - control planes set to `Deprovision`: adopted, then deleted (Azure
  torn down, except the storage account of the backups).

`tests/provision/reconcile` and `tests/provision/decommission` (E2E tests, written as
Go programs) each load this folder and keep only their subset. `up test` runs them on
your machine, where they read the credential from the environment variable
`UP_CLOUD_CREDENTIALS`.

## Rules

- Every `ControlPlane` file here must set `metadata.namespace: default`, matching
  the pipeline's ProviderConfig namespace - a namespaced ProviderConfig resolves
  credentials from its own namespace. The pipeline runs on an ephemeral bootstrap
  cluster where `default` always exists, so it never depends on a pre-created
  namespace (these static files can't create one).
- `parameters.id` is the Azure naming key - short, lowercase, alphanumeric,
  stable (drives `{id}-rg`, `{id}-vnet`, `{id}-sn`, `{id}-aks`, and the
  decommission poll keys on it). Changing it provisions a new control plane
  instead of adopting the existing one.
- `parameters.managementMode` (required here): `Provision` (create + adopt +
  update, never delete - the steady state for a persistent control plane),
  `ObserveOnly` (adopt + watch, no changes in Azure), `Deprovision` (decommission - see below).
  Omitting it defaults to `Full` at the XRD (standard lifecycle, not acted on by the
  pipeline), so always set an explicit mode here.
- Immutable AKS fields (`nodes.vmSize`, `nodes.availabilityZones`) reprovision via
  the backup + `installFrom` path, not in place. Mind the next section.

## Backup and k8gb

Leave `backup` and `k8gb` off here: with either, only the first run works. The Azure
provider finds the network, the cluster and the storage account again by name. The
managed identity of a backup, and the role assignments of a backup and of k8gb, it
finds only by the ID that they got when they were created, and that is lost with the
bootstrap cluster. A later run, reconcile or decommission, tries to create them again.
That fails because they exist, and the control plane doesn't become Ready.

To remove such a control plane, delete its resource group. That deletes the backups in
it too, so copy them elsewhere first if you need them:

    az group delete -n <id>-rg

## Add a control plane

    cp controlplanes/cp1.yaml controlplanes/<name>.yaml
    # edit metadata.name, a unique id, location, nodes, add-ons; set managementMode.

## Run locally

Running e2e is a manual, owner-driven step (real Azure). It needs Docker and Go. Export
the base64 service-principal credential as `UP_CLOUD_CREDENTIALS`, build the project,
which generates the Go models that the tests import, and run the pass you want:

    export UP_CLOUD_CREDENTIALS="$(cat /path/to/sp-credentials.base64)"   # base64 SP JSON
    up project build
    up test run tests/provision/reconcile    --e2e --local   # Provision/ObserveOnly
    up test run tests/provision/decommission --e2e --local --skip-control-plane-cleanup

## Decommission (`managementMode: Deprovision`)

Set a control plane's `managementMode` to `Deprovision`, then run the decommission pass.
`up test`'s delete phase returns as soon as the composite XR is
background-collected (< 1s), long before the ~15-min Azure cascade
(add-ons/releases -> AKS -> network -> resource group) finishes, so keep KIND
alive with `--skip-control-plane-cleanup` and wait until it drains:

    up test run tests/provision/decommission --e2e --local --skip-control-plane-cleanup
    kubectl get managed -A   # repeat until empty

`.github/workflows/provision.yaml` does this automatically: it polls the
kept-alive KIND until no managed resources remain (~30-min ceiling). Blunt
alternative: `az group delete -n <id>-rg`, which deletes the backups too.

## After a decommission: delete the file

Optionally confirm deletion on the Azure side first:

    az group show -n <id>-rg   # want: ResourceGroupNotFound

Then **delete the control plane's file**:

    git rm controlplanes/<name>.yaml

A file left at `Deprovision` is **not inert**. The policy keeps `Create`, so the
next dispatch re-creates the entire control plane, waits for `Ready`, and destroys
it again - ~30 min of real Azure spend, reported as success.

`Create` cannot be dropped to prevent this. Crossplane defines no Delete-capable
managementPolicies combination that omits `Create` - a delete-without-create policy
is not a supported [combination](https://docs.crossplane.io/latest/managed-resources/managed-resources/#managementpolicies).
It is also the adopt path: the bootstrap KIND holds no managed-resource state, and
the network's and the cluster's Azure MRs carry no `crossplane.io/external-name` (neither
configuration-azure-network nor -aks sets one). Removing the file is the only safeguard.
