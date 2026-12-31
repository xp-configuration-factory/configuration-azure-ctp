package main

// The control plane with every add-on on, in the states it goes through: with nothing observed, with every gate open
// and settled, in each managementMode, settled with one gate closed again, without the location of the backup or with
// another one, and with everything switched off. What it composes is in fullresources.go.
//
// The XR's name, its id and its namespace differ, and so does every parameter from its default and from every other
// one. The names of the composed resources come from the id, the storage account's from backup.location, and their
// namespace from the XR.
//
// An observed resource keeps its observed name in the render, whatever the function calls it. So a name is only proven
// where the resource isn't observed: in the first render, or once the gates are open. Of the six resources that both
// of these leave out, full-observe-only proves the names of k8gb-ip-role and knative-serving-cr, full-restores that of
// backup-restore, and backup-alone and features-without-license the others.

import "slices"

func fullXR(parameters obj) obj {
	return controlPlane(created("my-xr", fullNamespace, fullCreated), merge(fullParameters, parameters))
}

// settledXR is the XR once the parent zone has got the address of k8gb, which the function reads back from the status. A
// render keeps every key of that status, unlike Crossplane, so only the delegationRecord proves that the function still
// has the address, and a case without it takes fullXR.
func settledXR(parameters obj) obj {
	return withStatus(fullXR(parameters), obj{"k8gb": obj{"glueAddresses": list{"203.0.113.10"}}})
}

// --- The management policies of each managementMode ---

type mode string

const (
	full        mode = "Full"
	provision   mode = "Provision"
	observeOnly mode = "ObserveOnly"
	deprovision mode = "Deprovision"
)

var (
	policies = map[mode]list{
		full:        {"*"},
		provision:   {"Observe", "Create", "Update", "LateInitialize"},
		observeOnly: {"Observe"},
		deprovision: {"Create", "Delete", "Observe"},
	}
	// Only Full deletes the backups.
	storagePolicies = map[mode]list{
		full:        policies[full],
		provision:   policies[provision],
		observeOnly: policies[observeOnly],
		deprovision: {"Observe", "Create"},
	}
	// Installed once and then left alone: each upgrade would empty the Secret with its certificates.
	operatorPolicies = map[mode]list{
		full:        {"Create", "Observe"},
		provision:   {"Create", "Observe"},
		observeOnly: {"Observe"},
		deprovision: {"Create", "Observe"},
	}
	// Both patch what UXP's chart installed, so no mode deletes it.
	patchPolicies = map[mode]list{
		full:        policies[provision],
		provision:   policies[provision],
		observeOnly: policies[observeOnly],
		deprovision: {"Create", "Observe"},
	}
	// The CoreDNS Service is the chart's; it is only read. So is a Restore that is there: another one would put the old
	// state back. Deprovision composes none.
	readOnly = map[mode]list{
		full:        {"Observe"},
		provision:   {"Observe"},
		observeOnly: {"Observe"},
		deprovision: {"Observe"},
	}

	ownPolicies = map[string]map[mode]list{
		"backup-storage-account":   storagePolicies,
		"backup-container":         storagePolicies,
		"knative-operator-release": operatorPolicies,
		"backup-sa":                patchPolicies,
		"controller-restart":       patchPolicies,
		"k8gb-coredns-observe":     readOnly,
		"backup-restore":           readOnly,
	}
)

// in sets the management policies of the resource in this mode. A Usage has none.
func in(m mode) option {
	return func(r *composed) {
		switch r.resourceType {
		case usageType:
		case networkType, aksType:
			withSpec("parameters.managementPolicies", policies[m])(r)
		default:
			own, ok := ownPolicies[r.annotations[resourceName].(string)]
			if !ok {
				own = policies
			}
			withSpec("managementPolicies", own[m])(r)
		}
	}
}

// --- What is observed ---

// What the function reads from observed resources that are no release: the status, by composition resource name.
var fullStatus = map[string]obj{
	"aks": {"aks": obj{
		"clusterName":         "my-xr-0123456789ab",
		"oidcUrl":             fullOIDCURL,
		"identityPrincipalId": fullClusterPrincipalID,
		"nodes":               obj{"vmSize": "Standard_D8s_v5"},
	}},
	"k8gb-ip": {"atProvider": obj{
		"ipAddress": "203.0.113.10",
		"id":        fullResourceGroup + "/providers/Microsoft.Network/publicIPAddresses/my-ctp-k8gb-ip",
	}},
	"backup-identity": {"atProvider": obj{
		"clientId":    fullBackupClientID,
		"principalId": fullBackupPrincipalID,
	}},
	"backup-storage-account": {"atProvider": obj{"id": fullStorageAccountID}},
	"backup-container":       containerIn("myctpbackups", "uxp-nightly"),
	"backup-role":            roleOn(fullBackupPrincipalID, fullStorageAccountID),
	"backup-source-role":     roleOn(fullBackupPrincipalID, fullSourceAccountID),
	"backup-config":          configFor("myctpbackups", "uxp-nightly"),
	"backup-source-config":   configFor("oldctpbackups", "uxp-weekly"),
	"backup-restore":         inTheCluster(obj{"phase": "Completed"}),
	"knative-serving-cr":     inTheCluster(conditions(isReady)),
	"k8gb-coredns-observe": inTheCluster(obj{
		"loadBalancer": obj{"ingress": list{obj{"ip": "203.0.113.10"}}},
	}),
	"backup-schedule": inTheCluster(obj{"lastBackup": "2026-05-04T04:00:00Z"}),
}

// fullObserved is the resource as Crossplane reads it back, with this status.
func fullObserved(key string, status obj) obj {
	return observedIn(fullNamespace, key, fullResources.get(key).ref, status)
}

// readBack is the resource with the status that the function reads, if it reads any, and these conditions.
func readBack(key string, c ...any) obj {
	status := fullStatus[key]
	if fullResources.get(key).resourceType == releaseType {
		status = deployed
	}
	if len(c) > 0 {
		status = merge(status, conditions(c...))
	}
	return fullObserved(key, status)
}

// settled is everything there, with the spec that the function gave it, synced and ready.
func settled() list { return settledExcept("", nil) }

// settledExcept is settled, but for the resource changed: it has this status instead.
func settledExcept(changed string, status obj) list {
	out := make(list, 0, len(fullResources.keys))
	for _, key := range fullResources.keys {
		r := readBack(key, isReady, isSynced)
		if key == changed {
			r = fullObserved(key, status)
		}
		out = append(out, merge(r, obj{"spec": settledSpec(key)}))
	}
	return out
}

// settledWithout is settled, but for the resources missing.
func settledWithout(missing ...string) list {
	return slices.DeleteFunc(settled(), func(r any) bool { return slices.Contains(missing, keyOf(r.(obj))) })
}

// settledSpec is the spec that the function gave the resource.
func settledSpec(key string) obj {
	r := fullResources.get(key)
	in(full)(&r)
	if key == "uxp-release" {
		withArgs(vpa, knative)(&r)
		withBackupIdentity(&r)
	} else if r.resourceType == releaseType {
		withSpec("forProvider.chart.version", "1.2.3")(&r) // in place of anyValue
	}
	return r.spec
}

// gatesOpen is what opens the gates, each with the conditions it has. The rest isn't observed, so that the names in
// that case are the function's. The last two open nothing yet: Knative Serving installs, and no backup has run.
func gatesOpen() list {
	return list{
		readBack("aks"),
		readBack("uxp-release"),
		readBack("certmanager-release"),
		readBack("argocd-release"),
		readBack("knative-operator-release"),
		readBack("k8gb-ip"),
		readBack("backup-identity"),
		readBack("backup-storage-account"),
		readBack("envoy-gateway-release", isSynced),
		readBack("vpa-release", isSynced),
		readBack("uxp-license", isReady),
		readBack("k8gb-ip-role", isReady, isSynced),
		fullObserved("knative-serving-cr", inTheCluster(conditions(
			obj{"type": "DependenciesInstalled", "status": "True"},
			notReady,
		))),
		fullObserved("backup-schedule", inTheCluster(obj{})),
	}
}

// unsettled is settled, but neither role is there, nor Knative Serving, and the load balancer of k8gb's CoreDNS has
// another address than the reserved one.
func unsettled() list {
	missing := []string{"backup-role", "k8gb-ip-role", "knative-serving-cr"}
	observed := settledExcept("k8gb-coredns-observe", merge(
		inTheCluster(obj{"loadBalancer": obj{"ingress": list{obj{"hostname": "lb.example.org"}}}}),
		conditions(isReady, isSynced),
	))
	return slices.DeleteFunc(observed, func(r any) bool { return slices.Contains(missing, keyOf(r.(obj))) })
}

// --- What is expected ---

// wholeFull expects the whole resource as fullresources.go has it, in mode Full, with these options on top.
func wholeFull(key string, opts ...option) obj {
	r := fullResources.get(key)
	for _, opt := range append([]option{in(full)}, opts...) {
		opt(&r)
	}
	return exactResource(r.ref, fullNamespace, r.annotations, r.spec)
}

// markedReady is what the function does with a release once it is deployed.
var markedReady = withAnnotation("crossplane.io/ready", "True")

// The releases that it does that with: all but the VPA's.
var releasesMarkedReady = []string{
	"uxp-release", "certmanager-release", "envoy-gateway-release", "argocd-release", "knative-operator-release",
	"k8gb-release",
}

// feature is a feature of UXP: the argument that switches it on, and the capability in UXP's configuration.
type feature struct{ arg, capability string }

var (
	vpa     = feature{"--enable-provider-vpa", "ProviderVPA"}
	knative = feature{"--enable-knative-runtime", "FunctionKnativeRuntime"}
)

func withArgs(features ...feature) option {
	args := make(list, 0, len(features))
	for _, f := range features {
		args = append(args, f.arg)
	}
	return withSpec("forProvider.values.upbound.manager.args", args)
}

// withBackupIdentity is what UXP's release has once the identity of the backups reported its client id.
var withBackupIdentity = withSpec("forProvider.values.upbound.manager.customAnnotations", identityAnnotation(fullBackupClientID))

func withCapabilities(features ...feature) option {
	capabilities := make(list, 0, len(features))
	for _, f := range features {
		capabilities = append(capabilities, f.capability)
	}
	return withSpec("forProvider.manifest.spec.capabilities", capabilities)
}

// wholeFirst expects what the first render composes, whole.
func wholeFirst() list {
	out := make(list, 0, len(atFirst))
	for _, key := range atFirst {
		out = append(out, wholeFull(key))
	}
	return out
}

// wholeAll expects these resources in this mode, in a control plane that has the identity of the backups, these UXP
// features and these releases deployed.
func wholeAll(m mode, keys, deployed []string, features ...feature) list {
	out := make(list, 0, len(keys))
	for _, key := range keys {
		opts := []option{in(m)}
		if slices.Contains(deployed, key) {
			opts = append(opts, markedReady)
		}
		switch key {
		case "uxp-release":
			opts = append(opts, withArgs(features...), withBackupIdentity)
		case "upbound-runtime-config":
			opts = append(opts, withCapabilities(features...))
		}
		out = append(out, wholeFull(key, opts...))
	}
	return out
}

// composesFull expects the XR to compose exactly these resources, to be Ready or not, and to have this status, whole.
func composesFull(keys []string, ready string, controlPlane obj) obj {
	refs := make([]ref, 0, len(keys))
	for _, key := range keys {
		refs = append(refs, fullResources.get(key).ref)
	}
	return obj{
		"apiVersion": controlPlaneType.apiVersion,
		"kind":       controlPlaneType.kind,
		"metadata":   obj{"name": "my-xr", "namespace": fullNamespace},
		"spec":       obj{"crossplane": obj{"resourceRefs": resourceRefs(refs)}},
		"status": obj{
			"(conditions[?type == 'Ready'] | [0].status)": ready,
			"controlplane": exact(controlPlane),
		},
	}
}

// What waits for its first creation: for a release, the license or a value in a status.
var (
	behindUXP = []string{
		"backup-identity", "backup-federation", "backup-role", "backup-source-role", "backup-sa", "controller-restart",
	}
	behindEnvoyGateway    = []string{"envoy-proxy-config", "gateway-class", "argocd-gateway", "argocd-httproute"}
	behindKnativeOperator = []string{"knative-serving-ns", "knative-serving-cr"}
	behindCertManager     = slices.Concat([]string{"argocd-issuer", "argocd-cert"}, behindKnativeOperator)
	behindArgoCD          = []string{"argocd-app"}
	behindLicense         = slices.Concat([]string{"vpa-release", "knative-operator-release"}, behindKnativeOperator)
	behindPublicIP        = []string{"k8gb-ip-role", "usage-k8gb-ip-role-release"}
	behindAKS             = slices.Concat(behindUXP, behindPublicIP)

	atFirst = fullResources.without(slices.Concat(
		behindAKS, behindEnvoyGateway, behindCertManager, behindArgoCD, behindLicense,
		[]string{"k8gb-release", "upbound-runtime-config", "backup-restore"},
	)...)
	// The Restore is the last to come: UXP needs its access to the backup first.
	allButRestore = fullResources.without("backup-restore")
)

// --- The status of the XR ---

const (
	fullNSName  = "gslb-ns-eu-one-gslb-apps.example.org"
	fullCreated = "2026-04-30T09:15:42Z"
)

var (
	noDelegation = obj{"enabled": "yes", "nsName": fullNSName}

	fullFirstStatus = obj{
		"created":                        fullCreated,
		"uxp":                            obj{"version": "2.3.0-up.2", "ready": false},
		"backup":                         obj{"enabled": "yes", "containerRef": "myctpbackups/uxp-nightly"},
		"resources":                      obj{"total": 0, "synced": 0, "ready": 0, "syncedAndReady": 0},
		"nodes":                          obj{"vmSize": "Standard_D8s_v5"},
		"license":                        obj{"secretRef": obj{"name": "uxp-license-my-ctp", "namespace": "licenses"}},
		"providerVerticalPodAutoscaling": obj{"enabled": "yes"},
		"knative":                        obj{"enabled": "yes"},
		"k8gb":                           noDelegation,
		"conditions":                     list{waiting(0, 0)},
	}
	// With the gates open.
	openStatus = merge(fullFirstStatus, obj{
		"clusterName": "my-xr-0123456789ab",
		"uxp":         obj{"version": "2.3.0-up.2", "ready": true},
		"backup": obj{
			"enabled":          "yes",
			"containerRef":     "myctpbackups/uxp-nightly",
			"identityClientId": fullBackupClientID,
		},
		"nodes": obj{"vmSize": "Standard_D8s_v5", "currentVmSize": "Standard_D8s_v5"},
	})
	settledStatus = merge(openStatus, obj{
		"backup": obj{
			"enabled":          "yes",
			"containerRef":     "myctpbackups/uxp-nightly",
			"identityClientId": fullBackupClientID,
			"lastBackupTime":   "2026-05-04T04:00:00Z",
		},
		"resources": obj{"total": 57, "synced": 57, "ready": 57, "syncedAndReady": 57},
		"k8gb": obj{
			"enabled":         "yes",
			"nsName":          fullNSName,
			"coreDNSEndpoint": "203.0.113.10",
			"glueAddresses":   list{"203.0.113.10"},
			"delegationRecord": "gslb.apps.example.org. 30 IN NS " + fullNSName + ".\n" +
				fullNSName + ". 30 IN A 203.0.113.10",
		},
		"conditions": list{obj{
			"type":    "Ready",
			"status":  "True",
			"reason":  "Available",
			"message": "Control plane is ready",
		}},
	})
	// Settled, but for one resource.
	oneNotReady = merge(settledStatus, obj{
		"resources":  obj{"total": 57, "synced": 57, "ready": 56, "syncedAndReady": 56},
		"conditions": list{waiting(56, 57)},
	})
)

// --- The cases ---

// gateClosed is settled, then the resource key has this status instead. Crossplane deletes what drops out of the render,
// so nothing may: every resource stays, as it is. Only a release that isn't deployed is no longer marked as ready.
func gateClosed(name, key string, reported obj, ready string, status obj) testCase {
	marked := releasesMarkedReady
	if fullResources.get(key).resourceType == releaseType {
		marked = slices.DeleteFunc(slices.Clone(marked), func(release string) bool { return release == key })
	}
	return testCase{
		name:     name,
		xr:       settledXR(nil),
		observed: settledExcept(key, reported),
		expected: append(list{composesFull(fullResources.keys, ready, status)}, wholeAll(full, fullResources.keys, marked, vpa, knative)...),
	}
}

// releaseFailed closes the gate of a release.
func releaseFailed(name, key string, status obj) testCase {
	return gateClosed(name, key, merge(obj{"atProvider": obj{"state": "failed"}}, conditions(notReady, isSynced)), "False", status)
}

// notReadyAnyMore closes the gate of a resource that has to be ready, or whose object in the cluster has to be.
func notReadyAnyMore(name, key string) testCase {
	return gateClosed(name, key, conditions(notReady, isSynced), "False", oneNotReady)
}

// statusEmpty closes the gates of a resource that reports nothing any more besides being synced and ready.
func statusEmpty(name, key string, status obj) testCase {
	return gateClosed(name, key, conditions(isReady, isSynced), "True", status)
}

// locationTakenOut has everything there, and an XR whose backup is still on but no longer says where, nor in which
// region. The storage, what uses it and UXP's access to it stay as they are: in mode Full the backups would go with it.
func locationTakenOut() testCase {
	return testCase{
		name: "full-backup-location-taken-out",
		xr: less(less(settledXR(nil), "spec.parameters.backup.location"),
			"spec.parameters.backup.bucketRegion"),
		observed: settled(),
		expected: append(list{
			composesFull(fullResources.keys, "True", merge(settledStatus, obj{
				"conditions": append(slices.Clone(settledStatus["conditions"].(list)), locationMissing(
					"Backup is on, but spec.parameters.backup.location is missing or isn't <storage account>/<container>. "+
						"What is composed of the backup stays and uses myctpbackups/uxp-nightly, but a part that is missing "+
						"isn't composed. Set the location to myctpbackups/uxp-nightly to keep this storage.")),
			})),
		}, wholeAll(full, fullResources.keys, releasesMarkedReady, vpa, knative)...),
	}
}

// locationChanged has everything there, and an XR whose backup is to go to another storage account, container and
// region. Everything stays as it is, for the storage in use, and a condition names both locations.
func locationChanged() testCase {
	return testCase{
		name: "full-backup-location-changed",
		xr: set(set(settledXR(nil), "spec.parameters.backup.location", "newctpbackups/uxp-hourly"),
			"spec.parameters.backup.bucketRegion", "uksouth"),
		observed: settled(),
		expected: append(list{
			composesFull(fullResources.keys, "True", merge(settledStatus, obj{
				"conditions": append(slices.Clone(settledStatus["conditions"].(list)),
					locationImmutable("myctpbackups/uxp-nightly", "newctpbackups/uxp-hourly")),
			})),
		}, wholeAll(full, fullResources.keys, releasesMarkedReady, vpa, knative)...),
	}
}

// switchedOff has everything there, and an XR that asks for none of the add-ons any more, nor for a license. What was
// theirs goes.
func switchedOff() testCase {
	off := obj{"enabled": "no"}
	return testCase{
		name: "full-switched-off",
		xr: less(fullXR(obj{
			"backup": off, "providerVerticalPodAutoscaling": off, "knative": off, "k8gb": off, "argocd": off,
		}), "spec.parameters.license"),
		observed: settled(),
		expected: list{
			composesFull([]string{
				"network", "aks", "uxp-release", "certmanager-release", "usage-aks-network", "usage-release-aks",
			}, "True", merge(less(less(settledStatus, "backup"), "license"), obj{
				"providerVerticalPodAutoscaling": off,
				"knative":                        off,
				"k8gb":                           off,
			})),
			wholeFull("uxp-release", markedReady),
		},
	}
}

func fullCases() []testCase {
	return []testCase{
		// Nothing is observed. Every name here is the function's.
		{
			name:     "full-first-render",
			xr:       fullXR(nil),
			expected: append(list{composesFull(atFirst, "False", fullFirstStatus)}, wholeFirst()...),
		},

		// Every resource but the Restore. Knative Serving isn't ready yet, so UXP doesn't use it. k8gb's release isn't
		// there yet, so it isn't marked.
		{
			name:     "full-gates-open-provision",
			xr:       fullXR(obj{"managementMode": "Provision"}),
			observed: gatesOpen(),
			expected: append(list{
				composesFull(allButRestore, "False", merge(openStatus, obj{
					"resources":  obj{"total": 14, "synced": 3, "ready": 2, "syncedAndReady": 1},
					"conditions": list{waiting(1, 14)},
				})),
			}, wholeAll(provision, allButRestore, []string{
				"uxp-release", "certmanager-release", "envoy-gateway-release", "argocd-release",
				"knative-operator-release",
			}, vpa)...),
		},

		// All is there: every resource once more, and the status.
		{
			name:     "full-settled",
			xr:       settledXR(nil),
			observed: settled(),
			expected: append(list{
				composesFull(fullResources.keys, "True", settledStatus),
			}, wholeAll(full, fullResources.keys, releasesMarkedReady, vpa, knative)...),
		},

		// The last one. Nothing updates the Restore or deletes it with its Object.
		{
			name:     "full-restores",
			xr:       settledXR(nil),
			observed: withCurrentUXP(settledWithout("backup-restore")),
			expected: list{wholeFull("backup-restore", withSpec("managementPolicies", list{"Observe", "Create"}))},
		},

		// The other two modes. k8gb's release waits for its role, but one that is there stays, and so does what UXP uses.
		// The parent zone gets no address that the load balancer doesn't have. Nothing is restored on the way out.
		{
			name:     "full-observe-only",
			xr:       fullXR(obj{"managementMode": "ObserveOnly"}),
			observed: unsettled(),
			expected: append(list{
				composesFull(fullResources.keys, "False", merge(settledStatus, obj{
					"resources": obj{"total": 54, "synced": 54, "ready": 54, "syncedAndReady": 54},
					"k8gb":      merge(noDelegation, obj{"coreDNSEndpoint": "lb.example.org"}),
				})),
			}, wholeAll(observeOnly, fullResources.keys, releasesMarkedReady, vpa, knative)...),
		},
		{
			name:     "full-deprovision",
			xr:       settledXR(obj{"managementMode": "Deprovision"}),
			observed: settled(),
			expected: append(list{
				composesFull(allButRestore, "True", settledStatus),
			}, wholeAll(deprovision, allButRestore, releasesMarkedReady, vpa, knative)...),
		},

		// What closes a gate.
		releaseFailed("full-uxp-failed", "uxp-release", set(oneNotReady, "uxp.ready", false)),
		releaseFailed("full-envoy-gateway-failed", "envoy-gateway-release", oneNotReady),
		releaseFailed("full-cert-manager-failed", "certmanager-release", oneNotReady),
		releaseFailed("full-knative-operator-failed", "knative-operator-release", oneNotReady),
		releaseFailed("full-vpa-failed", "vpa-release", oneNotReady),
		releaseFailed("full-argocd-failed", "argocd-release", oneNotReady),
		releaseFailed("full-k8gb-failed", "k8gb-release", oneNotReady),
		notReadyAnyMore("full-license-not-ready", "uxp-license"),
		notReadyAnyMore("full-knative-not-serving", "knative-serving-cr"),
		notReadyAnyMore("full-k8gb-role-not-ready", "k8gb-ip-role"),

		// The rest is ready, only a status is empty. What a resource needs from it, it keeps from its own spec, and the
		// parent zone keeps its delegation.
		statusEmpty("full-aks-without-status", "aks", less(less(settledStatus, "clusterName"), "nodes.currentVmSize")),
		statusEmpty("full-k8gb-ip-without-status", "k8gb-ip", settledStatus),
		statusEmpty("full-backup-identity-without-status", "backup-identity", settledStatus),
		statusEmpty("full-storage-account-without-status", "backup-storage-account", settledStatus),

		locationTakenOut(),
		locationChanged(),
		switchedOff(),
	}
}
