import hashlib, hmac

def sign_request(secret: str, method: str, path: str, params: dict[str, str]) -> str:
    query = '&'.join(f'{k}={v}' for k, v in params.items())
    msg = f'{method.upper()}\n{path}\n{query}'.encode('utf-8')
    return hmac.new(secret.encode('utf-8'), msg, hashlib.sha256).hexdigest()
