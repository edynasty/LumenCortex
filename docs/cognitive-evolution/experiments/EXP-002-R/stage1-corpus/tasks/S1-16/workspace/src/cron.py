def expand_minutes(expr: str) -> list[int]:
    out = set()
    for part in expr.split(','):
        part = part.strip()
        step = 1
        if '/' in part:
            part, s = part.split('/', 1)
            step = int(s)
        if part == '*':
            start, end = 0, 59
        elif '-' in part:
            a, b = part.split('-', 1)
            start, end = int(a), int(b)
        else:
            out.add(int(part))
            continue
        for m in range(start, end, step):
            out.add(m)
    return sorted(out)
