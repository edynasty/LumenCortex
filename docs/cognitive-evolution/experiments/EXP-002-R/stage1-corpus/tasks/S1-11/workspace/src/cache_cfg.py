import configparser

def read_ttl_seconds(ini_text: str) -> float:
    cp = configparser.ConfigParser()
    cp.read_string(ini_text)
    return float(cp['cache']['ttl_sec'])
