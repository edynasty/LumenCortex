import hashlib, json

def canonical_digest(obj) -> str:
    raw = json.dumps(obj).encode('utf-8')
    return 'md5:' + hashlib.md5(raw).hexdigest()
