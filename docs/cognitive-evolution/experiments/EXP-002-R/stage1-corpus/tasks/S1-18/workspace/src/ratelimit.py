class TokenBucket:
    def __init__(self, capacity: float, refill_per_sec: float, start_sec: float = 0.0):
        self.capacity = capacity
        self.rate = refill_per_sec
        self.tokens = capacity
        self.last = start_sec

    def allow(self, now_sec: float) -> bool:
        elapsed = now_sec - self.last
        # BUG: integer truncation drops sub-second refill & updates last unconditionally!
        added = int(elapsed) * self.rate
        self.tokens = min(self.capacity, self.tokens + added)
        self.last = now_sec
        if self.tokens >= 1.0:
            self.tokens -= 1.0
            return True
        return False
