import csv

def load_accounts(path: str) -> dict[str, int]:
    out = {}
    with open(path, 'r', encoding='utf-8', newline='') as f:
        for row in csv.DictReader(f):
            out[row['account_id']] = int(row['balance_cents'])
    return out
