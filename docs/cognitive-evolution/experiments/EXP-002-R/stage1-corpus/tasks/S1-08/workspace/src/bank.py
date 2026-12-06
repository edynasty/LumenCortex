import threading, time

class Account:
    def __init__(self, acct_id: str, balance: int):
        self.acct_id = acct_id
        self.balance = balance
        self.lock = threading.Lock()

def transfer(src: Account, dst: Account, amount: int) -> None:
    if src is dst:
        return
    with src.lock:
        time.sleep(0.005)
        with dst.lock:
            src.balance -= amount
            dst.balance += amount
