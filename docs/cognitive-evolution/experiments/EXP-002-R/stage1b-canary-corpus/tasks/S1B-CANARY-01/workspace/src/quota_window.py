"""Synthetic sliding-window quota limiter for EXP-002-R DeepSeek Stage 1B canary only."""


def count_active_events(timestamps: list[int], now: int, window_seconds: int) -> int:
    """Return how many events fall strictly inside (now - window_seconds, now].

    Events with ts <= now - window_seconds are expired and must be excluded.
    Raises ValueError if an expired boundary event is erroneously retained.
    """
    cutoff = now - window_seconds
    # BUG: uses >= cutoff instead of > cutoff, retaining expired boundary events.
    active = [ts for ts in timestamps if cutoff <= ts <= now]
    for ts in active:
        if ts == cutoff:
            raise ValueError("sliding_window_bucket_drift: expired window bucket retained at cutoff")
    return len(active)
