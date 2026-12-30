# ControlPlane E2E test

Provisions one real AKS ControlPlane and asserts Ready=True (UXP + Workload
Identity backup + k8gb producer + ArgoCD + cert-manager + Envoy Gateway). Uses
Upbound-injected identity; installation-only. Run with
`up test run tests/e2etest-controlplane --e2e`.

Azure accepts the login only from a test named `controlplane`: see the comment
on `testName` in `main.go` before renaming the test or adding a second one.
