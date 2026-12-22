"""Process-local launch capability; diagnostics and scheduler must opt in explicitly.

Not a boundary against the Docker-owning host operator. It prevents supported
future entry points accidentally creating/running a sandbox outside the route.
"""
from contextlib import contextmanager
from contextvars import ContextVar

_scope = ContextVar("tb2_launch_scope", default=None)


@contextmanager
def launch_scope(kind, metadata):
    if kind not in {"scheduler", "environment-acceptance"}:
        raise ValueError("unsupported TB2 launch scope")
    token = _scope.set({"kind": kind, "metadata": metadata})
    try:
        yield
    finally:
        _scope.reset(token)


def require_scope():
    scope = _scope.get()
    if scope is None:
        raise RuntimeError("TB2 sandbox requires admitted scheduler or explicit environment acceptance scope")
    return scope
