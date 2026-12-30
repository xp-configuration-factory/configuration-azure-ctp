"""What every case is made of: the XR, what is observed, what is expected."""

from copy import deepcopy

AZURE = 'azure.platform.upbound.io/v1alpha1'
HELM = 'helm.m.crossplane.io/v1beta1'
KUBERNETES = 'kubernetes.m.crossplane.io/v1alpha1'
PROTECTION = 'protection.crossplane.io/v1beta1'
AUTHORIZATION = 'authorization.azure.m.upbound.io/v1beta1'
IDENTITY = 'managedidentity.azure.m.upbound.io/v1beta1'
NETWORK = 'network.azure.m.upbound.io/v1beta1'
STORAGE = 'storage.azure.m.upbound.io/v1beta1'

RESOURCE_NAME = 'crossplane.io/composition-resource-name'
EXTERNAL_NAME = 'crossplane.io/external-name'

DEPLOYED = {'atProvider': {'state': 'deployed'}}
IS_READY = {'type': 'Ready', 'status': 'True'}
NOT_READY = {'type': 'Ready', 'status': 'False'}
IS_SYNCED = {'type': 'Synced', 'status': 'True'}
NOT_SYNCED = {'type': 'Synced', 'status': 'False'}


def in_the_cluster(status):
    """The status of an Object whose object in the cluster has this one."""
    return {'atProvider': {'manifest': {'status': status}}}


def control_plane(name, parameters, namespace=None, created=None, deleted=None, status=None):
    """A ControlPlane: the XR of a case, or a peer among its extraResources."""
    metadata = {'name': name, 'namespace': namespace, 'creationTimestamp': created,
                'deletionTimestamp': deleted}
    return {'apiVersion': AZURE,
            'kind': 'ControlPlane',
            'metadata': {key: val for key, val in metadata.items() if val},
            'spec': {'parameters': deepcopy(parameters)},
            **({'status': {'controlplane': deepcopy(status)}} if status else {})}


def observed(key, ref, namespace, status=None, conditions=(), spec=None):
    """A composed resource as Crossplane reads it back. Without a name and the XR's namespace it
    would be ignored."""
    api_version, kind, name = ref
    status = deepcopy(status or {})
    if conditions:
        status['conditions'] = [dict(condition) for condition in conditions]
    return {'apiVersion': api_version,
            'kind': kind,
            'metadata': {'name': name,
                         'namespace': namespace,
                         'annotations': {RESOURCE_NAME: key}},
            **({'spec': spec} if spec else {}),
            'status': status}


def waiting(ready, total):
    """The ControlPlane's own Ready condition until everything observed is synced and ready."""
    return {'type': 'Ready',
            'status': 'False',
            'reason': 'Creating',
            'message': f'Waiting for resources: {ready}/{total} ready'}


def case(name, xr, assert_resources, observed_resources=(), extra_resources=()):
    """extra_resources answers the function's request for all ControlPlanes, as Crossplane would.
    A copy of the XR in the same namespace among them takes the place of the XR in the render, and
    what is observed is dropped."""
    spec = {'compositionPath': 'apis/ctp/composition.yaml',
            'xrdPath': 'apis/ctp/definition.yaml',
            'validate': True,
            'timeoutSeconds': 60,
            'xr': xr,
            'assertResources': list(assert_resources)}
    if observed_resources:
        spec['observedResources'] = list(observed_resources)
    if extra_resources:
        spec['extraResources'] = list(extra_resources)
    return {'name': name, 'spec': spec}
