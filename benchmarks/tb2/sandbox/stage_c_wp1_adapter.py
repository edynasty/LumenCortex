"""Stage C marker publication for the minimal WP1/WP2 cohort; no live runner execution here."""
from pipeline import COGNITIVE_V1_MINIMAL_COHORT
from verifier_observability import require_verifier_network
from verifier_policy import PolicyBlocked


async def publish_stage_c_marker(environment, publication):
    """Publish through the formal upload, which runs the single Verifier transition before writing to /tests."""
    scope = getattr(environment, '_launch_scope', None) or {}
    metadata = scope.get('metadata') or {}
    if (scope.get('kind') != 'environment-acceptance' or metadata.get('cohort_id') != COGNITIVE_V1_MINIMAL_COHORT
            or not getattr(environment, '_pipeline', None)):
        raise PolicyBlocked('Stage C marker publication requires the formal minimal-cohort environment acceptance')
    await environment.upload_dir(publication, '/tests')
    result = environment._current_verifier_network
    require_verifier_network(result)
    return result
