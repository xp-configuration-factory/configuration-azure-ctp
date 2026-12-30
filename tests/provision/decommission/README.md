# Decommission E2E test

Adopts then deletes every control plane under `controlplanes/` whose
`managementMode` is `Deprovision`, tearing down its Azure resources.
`.github/workflows/provision.yaml` keeps KIND alive and polls until Azure drains;
see `controlplanes/README.md` to run it locally.

`main.go` is the same as in `../reconcile`, except for the constant
`decommission`: change both. After `up project build`, `go test .` checks which
files it selects; it needs no credentials.

Not part of PR CI: it destroys real Azure infrastructure.
