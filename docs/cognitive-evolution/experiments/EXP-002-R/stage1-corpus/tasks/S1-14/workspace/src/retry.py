def backoff_delay(attempt: int, base: float = 0.5, max_delay: float = 10.0) -> float:
    return base * (2 ** attempt)
