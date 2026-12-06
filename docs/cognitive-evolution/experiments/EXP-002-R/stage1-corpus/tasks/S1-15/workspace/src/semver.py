def _key(v: str):
    main, _, pre = v.partition('-')
    nums = tuple(int(x) for x in main.split('.'))
    return (nums, pre)

def sort_versions(versions: list[str]) -> list[str]:
    return sorted(versions, key=_key)
