package main

import "fmt"

// license is what a ControlPlane asks for in its parameters, and what it reports in its status once that is installed.
func license(secret, namespace string) obj {
	return obj{"license": obj{"secretRef": obj{"name": secret, "namespace": namespace}}}
}

// sharedLicense comes from the Secret that several ControlPlanes name.
var sharedLicense = license("uxp-license-shared", "crossplane-system")

func created(name, namespace, at string) obj {
	return obj{"name": name, "namespace": namespace, "creationTimestamp": at}
}

// asking is another ControlPlane, in the namespace platform, that asks for this license.
func asking(license obj, name, createdAt string) obj {
	return controlPlane(created(name, "platform", createdAt), merge(obj{"id": name + "-id"}, license))
}

// sharing is one that asks for the shared license.
func sharing(name, createdAt string) obj { return asking(sharedLicense, name, createdAt) }

// holding adds that the ControlPlane has this license installed.
func holding(license, cp obj) obj { return withStatus(cp, license) }

// terminating adds that the ControlPlane is being deleted.
func terminating(cp obj) obj {
	metadata := merge(cp["metadata"].(obj), obj{"deletionTimestamp": "2026-03-01T00:00:00Z"})
	return merge(cp, obj{"metadata": metadata})
}

// undated removes the creationTimestamp.
func undated(cp obj) obj { return less(cp, "metadata.creationTimestamp") }

// licenseObjects are the two Objects of a license.
var licenseObjects = objects("uxp-license-secret", "uxp-license")

// installedLicense is what is observed of a license that an XR in this namespace has installed from this Secret.
func installedLicense(namespace, secret, secretNamespace string) list {
	const field = `data["license.json"]`
	secretObject := observedIn(namespace, "uxp-license-secret", object("uxp-license-secret"), obj{})
	secretObject["spec"] = merge(
		manifest(obj{
			"apiVersion": "v1",
			"kind":       "Secret",
			"metadata":   obj{"name": secret, "namespace": "crossplane-system"},
			"type":       "Opaque",
		}),
		obj{"references": list{obj{
			"patchesFrom": obj{
				"apiVersion": "v1",
				"kind":       "Secret",
				"name":       secret,
				"namespace":  secretNamespace,
				"fieldPath":  field,
			},
			"toFieldPath": field,
		}}},
	)
	return list{
		secretObject,
		observedIn(namespace, "uxp-license", object("uxp-license"), conditions(isReady)),
	}
}

// expectLicense expects the license to come from this Secret.
func expectLicense(secret, secretNamespace string) list {
	return list{
		expect(object("uxp-license-secret"), merge(
			manifest(obj{"metadata": obj{"name": secret, "namespace": "crossplane-system"}}),
			obj{"references": list{obj{"patchesFrom": obj{"name": secret, "namespace": secretNamespace}}}},
		)),
		expect(object("uxp-license"), manifest(obj{"spec": obj{"secretRef": obj{"name": secret}}})),
	}
}

// noConflict are the conditions of an XR whose Secret nobody else claims.
var noConflict = conditions(obj{"type": "Ready"})

// conflict are those of an XR whose Secret is claimed by the holder, "<namespace>/<name>".
func conflict(holder string) obj {
	return conditions(obj{"type": "Ready"}, obj{
		"type":   "LicenseConflict",
		"status": "True",
		"reason": "DuplicateSecret",
		"message": fmt.Sprintf("License secret is already claimed by ControlPlane '%s'. "+
			"Each ControlPlane must use a unique license secret.", holder),
	})
}

func licenseCases() []testCase {
	licensedFeatures := obj{
		"providerVerticalPodAutoscaling": obj{"enabled": "yes"},
		"knative":                        obj{"enabled": "yes"},
	}
	otherLicense := license("uxp-license-other", "crossplane-system")
	olderLicense := license("uxp-license-older", "crossplane-system")
	holder := holding(sharedLicense, xrAs(created("test-xr", "platform", "2026-01-01T00:00:00Z"), sharedLicense))

	return []testCase{
		// The Secret's namespace is "default" unless the XR names one, and a peer with another Secret is no claimant. The
		// licensed features wait until the license is accepted.
		{
			name: "license-alone",
			xr: xrAs(created("test-xr", "platform", "2026-02-01T00:00:00Z"), merge(
				obj{"license": obj{"secretRef": obj{"name": "uxp-license-test-cp"}}},
				licensedFeatures,
			)),
			extra: list{holding(olderLicense, asking(olderLicense, "older-xr", "2026-01-01T00:00:00Z"))},
			expected: append(list{
				withStatus(composes(smallest, licenseObjects), merge(license("uxp-license-test-cp", "default"), noConflict)),
			}, expectLicense("uxp-license-test-cp", "default")...),
		},

		// Licenses may not be re-used across UXP clusters. The holder of a shared Secret (status.controlplane.license) keeps
		// it, even if a peer created in the same second sorts before it by name, and also over a newer holder. The XR's own
		// copy is no conflict.
		{
			name: "license-holder-keeps-it",
			xr:   holder,
			extra: list{
				holder,
				sharing("a-xr", "2026-01-01T00:00:00Z"),
				holding(sharedLicense, sharing("newer-xr", "2026-02-01T00:00:00Z")),
			},
			expected: list{
				withStatus(composes(smallest, licenseObjects), merge(sharedLicense, noConflict)),
			},
		},

		// Same-named XRs in different namespaces are different ControlPlanes. With equal creationTimestamps (e.g. one GitOps
		// apply) namespace/name decides the owner. If a same-second race let both install it (both hold), the loser keeps its
		// installed license but reports LicenseConflict.
		{
			name:     "license-tie-across-namespaces",
			xr:       holding(sharedLicense, xrAs(created("test-xr", "team-b", "2026-01-01T00:00:00Z"), sharedLicense)),
			extra:    list{holding(sharedLicense, sharing("test-xr", "2026-01-01T00:00:00Z"))},
			observed: installedLicense("team-b", "uxp-license-shared", "crossplane-system"),
			expected: append(list{
				withStatus(composes(smallest, licenseObjects), merge(sharedLicense, conflict("platform/test-xr"))),
			}, expectLicense("uxp-license-shared", "crossplane-system")...),
		},

		// A holder keeps its claim while it has the license installed, also after its spec moved to another Secret, so an
		// older XR that asks for the held Secret is refused: it gets no license and no licensed feature, and the message names
		// the holder, not the oldest that asks.
		{
			name: "license-repointed-holder-outranks-older",
			xr: xrAs(created("test-xr", "platform", "2026-01-01T00:00:00Z"),
				merge(sharedLicense, licensedFeatures)),
			extra: list{
				holding(sharedLicense, asking(otherLicense, "newer-xr", "2026-02-01T00:00:00Z")),
				sharing("oldest-xr", "2025-12-01T00:00:00Z"),
				holding(otherLicense, asking(otherLicense, "other-xr", "2025-11-01T00:00:00Z")),
			},
			expected: list{
				merge(
					withStatus(composes(smallest), conflict("platform/newer-xr")),
					obj{"(status.controlplane.license == null)": true},
				),
			},
		},

		// With several sharers and none that holds the Secret (old-xr holds another), the message names the oldest, not
		// whichever older peer is listed first, nor one without a creationTimestamp.
		{
			name: "license-sharers-names-oldest",
			xr:   xrAs(created("test-xr", "platform", "2026-03-01T00:00:00Z"), sharedLicense),
			extra: list{
				undated(sharing("undated-xr", "")),
				sharing("mid-xr", "2026-02-01T00:00:00Z"),
				holding(license("uxp-license-old", "crossplane-system"), sharing("old-xr", "2026-01-01T00:00:00Z")),
			},
			expected: list{withStatus(composes(smallest), conflict("platform/old-xr"))},
		},

		// A terminating ControlPlane holds no claim, whether or not it has the license, so its replacement installs it without
		// waiting out the older one's teardown. Of the others the oldest gets it.
		{
			name: "license-terminating-peer-holds-no-claim",
			xr:   xrAs(created("test-xr", "platform", "2026-02-01T00:00:00Z"), sharedLicense),
			extra: list{
				terminating(holding(sharedLicense, sharing("older-xr", "2026-01-01T00:00:00Z"))),
				terminating(sharing("oldest-xr", "2025-12-01T00:00:00Z")),
				sharing("newer-xr", "2026-03-01T00:00:00Z"),
			},
			expected: list{
				withStatus(composes(smallest, licenseObjects), merge(sharedLicense, noConflict)),
			},
		},

		// On conflict an XR keeps the license it has installed, from the Secret it was installed from, so re-pointing it at a
		// claimed Secret neither removes nor swaps the live License. The Secret's namespace is neither the spec's nor that of
		// the copy in the cluster.
		{
			name:     "license-conflict-keeps-installed-one",
			xr:       xrAs(created("test-xr", "platform", "2026-02-01T00:00:00Z"), sharedLicense),
			extra:    list{sharing("older-xr", "2026-01-01T00:00:00Z")},
			observed: installedLicense("platform", "uxp-license-test-cp", "default"),
			expected: append(list{
				withStatus(composes(smallest, licenseObjects),
					merge(license("uxp-license-test-cp", "default"), conflict("platform/older-xr"))),
			}, expectLicense("uxp-license-test-cp", "default")...),
		},
	}
}
