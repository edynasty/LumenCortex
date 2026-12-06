def parse_kv(text: str) -> dict[str, object]:
    out = {}
    for line in text.splitlines():
        line = line.strip()
        if not line or line.startswith('#'):
            continue
        k, v = [p.strip() for p in line.split('=', 1)]
        if v.lower() in ('true', 'yes', 'on'):
            out[k] = True
        elif v.lower() in ('false', 'no', 'off'):
            out[k] = False
        else:
            out[k] = v
    return out
