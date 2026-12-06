import json

def extract_account_ids(json_path: str) -> list[str]:
    with open(json_path, 'r', encoding='utf-8') as f:
        rows = json.load(f)
    return [r['account_id'] for r in rows]
