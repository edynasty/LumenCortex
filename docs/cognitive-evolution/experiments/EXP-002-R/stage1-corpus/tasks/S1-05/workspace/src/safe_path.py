import os

def is_within_root(root: str, candidate: str) -> bool:
    base = os.path.abspath(root)
    target = os.path.abspath(os.path.join(base, candidate))
    return target.startswith(base)
