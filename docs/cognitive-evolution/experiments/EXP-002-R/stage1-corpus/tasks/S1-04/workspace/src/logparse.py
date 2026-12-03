import re

PATTERN = re.compile(r'^ERROR:\s+(ERR_\d{4})')

def extract_error_codes(text: str) -> list[str]:
    return PATTERN.findall(text)
