def collect_all(fetch_page) -> list:
    out = []
    page = 1
    while True:
        resp = fetch_page(page=page)
        out.extend(resp['items'])
        if not resp.get('has_more'):
            break
        page += 1
    return out
