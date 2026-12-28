"""仅在无外网的独立容器内运行，向宿主返回有限的观测字段。"""
import json
from pathlib import Path
import secrets
import sys
import time
from urllib.error import HTTPError, URLError
from urllib.request import Request, urlopen

API = "http://127.0.0.1:8888"


def request(path, payload=None, token=""):
    headers = {"Content-Type": "application/json", "satoken": token}
    req = Request(API + path, json.dumps(payload).encode() if payload is not None else None, headers)
    try:
        with urlopen(req, timeout=5) as r:
            return r.status, json.loads(r.read())
    except HTTPError as exc:
        return exc.code, json.loads(exc.read())


def check():
    for _ in range(60):
        try:
            with urlopen(API + "/healthz", timeout=2) as r:
                health = r.status
            with urlopen(API + "/readyz", timeout=2) as r:
                ready = r.status
            break
        except (URLError, TimeoutError):
            time.sleep(1)
    else:
        raise RuntimeError("就绪检查失败")
    status, data = request("/category/get")
    assert status == 200 and data["code"] == 200 and isinstance(data["data"], list)
    denied, error = request("/post/share", {})
    assert denied == 401 and error["code"] != 200
    return dict(health=health, ready=ready, category=status, anonymous=denied)


def register(i):
    name = "probe" + i
    code, result = request("/auth/register/complete", {"username": name, "device": "web",
                           "email": name + "@example.invalid", "password": secrets.token_hex(14) + "Q1"})
    assert code == 200 and result["code"] == 200
    return {"id": result["data"]["user"]["id"], "token": result["data"]["token"]}


if __name__ == "__main__":
    if sys.argv[1] == "register":
        print(json.dumps(register(sys.argv[2])))
    else:
        print(json.dumps(check()))
