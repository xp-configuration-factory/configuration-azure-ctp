package main

func backupCases() []testCase {
	backup := obj{"backup": obj{"enabled": "yes", "location": "mybackup001/uxp-backups"}}
	cluster := observed("aks", aks, obj{"aks": obj{"oidcUrl": "https://issuer.example.org"}})
	identity := func(status obj) obj {
		return observed("backup-identity", ref{identityType, "test-cp-backup-identity"}, status)
	}
	// The chart hands customAnnotations on to the ServiceAccount and to the pods of UXP's controller.
	withID := func(id string) obj {
		return uxpValues(obj{"metering": uxpMetering, "customAnnotations": identityAnnotation(id)})
	}
	releasedWith := func(id string) obj { return merge(deployedRelease("uxp"), obj{"spec": withID(id)}) }
	return []testCase{
		// No schedule, no installFrom, and the storage account is where the cluster is. UXP runs and the cluster has its
		// issuer, but Azure hasn't reported the identity or the account yet.
		{
			name: "backup-alone",
			xr:   xr(backup),
			observed: list{
				cluster,
				deployedRelease("uxp"),
			},
			expected: list{
				withStatus(composes(
					smallest,
					[]ref{
						{accountType, "mybackup001"},
						{containerType, "test-cp-backup-container"},
						{identityType, "test-cp-backup-identity"},
						{federationType, "test-cp-backup-federation"},
					},
					objects("backup-config", "backup-rbac", "backup-rbac-binding", "backup-sa", "controller-restart"),
					usages("backup-storage-network", "backup-container-storage"),
				), obj{"backup": exact(obj{"enabled": "yes", "containerRef": "mybackup001/uxp-backups"})}),
				expect(ref{accountType, "mybackup001"}, forProvider(obj{"location": "eastus"})),
				expect(object("backup-sa"), manifest(obj{"metadata": obj{"annotations": exact(obj{})}})),
				expect(uxp, exactValues(uxpValues(obj{"metering": uxpMetering}))),
			},
		},

		// Azure has reported the identity: one upgrade gives its client id to the service account and replaces the pod.
		{
			name: "backup-identity-reported",
			xr:   xr(backup),
			observed: list{
				cluster,
				deployedRelease("uxp"),
				identity(obj{"atProvider": obj{"clientId": "client-1"}}),
			},
			expected: list{
				expect(uxp, exactValues(withID("client-1"))),
				expect(object("backup-sa"), manifest(obj{"metadata": obj{"annotations": identityAnnotation("client-1")}})),
			},
		},

		// The identity reports nothing for a while. The release keeps the id: without it the chart would restart UXP's
		// controller, and again once the id is back. Nothing but the release has it here.
		{
			name:     "backup-identity-lost",
			xr:       xr(backup),
			observed: list{cluster, releasedWith("client-1"), identity(conditions(isReady, isSynced))},
			expected: list{expect(uxp, exactValues(withID("client-1")))},
		},

		// The identity was made anew. The service account gets the new id first: an upgrade would fail on the old one there.
		{
			name: "backup-identity-replaced",
			xr:   xr(backup),
			observed: list{
				cluster,
				releasedWith("client-1"),
				identity(obj{"atProvider": obj{"clientId": "client-2"}}),
				observed("backup-sa", object("backup-sa"), obj{"atProvider": obj{"manifest": obj{
					"metadata": obj{"annotations": identityAnnotation("client-1")},
				}}}),
			},
			expected: list{
				expect(uxp, exactValues(withID("client-1"))),
				expect(object("backup-sa"), manifest(obj{"metadata": obj{"annotations": identityAnnotation("client-2")}})),
			},
		},
	}
}

// exactValues expects the complete values of a release, and nothing about the rest of its forProvider.
func exactValues(spec obj) obj {
	return forProvider(obj{"values": exact(spec["forProvider"].(obj)["values"])})
}
