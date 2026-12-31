package main

// Everything that the XR with every add-on on composes: 57 resources, each written out whole with its name, annotations
// and spec. The cases that render it are in full.go.

import (
	"fmt"
	"slices"
)

const fullNamespace = "platform"

// Without managementMode, whose default is Full. The cases for the other modes set it.
var fullParameters = obj{
	"id":                 "my-ctp",
	"location":           "westeurope",
	"providerConfigName": "azure-platform",
	"version":            "1.33",
	"nodes":              obj{"count": 5, "vmSize": "Standard_D8s_v5", "availabilityZones": list{"1", "3"}},
	"network":            obj{"addressRange": "172.20.0.0/16", "generalSubnetRange": "172.20.3.0/24"},
	"uxp":                obj{"version": "2.3.0-up.2"},
	"backup": obj{
		"enabled":      "yes",
		"location":     "myctpbackups/uxp-nightly",
		"bucketRegion": "northeurope",
		"schedule":     "0 4 * * *",
		"installFrom": obj{
			"location":         "oldctpbackups/uxp-weekly",
			"storageAccountId": fullSourceAccountID,
			"name":             "old-ctp-042",
		},
	},
	"license": obj{"secretRef": obj{"name": "uxp-license-my-ctp", "namespace": "licenses"}},
	"providerVerticalPodAutoscaling": obj{
		"enabled":   "yes",
		"minCpu":    "150m",
		"maxCpu":    "3",
		"minMemory": "120Mi",
		"maxMemory": "3500Mi",
	},
	"knative": obj{"enabled": "yes"},
	// The strategy reaches nothing.
	"k8gb": obj{
		"enabled":       "yes",
		"dnsZone":       "gslb.apps.example.org",
		"parentZone":    "example.org",
		"clusterGeoTag": "eu-one",
		"strategy":      "roundRobin",
	},
	"argocd": obj{
		"enabled":  "yes",
		"hostname": "argocd.example.org",
		"url":      "https://git.example.org/apps",
	},
}

// What the function reads from observed resources and passes on.
const (
	fullOIDCURL            = "https://westeurope.oic.prod-aks.azure.com/tenant-id/issuer-id/"
	fullClusterPrincipalID = "cluster-principal-id"
	fullBackupClientID     = "backup-client-id"
	fullBackupPrincipalID  = "backup-principal-id"
	fullResourceGroup      = "/subscriptions/subscription-id/resourceGroups/observed-rg"
	fullStorageAccountID   = fullResourceGroup + "/providers/Microsoft.Storage/storageAccounts/myctpbackups"
)

// fullSourceAccountID is the storage account of the backup to restore. It is in another subscription.
const fullSourceAccountID = "/subscriptions/other-subscription-id/resourceGroups/old-ctp-rg" +
	"/providers/Microsoft.Storage/storageAccounts/oldctpbackups"

// composed is a composed resource.
type composed struct {
	ref
	annotations obj
	spec        obj
}

// catalog is the composed resources by their composition resource names, in a fixed order.
type catalog struct {
	keys  []string
	byKey map[string]composed
}

// option changes one thing about a resource that differs from the others of its sort.
type option func(*composed)

// withSpec sets the field at a path in the spec, "a.b".
func withSpec(path string, value any) option {
	return func(r *composed) { r.spec = set(r.spec, path, value) }
}

func withAnnotation(key, value string) option {
	return func(r *composed) { r.annotations = merge(r.annotations, obj{key: value}) }
}

func withExternalName(name string) option { return withAnnotation(externalName, name) }

func (c *catalog) add(key string, r ref, spec obj, opts ...option) {
	if _, ok := c.byKey[key]; ok {
		panic("resource " + key + " is there twice")
	}
	added := composed{ref: r, annotations: obj{resourceName: key}, spec: spec}
	for _, opt := range opts {
		opt(&added)
	}
	c.keys = append(c.keys, key)
	c.byKey[key] = added
}

func (c *catalog) get(key string) composed {
	r, ok := c.byKey[key]
	if !ok {
		panic("no resource " + key)
	}
	return r
}

// without is the keys of all resources but these.
func (c *catalog) without(missing ...string) []string {
	for _, key := range missing {
		c.get(key) // panics where there is none
	}
	return slices.DeleteFunc(slices.Clone(c.keys), func(key string) bool { return slices.Contains(missing, key) })
}

// inAzure adds a managed resource.
func (c *catalog) inAzure(key string, r ref, provider obj, opts ...option) {
	c.add(key, r, obj{
		"providerConfigRef": obj{"kind": "ProviderConfig", "name": "azure-platform"},
		"forProvider":       provider,
	}, opts...)
}

// inCluster adds an object in the new cluster.
func (c *catalog) inCluster(key, name string, m obj, opts ...option) {
	c.add(key, ref{objectType, name}, obj{
		"providerConfigRef": obj{"kind": "ProviderConfig", "name": "my-ctp"},
		"forProvider":       obj{"manifest": m},
	}, opts...)
}

// chart adds a Helm release in the new cluster. provider has the rest of its forProvider.
func (c *catalog) chart(key, name, chartName, repository string, provider obj, opts ...option) {
	c.add(key, ref{releaseType, name}, obj{
		"providerConfigRef": obj{"kind": "ProviderConfig", "name": "my-ctp"},
		"forProvider": merge(obj{
			"chart":               obj{"name": chartName, "repository": repository, "version": anyValue{}},
			"skipCreateNamespace": false,
			"wait":                true,
		}, provider),
	}, opts...)
}

// usage adds a Usage: the resource `of` isn't deleted before the resource `by` is gone.
func (c *catalog) usage(key, of, by, reason string) {
	used, user := c.get(of), c.get(by)
	c.add(key, ref{usageType, "my-ctp-" + key}, obj{
		"of": obj{
			"apiVersion":  used.apiVersion,
			"kind":        used.kind,
			"resourceRef": obj{"name": used.name, "namespace": fullNamespace},
		},
		"by": obj{
			"apiVersion":  user.apiVersion,
			"kind":        user.kind,
			"resourceRef": obj{"name": user.name},
		},
		"reason":         reason,
		"replayDeletion": true,
	})
}

// inResourceGroup adds the selector of the resource group that the Network makes.
func inResourceGroup(provider obj) obj {
	return merge(provider, obj{"resourceGroupNameSelector": obj{
		"matchLabels": obj{"azure.platform.upbound.io/network-id": "my-ctp"},
	}})
}

var fullResources = composeFull()

func composeFull() *catalog {
	c := &catalog{byKey: map[string]composed{}}
	addCluster(c)
	addBackup(c)
	addBackupAccess(c)
	addLicensedFeatures(c)
	addEnvoyGateway(c)
	addK8gb(c)
	addArgoCD(c)
	addUsages(c)
	if len(c.keys) != 57 {
		panic(fmt.Sprintf("%d resources, not 57", len(c.keys)))
	}
	return c
}

// The cluster, UXP and cert-manager.
func addCluster(c *catalog) {
	c.add("network", ref{networkType, "my-ctp"}, parameters(obj{
		"id":                 "my-ctp",
		"region":             "westeurope",
		"addressRange":       "172.20.0.0/16",
		"generalSubnetRange": "172.20.3.0/24",
		"providerConfigName": "azure-platform",
	}))
	c.add("aks", ref{aksType, "my-ctp"}, parameters(obj{
		"id":      "my-ctp",
		"region":  "westeurope",
		"version": "1.33",
		"nodes": obj{
			"count":             5,
			"instanceType":      "Standard_D8s_v5",
			"availabilityZones": list{"1", "3"},
		},
		"providerConfigName": "azure-platform",
	}))
	c.chart("uxp-release", "my-ctp-uxp", "crossplane", "oci://xpkg.upbound.io/upbound", obj{
		"namespace":   "crossplane-system",
		"waitTimeout": "20m",
		"values":      obj{"upbound": obj{"manager": obj{"metering": uxpMetering}}},
	}, withSpec("forProvider.chart.version", "2.3.0-up.2"))
	c.chart("certmanager-release", "my-ctp-certmanager", "cert-manager", "https://charts.jetstack.io", obj{
		"namespace": "cert-manager",
		"set":       list{obj{"name": "crds.enabled", "value": "true"}},
	})
}

func addBackup(c *catalog) {
	c.inAzure("backup-storage-account", ref{accountType, "myctpbackups"}, inResourceGroup(obj{
		"location":               "northeurope",
		"accountTier":            "Standard",
		"accountReplicationType": "LRS",
		"accountKind":            "StorageV2",
	}), withExternalName("myctpbackups"))
	c.inAzure("backup-container", ref{containerType, "my-ctp-backup-container"}, obj{
		"storageAccountNameRef": obj{"name": "myctpbackups"},
		"containerAccessType":   "private",
	}, withExternalName("uxp-nightly"))
	c.inCluster("backup-config", "my-ctp-backup-config", obj{
		"apiVersion": "admin.uxp.upbound.io/v1beta1",
		"kind":       "BackupConfig",
		"metadata":   obj{"name": "my-ctp-backup"},
		"spec": obj{"objectStorage": obj{
			"provider":    "Azure",
			"bucket":      "uxp-nightly",
			"credentials": obj{"source": "InjectedIdentity"},
			"config":      obj{"storage_account": "myctpbackups"},
		}},
	})
	c.inCluster("backup-rbac", "my-ctp-backup-rbac", obj{
		"apiVersion": "rbac.authorization.k8s.io/v1",
		"kind":       "ClusterRole",
		"metadata":   obj{"name": "upbound-backup-storeconfigs"},
		"rules": list{obj{
			"apiGroups": list{"secrets.crossplane.io"},
			"resources": list{"storeconfigs"},
			"verbs":     list{"get", "list"},
		}},
	})
	c.inCluster("backup-rbac-binding", "my-ctp-backup-rbac-binding", obj{
		"apiVersion": "rbac.authorization.k8s.io/v1",
		"kind":       "ClusterRoleBinding",
		"metadata":   obj{"name": "upbound-backup-storeconfigs"},
		"roleRef": obj{
			"apiGroup": "rbac.authorization.k8s.io",
			"kind":     "ClusterRole",
			"name":     "upbound-backup-storeconfigs",
		},
		"subjects": list{obj{
			"kind":      "ServiceAccount",
			"name":      "upbound-controller-manager",
			"namespace": "crossplane-system",
		}},
	})
	c.inCluster("backup-schedule", "my-ctp-backup-schedule", obj{
		"apiVersion": "admin.uxp.upbound.io/v1beta1",
		"kind":       "BackupSchedule",
		"metadata":   obj{"name": "my-ctp-schedule"},
		"spec": obj{
			"schedule":  "0 4 * * *",
			"configRef": obj{"name": "my-ctp-backup"},
			"excludedResources": list{
				"backups.admin.uxp.upbound.io",
				"backupschedules.admin.uxp.upbound.io",
				"restores.admin.uxp.upbound.io",
			},
		},
	})
	c.inCluster("backup-restore", "my-ctp-backup-restore", obj{
		"apiVersion": "admin.uxp.upbound.io/v1beta1",
		"kind":       "Restore",
		"metadata":   obj{"name": "my-ctp-restore"},
		"spec":       obj{"configRef": obj{"name": "my-ctp-backup-source"}, "backupName": "old-ctp-042"},
	})
	c.inCluster("backup-source-config", "my-ctp-backup-source-config", obj{
		"apiVersion": "admin.uxp.upbound.io/v1beta1",
		"kind":       "BackupConfig",
		"metadata":   obj{"name": "my-ctp-backup-source"},
		"spec": obj{"objectStorage": obj{
			"provider":    "Azure",
			"bucket":      "uxp-weekly",
			"credentials": obj{"source": "InjectedIdentity"},
			"config":      obj{"storage_account": "oldctpbackups"},
		}},
	})
}

// UXP's access to the storage account and to the one it restores from, through AKS workload identity.
func addBackupAccess(c *catalog) {
	c.inAzure("backup-identity", ref{identityType, "my-ctp-backup-identity"}, inResourceGroup(obj{
		"name":     "my-ctp-backup-identity",
		"location": "westeurope",
	}), withExternalName(fullResourceGroup+"/providers/Microsoft.ManagedIdentity/userAssignedIdentities/my-ctp-backup-identity"))
	c.inAzure("backup-federation", ref{federationType, "my-ctp-backup-federation"}, inResourceGroup(obj{
		"parentIdRef": obj{"name": "my-ctp-backup-identity"},
		"audience":    list{"api://AzureADTokenExchange"},
		"issuer":      fullOIDCURL,
		"subject":     "system:serviceaccount:crossplane-system:upbound-controller-manager",
	}))
	c.inAzure("backup-role", ref{roleAssignmentType, "my-ctp-backup-role"}, obj{
		"name":               roleName(fullStorageAccountID, "Storage Blob Data Contributor", fullBackupPrincipalID),
		"principalId":        fullBackupPrincipalID,
		"roleDefinitionName": "Storage Blob Data Contributor",
		"scope":              fullStorageAccountID,
	}, withExternalName(roleID(fullStorageAccountID, roleName(fullStorageAccountID, "Storage Blob Data Contributor", fullBackupPrincipalID))))
	c.inAzure("backup-source-role", ref{roleAssignmentType, "my-ctp-backup-source-role"}, obj{
		"name":               roleName(fullSourceAccountID, "Storage Blob Data Reader", fullBackupPrincipalID),
		"principalId":        fullBackupPrincipalID,
		"roleDefinitionName": "Storage Blob Data Reader",
		"scope":              fullSourceAccountID,
	}, withExternalName(roleID(fullSourceAccountID, roleName(fullSourceAccountID, "Storage Blob Data Reader", fullBackupPrincipalID))))
	c.inCluster("backup-sa", "my-ctp-backup-sa", obj{
		"apiVersion": "v1",
		"kind":       "ServiceAccount",
		"metadata": obj{
			"name":        "upbound-controller-manager",
			"namespace":   "crossplane-system",
			"annotations": identityAnnotation(fullBackupClientID),
			"labels":      obj{"azure.workload.identity/use": "true"},
		},
	})
	c.inCluster("controller-restart", "my-ctp-controller-restart", obj{
		"apiVersion": "apps/v1",
		"kind":       "Deployment",
		"metadata": obj{
			"name":        "upbound-controller-manager",
			"namespace":   "crossplane-system",
			"annotations": obj{"kubectl.kubernetes.io/restartedAt": "{{ now }}"},
		},
		"spec": obj{"template": obj{"metadata": obj{"labels": obj{"azure.workload.identity/use": "true"}}}},
	})
}

// The license, and the UXP features that need one.
func addLicensedFeatures(c *catalog) {
	c.inCluster("uxp-license-secret", "my-ctp-uxp-license-secret", obj{
		"apiVersion": "v1",
		"kind":       "Secret",
		"metadata":   obj{"name": "uxp-license-my-ctp", "namespace": "crossplane-system"},
		"type":       "Opaque",
		"data":       obj{},
	}, withSpec("references", list{obj{
		"patchesFrom": obj{
			"apiVersion": "v1",
			"kind":       "Secret",
			"name":       "uxp-license-my-ctp",
			"namespace":  "licenses",
			"fieldPath":  `data["license.json"]`,
		},
		"toFieldPath": `data["license.json"]`,
	}}))
	c.inCluster("uxp-license", "my-ctp-uxp-license", obj{
		"apiVersion": "licensing.upbound.io/v1alpha1",
		"kind":       "License",
		"metadata":   obj{"name": "uxp"},
		"spec":       obj{"secretRef": obj{"name": "uxp-license-my-ctp", "namespace": "crossplane-system"}},
	})
	c.chart("vpa-release", "my-ctp-vpa", "vpa", "https://charts.fairwinds.com/stable",
		obj{"namespace": "kube-system"})
	c.chart("knative-operator-release", "my-ctp-knative-operator",
		"knative-operator", "https://knative.github.io/operator",
		obj{"namespace": "default"})
	c.inCluster("knative-serving-ns", "my-ctp-knative-serving-ns", obj{
		"apiVersion": "v1",
		"kind":       "Namespace",
		"metadata":   obj{"name": "knative-serving"},
	})
	c.inCluster("knative-serving-cr", "my-ctp-knative-serving-cr", obj{
		"apiVersion": "operator.knative.dev/v1beta1",
		"kind":       "KnativeServing",
		"metadata":   obj{"name": "knative-serving", "namespace": "knative-serving"},
		"spec": obj{"config": obj{"network": obj{
			"auto-tls":      "Enabled",
			"http-protocol": "Redirected",
		}}},
	})
	c.inCluster("upbound-runtime-config", "my-ctp-upbound-runtime-config", obj{
		"apiVersion": "pkg.upbound.io/v1beta1",
		"kind":       "UpboundRuntimeConfig",
		"metadata":   obj{"name": "default"},
		"spec": obj{
			"capabilities": list{"ProviderVPA", "FunctionKnativeRuntime"},
			"verticalPodAutoscalerTemplate": autoscalerTemplate(obj{
				"minAllowed": obj{"cpu": "150m", "memory": "120Mi"},
				"maxAllowed": obj{"cpu": "3", "memory": "3500Mi"},
			}),
		},
	})
}

func addEnvoyGateway(c *catalog) {
	c.chart("envoy-gateway-release", "my-ctp-envoy-gateway", "gateway-helm", "oci://docker.io/envoyproxy",
		obj{"namespace": "envoy-gateway-system"})
	c.inCluster("envoy-proxy-config", "my-ctp-envoy-proxy-config", obj{
		"apiVersion": "gateway.envoyproxy.io/v1alpha1",
		"kind":       "EnvoyProxy",
		"metadata":   obj{"name": "eg-proxy", "namespace": "envoy-gateway-system"},
		"spec": obj{"provider": obj{
			"type":       "Kubernetes",
			"kubernetes": obj{"envoyService": obj{"type": "LoadBalancer"}},
		}},
	})
	c.inCluster("gateway-class", "my-ctp-gateway-class", obj{
		"apiVersion": "gateway.networking.k8s.io/v1",
		"kind":       "GatewayClass",
		"metadata":   obj{"name": "eg"},
		"spec": obj{
			"controllerName": "gateway.envoyproxy.io/gatewayclass-controller",
			"parametersRef": obj{
				"group":     "gateway.envoyproxy.io",
				"kind":      "EnvoyProxy",
				"name":      "eg-proxy",
				"namespace": "envoy-gateway-system",
			},
		},
	})
}

// k8gb: a reserved address on the load balancer of its CoreDNS, and the role that lets the cluster's identity attach
// it. The scope is the resource group that the address reports.
func addK8gb(c *catalog) {
	c.inAzure("k8gb-ip", ref{publicIPType, "my-ctp-k8gb-ip"}, inResourceGroup(obj{
		"location":         "westeurope",
		"sku":              "Standard",
		"allocationMethod": "Static",
	}))
	c.inAzure("k8gb-ip-role", ref{roleAssignmentType, "my-ctp-k8gb-ip-role"}, obj{
		"name":                         roleName(fullResourceGroup, "Network Contributor", fullClusterPrincipalID),
		"principalId":                  fullClusterPrincipalID,
		"principalType":                "ServicePrincipal",
		"skipServicePrincipalAadCheck": true,
		"roleDefinitionName":           "Network Contributor",
		"scope":                        fullResourceGroup,
	}, withExternalName(roleID(fullResourceGroup, roleName(fullResourceGroup, "Network Contributor", fullClusterPrincipalID))))
	c.chart("k8gb-release", "my-ctp-k8gb", "k8gb", "https://www.k8gb.io", obj{
		"namespace":   "k8gb",
		"waitTimeout": "8m",
		"values": obj{
			"k8gb": obj{
				"deployCrds":             true,
				"deployRbac":             true,
				"installLegacyCrds":      true,
				"clusterGeoTag":          "eu-one",
				"extGslbClustersGeoTags": "",
				"dnsZones": list{obj{
					"loadBalancedZone": "gslb.apps.example.org",
					"parentZone":       "example.org",
				}},
				"edgeDNSServers": list{"1.1.1.1"},
			},
			"extdns": obj{"enabled": false},
			"coredns": obj{
				"serviceType": "LoadBalancer",
				"servers": list{obj{
					"zones":       list{obj{"zone": ".", "use_tcp": true}}, // UDP and TCP
					"port":        5353,
					"servicePort": 53,
					"plugins":     list{obj{"name": "prometheus", "parameters": "0.0.0.0:9153"}},
				}},
				"service": obj{"annotations": obj{
					"service.beta.kubernetes.io/azure-pip-name":                     "my-ctp-k8gb-ip",
					"service.beta.kubernetes.io/azure-load-balancer-resource-group": "my-ctp-rg",
				}},
			},
		},
	}, withExternalName("k8gb"), withSpec("rollbackLimit", 3))
	c.inCluster("k8gb-coredns-observe", "my-ctp-k8gb-coredns", obj{
		"apiVersion": "v1",
		"kind":       "Service",
		"metadata":   obj{"name": "k8gb-coredns", "namespace": "k8gb"},
	})
}

func addArgoCD(c *catalog) {
	c.chart("argocd-release", "my-ctp-argocd", "argo-cd", "https://argoproj.github.io/argo-helm", obj{
		"namespace": "argocd",
		"values":    obj{"configs": obj{"params": obj{"server.insecure": true}}},
	}, withExternalName("argocd"))
	c.inCluster("argocd-gateway", "my-ctp-argocd-gateway", obj{
		"apiVersion": "gateway.networking.k8s.io/v1",
		"kind":       "Gateway",
		"metadata":   obj{"name": "argocd", "namespace": "argocd"},
		"spec": obj{
			"gatewayClassName": "eg",
			"listeners": list{obj{
				"name":          "https",
				"protocol":      "HTTPS",
				"port":          443,
				"hostname":      "argocd.example.org",
				"allowedRoutes": obj{"namespaces": obj{"from": "Same"}},
				"tls": obj{
					"mode":            "Terminate",
					"certificateRefs": list{obj{"name": "argocd-server-tls"}},
				},
			}},
		},
	})
	c.inCluster("argocd-httproute", "my-ctp-argocd-httproute", obj{
		"apiVersion": "gateway.networking.k8s.io/v1",
		"kind":       "HTTPRoute",
		"metadata":   obj{"name": "argocd-server", "namespace": "argocd"},
		"spec": obj{
			"parentRefs": list{obj{"name": "argocd", "sectionName": "https"}},
			"hostnames":  list{"argocd.example.org"},
			"rules":      list{obj{"backendRefs": list{obj{"name": "argocd-server", "port": 80}}}},
		},
	})
	c.inCluster("argocd-issuer", "my-ctp-argocd-issuer", obj{
		"apiVersion": "cert-manager.io/v1",
		"kind":       "ClusterIssuer",
		"metadata":   obj{"name": "argocd-selfsigned"},
		"spec":       obj{"selfSigned": obj{}},
	})
	c.inCluster("argocd-cert", "my-ctp-argocd-cert", obj{
		"apiVersion": "cert-manager.io/v1",
		"kind":       "Certificate",
		"metadata":   obj{"name": "argocd-server-cert", "namespace": "argocd"},
		"spec": obj{
			"secretName": "argocd-server-tls",
			"dnsNames":   list{"argocd.example.org"},
			"issuerRef":  obj{"name": "argocd-selfsigned", "kind": "ClusterIssuer"},
		},
	})
	c.inCluster("argocd-app", "my-ctp-argocd-app", obj{
		"apiVersion": "argoproj.io/v1alpha1",
		"kind":       "Application",
		"metadata":   obj{"name": "root", "namespace": "argocd"},
		"spec": obj{
			"project": "default",
			"source": obj{
				"repoURL":        "https://git.example.org/apps",
				"path":           ".",
				"targetRevision": "HEAD",
			},
			"destination": obj{"server": "https://kubernetes.default.svc", "namespace": "default"},
			"syncPolicy":  obj{"automated": obj{"prune": true, "selfHeal": true}},
		},
	})
}

// The order of deletion. Nothing in the cluster outlives it, and neither the cluster nor the storage account outlives
// the network, whose resource group they are in.
func addUsages(c *catalog) {
	c.usage("usage-aks-network", "network", "aks",
		"AKS cluster must be fully deleted before the network is removed")
	c.usage("usage-release-aks", "aks", "uxp-release",
		"UXP Helm Release must finish uninstalling before the AKS cluster is deleted")
	c.usage("usage-backup-storage-network", "network", "backup-storage-account",
		"Backup StorageAccount must be deleted before the network's resource group")
	c.usage("usage-backup-container-storage", "backup-storage-account", "backup-container",
		"Backup Container must be deleted before its StorageAccount")
	c.usage("usage-envoy-gateway-aks", "aks", "envoy-gateway-release",
		"Envoy Gateway Release must finish uninstalling before the AKS cluster is deleted")
	c.usage("usage-envoy-proxy-config-aks", "aks", "envoy-proxy-config",
		"Envoy Gateway envoy-proxy-config Object must be removed before the AKS cluster is deleted")
	c.usage("usage-gateway-class-aks", "aks", "gateway-class",
		"Envoy Gateway gateway-class Object must be removed before the AKS cluster is deleted")
	// Its controller cleans up the GatewayClass and what it made for the Gateway.
	c.usage("usage-envoy-gateway-gateway-class", "envoy-gateway-release", "gateway-class",
		"Envoy Gateway must outlive its gateway-class Object so it can finalize it")
	c.usage("usage-envoy-gateway-argocd-gateway", "envoy-gateway-release", "argocd-gateway",
		"Envoy Gateway must outlive the argocd-gateway Object so it can remove the proxy and the load balancer of the Gateway")
	c.usage("usage-k8gb-aks", "aks", "k8gb-release",
		"k8gb Release must finish uninstalling before the AKS cluster is deleted")
	c.usage("usage-k8gb-coredns-aks", "aks", "k8gb-coredns-observe",
		"k8gb CoreDNS observe Object must be removed before the AKS cluster is deleted")
	c.usage("usage-k8gb-ip-release", "k8gb-ip", "k8gb-release",
		"CoreDNS reserved Public IP must be released only after the k8gb Release (and its LB) is gone")
	c.usage("usage-k8gb-ip-role-release", "k8gb-ip-role", "k8gb-release",
		"CoreDNS Public IP RoleAssignment must be released only after the k8gb Release (and its LB) is gone")
	c.usage("usage-argocd-aks", "aks", "argocd-release",
		"ArgoCD Release must finish uninstalling before the AKS cluster is deleted")
	c.usage("usage-argocd-issuer-aks", "aks", "argocd-issuer",
		"ArgoCD argocd-issuer Object must be removed before the AKS cluster is deleted")
	c.usage("usage-argocd-cert-aks", "aks", "argocd-cert",
		"ArgoCD argocd-cert Object must be removed before the AKS cluster is deleted")
	c.usage("usage-argocd-gateway-aks", "aks", "argocd-gateway",
		"ArgoCD argocd-gateway Object must be removed before the AKS cluster is deleted")
	c.usage("usage-argocd-httproute-aks", "aks", "argocd-httproute",
		"ArgoCD argocd-httproute Object must be removed before the AKS cluster is deleted")
	c.usage("usage-argocd-app-aks", "aks", "argocd-app",
		"ArgoCD argocd-app Object must be removed before the AKS cluster is deleted")
}
