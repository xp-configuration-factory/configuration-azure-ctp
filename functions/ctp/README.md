# ctp

The composition function of `ControlPlane`, the first step of `apis/ctp/composition.yaml`. It builds the resources of the control
plane and the XR's status.

## Where things are

| File | What it does |
|---|---|
| `fn.go` | reads the request, composes, writes the response; the only file that knows the response |
| `input.go`, `params.go` | everything a run needs, read once: the parameters and what the observed resources report |
| `compose.go` | the components, and how they are run |
| `names.go` | composition resource name, kind and `metadata.name` of every resource |
| `models.go` | what the components share: a Helm release, an object in the cluster, a role assignment, the ProviderConfigs |
| `network.go`, `cluster.go`, `uxp.go`, `certmanager.go` | what every control plane has |
| `backup.go`, `backupaccess.go`, `restore.go`, `license.go`, `licenseguard.go`, `podautoscaler.go`, `knative.go`, `runtimeconfig.go` | the options of UXP |
| `envoygateway.go`, `k8gb.go`, `argocd.go` | the add-ons that serve traffic, and what they share |
| `managementpolicies.go` | what `managementMode` means for the managed resources |
| `usages.go` | the order of deletion |
| `charts.go` | the versions of the Helm charts |
| `status.go` | the XR's status |

A component depends only on the input, never on another component, so the order they are listed in doesn't matter.

## Changing it

- A new resource needs an entry in `names.go`. Another composition resource name or `metadata.name` for an existing one deletes
  the live resource and creates a new one. The storage account's name is the one in `spec.parameters.backup.location`.
- That location is optional. Without it nothing new is composed that needs the storage, and what is there keeps the storage account
  and the container that it has (`readStorage` in `backup.go`). When it changes, everything goes on with the storage in use. Where
  the `Account` and the `Container` report different storage accounts, that is the container's.
- A managed resource gets the policies of `managementMode`, unless it sets its own. In the mode `Full` the storage account and its
  container can be deleted, with the backups in them, so leaving them out of the composition deletes the backups.
- A resource that waits for something goes through `gate` (`compose.go`), which holds back only its first creation. One that is
  there stays when the gate closes again, because Crossplane deletes what the function leaves out. What it needs from a status
  that is gone, it takes from its own observed spec. Only the user's switch removes it.
- An `Object` that patches what a Helm release installed is `patched` (`models.go`): without `Delete` in its policies, or it would
  delete that when it goes.
- A `RoleAssignment` has no references. It waits until the ids that it needs are in the status of other resources (`roleGrant` in
  `models.go`).
- The provider finds a `UserAssignedIdentity` and a `RoleAssignment` only by their ID in Azure. The function gives both that ID as
  their external name (`azureID` in `models.go`), so that a new management cluster finds what an earlier one made. The ID of a role
  assignment comes from its principal, role and scope. If it were made in another way, nothing that is in Azure would be found any
  more. What is observed keeps the ID that it has. Only a role assignment for which the provider has reported no ID, and whose
  external name the function derived itself, gets another one when its principal or scope changes (`roleAssignmentName`).
- Azure can't change a role assignment, and the provider refuses to. While a `RoleAssignment` is for another principal or scope than
  it should be, it is left out, so that Crossplane deletes it, and then composed again for the right one (`replaceRole` in
  `models.go`). A `Usage` of it has to be left out with it, or the role stays. In the mode `Provision` the old role assignment stays
  in Azure.
- A restore overwrites what is in the cluster, so it happens once. The `Object` of the `Restore` may create it, and only observes
  once there was one (`restore.go`).
- Two values of the status are also inputs. The other `ControlPlane`s read `status.controlplane.license` to decide whose license a
  Secret is. The `ControlPlane` itself reads `status.controlplane.k8gb.glueAddresses`, so that the address it gave the parent zone
  stays there.
- Nothing may change from one run to the next while nothing else does. Crossplane runs the function again when a composed resource
  changes, so a timestamp would keep it running for ever.

## Testing

`up project build` in the root of the project writes the Go models that the function imports. Then:

```bash
go test ./...                      # here
up test run "tests/test-*"         # in the root: the rendered composition
```
