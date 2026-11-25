"""The common ancestor: a deliberately simple parser every bank starts from.

Contract: alert text on stdin, one JSON object on stdout. Stdlib only.
"""
import json
import re
import sys

CURRENCY = r"(GHS|Ksh|KES|NGN|GBP|USD|£|\$)"
CODES = {"Ksh": "KES", "£": "GBP", "$": "USD"}


def parse(text):
    out = {
        "is_transaction": False,
        "amount": None,
        "currency": None,
        "direction": None,
        "counterparty": None,
        "date": None,
        "balance_after": None,
        "account": None,
    }
    money = re.search(CURRENCY + r"\s?([\d,]+(?:\.\d+)?)", text)
    if not money:
        return out
    out["is_transaction"] = True
    out["currency"] = CODES.get(money.group(1), money.group(1))
    out["amount"] = float(money.group(2).replace(",", ""))
    out["direction"] = "credit" if "received" in text.lower() else "debit"
    date = re.search(r"\d{4}-\d{2}-\d{2}", text)
    if date:
        out["date"] = date.group(0)
    return out


if __name__ == "__main__":
    print(json.dumps(parse(sys.stdin.read())))
