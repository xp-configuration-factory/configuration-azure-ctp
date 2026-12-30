package main

func backupCases() []testCase {
	return []testCase{
		// No schedule, no installFrom, and the storage account is where the cluster is. UXP runs and the cluster has its
		// issuer, but Azure hasn't reported the identity or the account yet.
		{
			name: "backup-alone",
			xr:   xr(obj{"backup": obj{"enabled": "yes", "location": "mybackup001/uxp-backups"}}),
			observed: list{
				observed("aks", aks, obj{"aks": obj{"oidcUrl": "https://issuer.example.org"}}),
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
			},
		},
	}
}
