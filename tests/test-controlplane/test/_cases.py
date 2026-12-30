"""One case per add-on alone, per branch that the control plane with every add-on on (_full.py)
doesn't take, and per rule about sharing a license.

The XR's name is never its id, and an XR without a namespace is in "default".
"""

from test._case import (
    AUTHORIZATION,
    AZURE,
    DEPLOYED,
    HELM,
    IDENTITY,
    IS_READY,
    IS_SYNCED,
    KUBERNETES,
    NETWORK,
    NOT_READY,
    NOT_SYNCED,
    PROTECTION,
    RESOURCE_NAME,
    STORAGE,
    case,
    control_plane,
    in_the_cluster,
    observed,
    waiting,
)
from test._exact import SET, exact, metadata, resource_refs

# The smallest XR, with every default of the XRD.
PARAMETERS = {'id': 'test-cp', 'location': 'eastus', 'nodes': {'count': 2}}

# What the smallest XR composes.
SMALLEST = [(AZURE, 'Network', 'test-cp'),
            (AZURE, 'AKS', 'test-cp'),
            (HELM, 'Release', 'test-cp-uxp'),
            (HELM, 'Release', 'test-cp-certmanager'),
            (PROTECTION, 'Usage', 'test-cp-usage-release-aks'),
            (PROTECTION, 'Usage', 'test-cp-usage-aks-network')]


def release_ref(name):
    return (HELM, 'Release', f'test-cp-{name}')


def object_refs(*names):
    return [(KUBERNETES, 'Object', f'test-cp-{name}') for name in names]


def usage_refs(*names):
    return [(PROTECTION, 'Usage', f'test-cp-usage-{name}') for name in names]


ENVOY_GATEWAY = [release_ref('envoy-gateway'),
                 *usage_refs('envoy-gateway-aks', 'envoy-proxy-config-aks', 'gateway-class-aks')]
PUBLIC_IP = (NETWORK, 'PublicIP', 'test-cp-k8gb-ip')
K8GB_IP_ROLE = (AUTHORIZATION, 'RoleAssignment', 'test-cp-k8gb-ip-role')
# Without the release, which waits for the role.
K8GB = [*ENVOY_GATEWAY, PUBLIC_IP, *object_refs('k8gb-coredns'),
        *usage_refs('k8gb-aks', 'k8gb-coredns-aks', 'k8gb-ip-release')]
LICENSE = object_refs('uxp-license-secret', 'uxp-license')

FIRST_STATUS = {'created': '',
                'uxp': {'version': '2.2.1-up.1', 'ready': False},
                'resources': {'total': 0, 'synced': 0, 'ready': 0, 'syncedAndReady': 0},
                'nodes': {'vmSize': 'Standard_D2s_v3'},
                'conditions': [waiting(0, 0)]}
NETWORK_XR = {'parameters': {'id': 'test-cp',
                             'region': 'eastus',
                             'addressRange': '10.224.0.0/16',
                             'generalSubnetRange': '10.224.0.0/24',
                             'managementPolicies': ['*'],
                             'providerConfigName': 'default'}}
UXP = {'providerConfigRef': {'kind': 'ProviderConfig', 'name': 'test-cp'},
       'managementPolicies': ['*'],
       'forProvider': {
           'namespace': 'crossplane-system',
           'chart': {'name': 'crossplane',
                     'repository': 'oci://xpkg.upbound.io/upbound',
                     'version': '2.2.1-up.1'},
           'skipCreateNamespace': False,
           'wait': True,
           'waitTimeout': '20m',
           'values': {'upbound': {'manager': {'metering': {'podSecurityContext': {
               'fsGroup': 65532,
               'fsGroupChangePolicy': 'OnRootMismatch'}}}}}}}


def xr(name='test-xr', namespace=None, created=None, status=None, **parameters):
    return control_plane(name, {**PARAMETERS, **parameters}, namespace, created, status=status)


def expected(ref, spec):
    """The resource, at least with this spec."""
    api_version, kind, name = ref
    return {'apiVersion': api_version,
            'kind': kind,
            'metadata': {'name': name},
            'spec': spec}


def whole(key, ref, spec):
    """The resource with every key in it."""
    api_version, kind, name = ref
    return {'apiVersion': api_version,
            'kind': kind,
            'metadata': metadata(name, 'default', {RESOURCE_NAME: key}),
            'spec': exact(spec)}


def composes(refs, status=None):
    """The XR composes exactly these resources. `status` is pinned as given: exact() it, or
    leave keys out."""
    return {'apiVersion': AZURE,
            'kind': 'ControlPlane',
            'metadata': {'name': 'test-xr'},
            'spec': {'crossplane': {'resourceRefs': resource_refs(refs)}},
            **({'status': {'controlplane': status}} if status else {})}


# --- The license ---

def secret(name, namespace='crossplane-system'):
    return {'secretRef': {'name': name, 'namespace': namespace}}


def sharer(name, created, namespace='platform', wants='shared', holds=None, deleted=None):
    """Another ControlPlane: the Secret it asks for, and the one whose license it has installed."""
    return control_plane(name, {'id': f'{name}-id', 'license': secret(f'uxp-license-{wants}')},
                         namespace, created, deleted,
                         {'license': secret(f'uxp-license-{holds}')} if holds else None)


def installed_license(name, namespace, source_namespace):
    """The two Objects of a license that was installed from this Secret."""
    secret_object, license_object = LICENSE
    return [observed('uxp-license-secret', secret_object, namespace, spec={
                'forProvider': {'manifest': {'apiVersion': 'v1',
                                             'kind': 'Secret',
                                             'metadata': {'name': name,
                                                          'namespace': 'crossplane-system'},
                                             'type': 'Opaque'}},
                'references': [{'patchesFrom': {'apiVersion': 'v1',
                                                'kind': 'Secret',
                                                'name': name,
                                                'namespace': source_namespace,
                                                'fieldPath': 'data["license.json"]'},
                                'toFieldPath': 'data["license.json"]'}]}),
            observed('uxp-license', license_object, namespace, conditions=(IS_READY,))]


def expected_license(name, source_namespace):
    """The license comes from this Secret."""
    secret_object, license_object = LICENSE
    return [expected(secret_object, {
                'forProvider': {'manifest': {'metadata': {'name': name,
                                                          'namespace': 'crossplane-system'}}},
                'references': [{'patchesFrom': {'name': name, 'namespace': source_namespace}}]}),
            expected(license_object, {
                'forProvider': {'manifest': {'spec': {'secretRef': {'name': name}}}}})]


def conflict(holder):
    """The XR reports whose Secret it is."""
    return {'type': 'LicenseConflict',
            'status': 'True',
            'reason': 'DuplicateSecret',
            'message': f"License secret is already claimed by ControlPlane '{holder}'. Each "
                       'ControlPlane must use a unique license secret.'}


SHARED = secret('uxp-license-shared')
HOLDER = xr(namespace='platform', created='2026-01-01T00:00:00Z', license=SHARED,
            status={'license': SHARED})

CASES = [
    # The smallest XR: what it composes, whole, with every default.
    case('basic', xr(), [
        composes(SMALLEST, exact(FIRST_STATUS)),
        whole('network', SMALLEST[0], NETWORK_XR),
        whole('aks', SMALLEST[1],
              {'parameters': {'id': 'test-cp',
                              'region': 'eastus',
                              'version': '1.34',
                              'nodes': {'count': 2, 'instanceType': 'Standard_D2s_v3'},
                              'managementPolicies': ['*'],
                              'providerConfigName': 'default'}}),
        whole('uxp-release', SMALLEST[2], UXP),
        whole('certmanager-release', SMALLEST[3],
              {'providerConfigRef': {'kind': 'ProviderConfig', 'name': 'test-cp'},
               'managementPolicies': ['*'],
               'forProvider': {'namespace': 'cert-manager',
                               'chart': {'name': 'cert-manager',
                                         'repository': 'https://charts.jetstack.io',
                                         'version': SET},
                               'skipCreateNamespace': False,
                               'wait': True,
                               'set': [{'name': 'crds.enabled', 'value': 'true'}]}}),
        whole('usage-release-aks', SMALLEST[4],
              {'of': {'apiVersion': AZURE,
                      'kind': 'AKS',
                      'resourceRef': {'name': 'test-cp', 'namespace': 'default'}},
               'by': {'apiVersion': HELM,
                      'kind': 'Release',
                      'resourceRef': {'name': 'test-cp-uxp'}},
               'reason': 'UXP Helm Release must finish uninstalling before the AKS cluster is '
                         'deleted',
               'replayDeletion': True}),
        whole('usage-aks-network', SMALLEST[5],
              {'of': {'apiVersion': AZURE,
                      'kind': 'Network',
                      'resourceRef': {'name': 'test-cp', 'namespace': 'default'}},
               'by': {'apiVersion': AZURE,
                      'kind': 'AKS',
                      'resourceRef': {'name': 'test-cp'}},
               'reason': 'AKS cluster must be fully deleted before the network is removed',
               'replayDeletion': True})]),

    # The node pool runs another VM size than the XR asks for: the AKS keeps what the XR says,
    # the status reports it. "no" is the default of every add-on, and one that still runs when it
    # is switched off is gone from the render, also from UXP's arguments. An empty network or uxp
    # has the defaults too.
    case('node-pool-vm-size-immutable',
         xr(nodes={'count': 2, 'vmSize': 'Standard_D4s_v3'}, network={}, uxp={}, backup={},
            providerVerticalPodAutoscaling={}, knative={}, k8gb={}, argocd={}),
         [composes(SMALLEST, exact({
              **FIRST_STATUS,
              'resources': {'total': 5, 'synced': 0, 'ready': 1, 'syncedAndReady': 0},
              'nodes': {'vmSize': 'Standard_D4s_v3', 'currentVmSize': 'Standard_D2s_v3'},
              'providerVerticalPodAutoscaling': {'enabled': 'no'},
              'knative': {'enabled': 'no'},
              'k8gb': {'enabled': 'no'},
              'conditions': [
                  waiting(0, 5),
                  {'type': 'NodePoolVmSizeImmutable',
                   'status': 'True',
                   'reason': 'ImmutableField',
                   'message': 'AKS default node pool vmSize is immutable. Current: '
                              'Standard_D2s_v3, Desired: Standard_D4s_v3. To change VM size, '
                              'provision a new ControlPlane with backup.installFrom pointing to '
                              "this control plane's backup."}]})),
          expected(SMALLEST[1], {'parameters': {'nodes': {'count': 2,
                                                          'instanceType': 'Standard_D4s_v3'}}}),
          whole('network', SMALLEST[0], NETWORK_XR),
          whole('uxp-release', SMALLEST[2], UXP)],
         [observed('aks', SMALLEST[1], 'default',
                   {'aks': {'nodes': {'vmSize': 'Standard_D2s_v3'}}}, (IS_READY, NOT_SYNCED)),
          *(observed(f'{name}-release', release_ref(name), 'default', DEPLOYED)
            for name in ('certmanager', 'vpa', 'knative-operator')),
          observed('knative-serving-cr', object_refs('knative-serving-cr')[0], 'default',
                   in_the_cluster({'conditions': [IS_READY]}))]),

    # No schedule, no installFrom, and the storage account is where the cluster is. UXP runs and
    # the cluster has its issuer, but Azure hasn't reported the identity or the account yet.
    case('backup-alone',
         xr(backup={'enabled': 'yes', 'location': 'mybackup001/uxp-backups'}),
         [composes([*SMALLEST,
                    (STORAGE, 'Account', 'mybackup001'),
                    (STORAGE, 'Container', 'test-cp-backup-container'),
                    (IDENTITY, 'UserAssignedIdentity', 'test-cp-backup-identity'),
                    (IDENTITY, 'FederatedIdentityCredential', 'test-cp-backup-federation'),
                    *object_refs('backup-config', 'backup-rbac', 'backup-rbac-binding',
                                 'backup-sa', 'controller-restart'),
                    *usage_refs('backup-storage-network', 'backup-container-storage')],
                   {'backup': exact({'enabled': 'yes',
                                     'containerRef': 'mybackup001/uxp-backups'})}),
          expected((STORAGE, 'Account', 'mybackup001'), {'forProvider': {'location': 'eastus'}}),
          expected(object_refs('backup-sa')[0],
                   {'forProvider': {'manifest': {'metadata': {'annotations': exact({})}}}})],
         [observed('aks', SMALLEST[1], 'default',
                   {'aks': {'oidcUrl': 'https://issuer.example.org'}}),
          observed('uxp-release', SMALLEST[2], 'default', DEPLOYED)]),

    # They need no license where the XR names none. The first install, so both names are the
    # function's, and UXP doesn't use them yet.
    case('features-without-license',
         xr(providerVerticalPodAutoscaling={'enabled': 'yes'}, knative={'enabled': 'yes'}),
         [composes([*SMALLEST, release_ref('vpa'), release_ref('knative-operator')])]),

    # One of the two features, and the other isn't in the XR at all.
    case('vpa-alone', xr(providerVerticalPodAutoscaling={'enabled': 'yes'}),
         [composes([*SMALLEST, release_ref('vpa'), *object_refs('upbound-runtime-config')]),
          expected(object_refs('upbound-runtime-config')[0], {'forProvider': {'manifest': {
              'spec': {'capabilities': ['ProviderVPA']}}}}),
          expected(SMALLEST[2], {'forProvider': {'values': {'upbound': {'manager': {
              'args': ['--enable-provider-vpa']}}}}})],
         [observed('vpa-release', release_ref('vpa'), 'default', DEPLOYED)]),

    # Envoy Gateway comes with Argo CD, nothing of k8gb does. Without hostname and url the
    # manifests have empty strings.
    case('argocd-alone', xr(argocd={'enabled': 'yes'}),
         [composes([*SMALLEST, *ENVOY_GATEWAY, release_ref('argocd'),
                    *object_refs('envoy-proxy-config', 'gateway-class', 'argocd-gateway',
                                 'argocd-httproute', 'argocd-issuer', 'argocd-cert',
                                 'argocd-app'),
                    *usage_refs('argocd-aks', 'argocd-issuer-aks', 'argocd-cert-aks',
                                'argocd-gateway-aks', 'argocd-httproute-aks',
                                'argocd-app-aks')]),
          expected(object_refs('argocd-gateway')[0],
                   {'forProvider': {'manifest': {'spec': {'listeners': [{'hostname': ''}]}}}}),
          expected(object_refs('argocd-httproute')[0],
                   {'forProvider': {'manifest': {'spec': {'hostnames': ['']}}}}),
          expected(object_refs('argocd-cert')[0],
                   {'forProvider': {'manifest': {'spec': {'dnsNames': ['']}}}}),
          expected(object_refs('argocd-app')[0],
                   {'forProvider': {'manifest': {'spec': {'source': {'repoURL': ''}}}}})],
         [observed(f'{name}-release', release_ref(name), 'default', DEPLOYED)
          for name in ('certmanager', 'envoy-gateway', 'argocd')]),

    # k8gb's release waits until the cluster's identity has its role on the address: the role is
    # there, but not in effect.
    case('k8gb-role-not-ready',
         xr(k8gb={'enabled': 'yes', 'dnsZone': 'gslb.example.com', 'parentZone': 'example.com'}),
         [composes([*SMALLEST, *K8GB, K8GB_IP_ROLE, *usage_refs('k8gb-ip-role-release')],
                   {'k8gb': exact({'enabled': 'yes',
                                   'nsName': 'gslb-ns-azure-eastus-test-cp-gslb.example.com'})})],
         [observed('aks', SMALLEST[1], 'default', {'aks': {'identityPrincipalId': 'principal'}}),
          observed('k8gb-ip', PUBLIC_IP, 'default',
                   {'atProvider': {'ipAddress': '20.1.2.3',
                                   'id': '/subscriptions/x/resourceGroups/test-cp-rg/providers/'
                                         'Microsoft.Network/publicIPAddresses/test-cp-k8gb-ip'}}),
          observed('k8gb-ip-role', K8GB_IP_ROLE, 'default', conditions=(NOT_READY, IS_SYNCED))]),

    # Peers on the same dnsZone come from all ControlPlanes. A peer's geo tag derives from its id
    # (not its XR name) unless it names one. The XR itself is never its own peer, nor is one with
    # its id or its tag. The tags are sorted, each once. Neither the address nor the load balancer
    # is there yet, so no glue is published.
    case('k8gb-peers',
         xr(k8gb={'enabled': 'yes', 'dnsZone': 'gslb.example.com', 'parentZone': 'example.com'}),
         [composes([*SMALLEST, *K8GB, release_ref('k8gb')],
                   {'k8gb': exact({'enabled': 'yes',
                                   'nsName': 'gslb-ns-azure-eastus-test-cp-gslb.example.com'})}),
          expected(release_ref('k8gb'), {'forProvider': {'values': {'k8gb': {
              'clusterGeoTag': 'azure-eastus-test-cp',
              'extGslbClustersGeoTags': 'asia-one,azure-westeurope-peer-cp'}}}})],
         [observed('k8gb-release', release_ref('k8gb'), 'default', DEPLOYED)],
         [control_plane(name, {'id': ctp_id, 'location': location, 'k8gb': k8gb}, 'default')
          for name, ctp_id, location, k8gb in (
              ('test-xr', 'test-cp', 'eastus', {'enabled': 'yes', 'dnsZone': 'gslb.example.com'}),
              ('peer-xr', 'peer-cp', 'westeurope',
               {'enabled': 'yes', 'dnsZone': 'gslb.example.com'}),
              ('tagged-xr', 'tagged-cp', 'eastasia',
               {'enabled': 'yes', 'dnsZone': 'gslb.example.com', 'clusterGeoTag': 'asia-one'}),
              ('same-tag-as-that-xr', 'same-tag-as-that-cp', 'eastasia',
               {'enabled': 'yes', 'dnsZone': 'gslb.example.com', 'clusterGeoTag': 'asia-one'}),
              ('same-tag-xr', 'same-tag-cp', 'westeurope',
               {'enabled': 'yes', 'dnsZone': 'gslb.example.com',
                'clusterGeoTag': 'azure-eastus-test-cp'}),
              ('same-id-xr', 'test-cp', 'westeurope',
               {'enabled': 'yes', 'dnsZone': 'gslb.example.com'}),
              ('other-zone-xr', 'other-zone-cp', 'westeurope',
               {'enabled': 'yes', 'dnsZone': 'other.example.com'}),
              ('switched-off-xr', 'switched-off-cp', 'westeurope',
               {'enabled': 'no', 'dnsZone': 'gslb.example.com'}))]),

    # The Secret's namespace is "default" unless the XR names one, and a peer with another Secret
    # is no claimant. The licensed features wait until the license is accepted.
    case('license-alone',
         xr(namespace='platform', created='2026-02-01T00:00:00Z',
            license={'secretRef': {'name': 'uxp-license-test-cp'}},
            providerVerticalPodAutoscaling={'enabled': 'yes'}, knative={'enabled': 'yes'}),
         [composes([*SMALLEST, *LICENSE],
                   {'license': secret('uxp-license-test-cp', 'default'),
                    'conditions': [{'type': 'Ready'}]}),
          *expected_license('uxp-license-test-cp', 'default')],
         extra_resources=[sharer('older-xr', '2026-01-01T00:00:00Z', wants='older',
                                 holds='older')]),

    # Licenses may not be re-used across UXP clusters. The holder of a shared Secret
    # (status.controlplane.license) keeps it, even if a peer created in the same second sorts
    # before it by name, and also over a newer holder. The XR's own copy is no conflict.
    case('license-holder-keeps-it',
         HOLDER,
         [composes([*SMALLEST, *LICENSE],
                   {'license': SHARED, 'conditions': [{'type': 'Ready'}]})],
         extra_resources=[HOLDER,
                          sharer('a-xr', '2026-01-01T00:00:00Z'),
                          sharer('newer-xr', '2026-02-01T00:00:00Z', holds='shared')]),

    # Same-named XRs in different namespaces are different ControlPlanes. With equal
    # creationTimestamps (e.g. one GitOps apply) namespace/name decides the owner. If a
    # same-second race let both install it (both hold), the loser keeps its installed license but
    # reports LicenseConflict.
    case('license-tie-across-namespaces',
         xr(namespace='team-b', created='2026-01-01T00:00:00Z', license=SHARED,
            status={'license': SHARED}),
         [composes([*SMALLEST, *LICENSE],
                   {'license': SHARED,
                    'conditions': [{'type': 'Ready'}, conflict('platform/test-xr')]}),
          *expected_license('uxp-license-shared', 'crossplane-system')],
         installed_license('uxp-license-shared', 'team-b', 'crossplane-system'),
         [sharer('test-xr', '2026-01-01T00:00:00Z', holds='shared')]),

    # A holder keeps its claim while it has the license installed, also after its spec moved to
    # another Secret, so an older XR that asks for the held Secret is refused: it gets no license
    # and no licensed feature, and the message names the holder, not the oldest that asks.
    case('license-repointed-holder-outranks-older',
         xr(namespace='platform', created='2026-01-01T00:00:00Z', license=SHARED,
            providerVerticalPodAutoscaling={'enabled': 'yes'}, knative={'enabled': 'yes'}),
         [{**composes(SMALLEST, {'conditions': [{'type': 'Ready'}, conflict('platform/newer-xr')]}),
           '(status.controlplane.license == null)': True}],
         extra_resources=[sharer('newer-xr', '2026-02-01T00:00:00Z', wants='other',
                                 holds='shared'),
                          sharer('oldest-xr', '2025-12-01T00:00:00Z'),
                          sharer('other-xr', '2025-11-01T00:00:00Z', wants='other',
                                 holds='other')]),

    # With several sharers and none that holds the Secret (old-xr holds another), the message names
    # the oldest, not whichever older peer is listed first, nor one without a creationTimestamp.
    case('license-sharers-names-oldest',
         xr(namespace='platform', created='2026-03-01T00:00:00Z', license=SHARED),
         [composes(SMALLEST, {'conditions': [{'type': 'Ready'}, conflict('platform/old-xr')]})],
         extra_resources=[sharer('undated-xr', None),
                          sharer('mid-xr', '2026-02-01T00:00:00Z'),
                          sharer('old-xr', '2026-01-01T00:00:00Z', holds='old')]),

    # A terminating ControlPlane holds no claim, whether or not it has the license, so its
    # replacement installs it without waiting out the older one's teardown. Of the others the
    # oldest gets it.
    case('license-terminating-peer-holds-no-claim',
         xr(namespace='platform', created='2026-02-01T00:00:00Z', license=SHARED),
         [composes([*SMALLEST, *LICENSE],
                   {'license': SHARED, 'conditions': [{'type': 'Ready'}]})],
         extra_resources=[sharer('older-xr', '2026-01-01T00:00:00Z', holds='shared',
                                 deleted='2026-03-01T00:00:00Z'),
                          sharer('oldest-xr', '2025-12-01T00:00:00Z',
                                 deleted='2026-03-01T00:00:00Z'),
                          sharer('newer-xr', '2026-03-01T00:00:00Z')]),

    # On conflict an XR keeps the license it has installed, from the Secret it was installed
    # from, so re-pointing it at a claimed Secret neither removes nor swaps the live License. The
    # Secret's namespace is neither the spec's nor that of the copy in the cluster.
    case('license-conflict-keeps-installed-one',
         xr(namespace='platform', created='2026-02-01T00:00:00Z', license=SHARED),
         [composes([*SMALLEST, *LICENSE],
                   {'license': secret('uxp-license-test-cp', 'default'),
                    'conditions': [{'type': 'Ready'}, conflict('platform/older-xr')]}),
          *expected_license('uxp-license-test-cp', 'default')],
         installed_license('uxp-license-test-cp', 'platform', 'default'),
         [sharer('older-xr', '2026-01-01T00:00:00Z')]),
]
