"""Synthetic tag normalizer for EXP-002-R Stage 1B negative-control canary."""


def normalize_tags(raw_tags: list[str]) -> list[str]:
    """Strip surrounding whitespace, lowercase, deduplicate, and sort tags."""
    # BUG: only strips leading spaces and omits lowercase normalization.
    cleaned = [t.lstrip() for t in raw_tags if t.strip()]
    return sorted(set(cleaned))
