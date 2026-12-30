# Reconcile E2E test

Provisions/adopts/updates every control plane under `controlplanes/` whose
`managementMode` is `Provision` or `ObserveOnly`; they are
orphaned on teardown. Driven by `.github/workflows/provision.yaml`; see
`controlplanes/README.md` to run it locally.

`main.go` is the same as in `../decommission`, except for the constant
`decommission`: change both. After `up project build`, `go test .` checks which
files it selects; it needs no credentials.

Not part of PR CI: it provisions real Azure infrastructure.
