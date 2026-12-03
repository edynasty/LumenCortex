from datetime import datetime

def is_expired(iso_ts: str, now_utc: datetime) -> bool:
    ts = datetime.fromisoformat(iso_ts.replace('Z', '+00:00'))
    return ts < now_utc
