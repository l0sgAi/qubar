"""仅在回环地址运行的 Registry 和备份演练。使用真实 Docker push / pull / save / load。"""
import argparse
import functools
import json
import re
import shutil
import socket
import time
import threading
import urllib.request
from http.server import SimpleHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from unittest.mock import patch

import toolchain as tc
from build import build
from prepare import sha
from release import candidate

REGISTRY = "registry:2@sha256:a3d8aaa63ed8681a604f1dea0aa03f100d5895b6a58ace528858a7b332415373"


def drill(out, assets):
    version = "v0.3.0"
    out.mkdir(exist_ok=False)
    first = out / version
    candidate(first, version, assets)
    test = json.loads((first / "test.json").read_text())
    image = tc.restore(first / tc.ARCHIVE, test["archive_sha256"], test["identity"])
    with socket.socket() as sock:
        sock.bind(("127.0.0.1", 0))
        port = sock.getsockname()[1]
    registry = tc.docker("run", "-d", "--rm", "--pull=never", "-p", f"127.0.0.1:{port}:5000", REGISTRY)
    try:
        address = tc.docker("port", registry, "5000/tcp")
        tc.require(re.fullmatch(r"127\.0\.0\.1:[0-9]+", address), "只允许本地 Registry")
        for attempt in range(20):
            try:
                with urllib.request.urlopen(f"http://{address}/v2/", timeout=2):
                    break
            except OSError:
                if attempt == 19:
                    raise
                time.sleep(0.5)
        repo = address + "/qubar-iac"

        def push(ref, label):
            tag = repo + ":" + label
            tc.docker("tag", ref, tag)
            digest, = re.findall(r"digest: (sha256:" + tc.HEX + ")", tc.docker("push", tag))
            return digest

        # scan_sha256 仅为本地协议夹具，不代表存在真实扫描结论。
        data = dict(mode="release", version=version, identity=test["identity"], locks=test["locks"],
                    revision=test["revision"], archive_sha256=test["archive_sha256"],
                    test_sha256=sha(first / "test.json"), scan_sha256="0" * 64,
                    digest=push(image, version), r2="https://backup.invalid")
        (first / "manifest.json").write_text(json.dumps(data))
        with patch.object(tc, "REPO", repo):
            tc.preflight(data, out / "primary")
            newer = build(assets=assets, version="v0.4.0")
            newdir = out / "v0.4.0"
            newdir.mkdir()
            upgraded = dict(data, version="v0.4.0", identity=tc.inspect(newer)[1],
                            digest=push(newer, "v0.4.0"), archive_sha256=tc.save(newer, newdir / tc.ARCHIVE))
            tc.preflight(upgraded, out / "upgrade")
            try:
                tc.acquire(dict(upgraded, version="v0.5.0"))
            except ValueError as exc:
                tc.require("version" in str(exc), "预期版本不兼容")
            else:
                raise RuntimeError("不兼容升级被放行")
            tc.require(tc.acquire(upgraded)[0] == newer, "升级失败污染现有版本")
    finally:
        tc.docker("rm", "-f", registry)

    handler = functools.partial(SimpleHTTPRequestHandler, directory=str(out))
    with ThreadingHTTPServer(("127.0.0.1", 0), handler) as server:
        threading.Thread(target=server.serve_forever, daemon=True).start()

        def local_backup(url, path):
            url = url.replace("https://backup.invalid", f"http://127.0.0.1:{server.server_port}")
            with urllib.request.urlopen(url) as response, path.open("wb") as stream:
                shutil.copyfileobj(response, stream)

        with patch.object(tc, "REPO", repo), patch.object(tc, "download", local_backup):
            tc.preflight(dict(data, rollback_from=upgraded["version"]), out / "rollback")
            report = json.loads((out / "rollback/preflight.json").read_text())
            tc.require(report["source"] == "r2" and report["identity"] == data["identity"], "回退身份不匹配")
            for broken in (dict(data, archive_sha256="0" * 64), dict(data, version="v9.9.9")):
                try:
                    tc.acquire(broken)
                except (ValueError, urllib.error.HTTPError):
                    continue
                raise RuntimeError("损坏或缺失的备份被放行")
        server.shutdown()
    print("本地双源、升级、错版、回退、损坏和缺失演练通过")


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("--assets", required=True, type=Path)
    parser.add_argument("--out", required=True, type=Path)
    args = parser.parse_args()
    drill(args.out, args.assets)
