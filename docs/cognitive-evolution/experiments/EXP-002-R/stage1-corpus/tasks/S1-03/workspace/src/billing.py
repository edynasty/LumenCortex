import json

def sum_invoice_json(payload: str) -> str:
    data = json.loads(payload)
    total = 0.0
    for item in data['items']:
        total += item['unit_price'] * item['qty']
    return f'{total:.2f}'
