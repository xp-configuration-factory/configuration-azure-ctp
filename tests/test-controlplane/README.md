# ControlPlane composition tests

Renders `apis/ctp/composition.yaml` against ControlPlane XR fixtures and asserts the
composed resources. `test/__main__.py` wraps each case in a CompositionTest and prints the
`items` array. Run with `up test run tests/test-controlplane`.

- `test/_cases.py`: one entry per add-on alone, per branch and per rule about sharing a
  license; `basic` is the smallest XR, whole. What a case pins is in the comment above it.
- `test/_full.py`: the XR with every add-on on, in each `managementMode` and with each gate
  closed. Its `RESOURCES` has each of the 53 composed resources in full, so a new or changed
  resource is changed there.
- `test/_exact.py`: helpers for expectations that also fail on a surplus key or resource.
- `test/_case.py`: helpers for the XR, for what is observed and for the case itself.
