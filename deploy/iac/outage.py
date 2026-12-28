"""模拟 #388。基础镜像就绪后，在无网络、无缓存的新容器中执行真实安装和检查。"""
import os
import subprocess
import tempfile
import threading
import urllib.error
import urllib.request
from http.server import BaseHTTPRequestHandler, HTTPServer
from pathlib import Path


class Galaxy(BaseHTTPRequestHandler):
    calls = 0

    def do_GET(self):
        Galaxy.calls += 1
        self.send_error(503)


def simulate():
    server = HTTPServer(("127.0.0.1", 0), Galaxy)
    threading.Thread(target=server.serve_forever, daemon=True).start()
    os.environ.update(ANSIBLE_GALAXY_SERVER=f"http://127.0.0.1:{server.server_port}/",
                      PIP_INDEX_URL="http://127.0.0.1:1/simple", PIP_DISABLE_PIP_VERSION_CHECK="1",
                      ANSIBLE_COLLECTIONS_PATH="/opt/collections")
    try:
        urllib.request.urlopen(os.environ["ANSIBLE_GALAXY_SERVER"])
    except urllib.error.HTTPError as exc:
        if exc.code != 503:
            raise
    else:
        raise RuntimeError("未能模拟 Galaxy 503")
    try:
        urllib.request.urlopen(os.environ["PIP_INDEX_URL"])
    except urllib.error.URLError as exc:
        if not isinstance(exc.reason, ConnectionRefusedError):
            raise
    else:
        raise RuntimeError("未能模拟 PyPI 断连")
    subprocess.run(["bash", "/opt/install.sh"], check=True)
    subprocess.run(["bash", "/src/deploy/iac/check.sh", "ansible"], check=True)
    subprocess.run(["bash", "/src/deploy/iac/probe.sh"], check=True)
    if Galaxy.calls != 1:
        raise RuntimeError("离线流程访问了 Galaxy")


def run():
    from build import HERE, PLATFORM, build, inputs
    runtime = build("runtime")
    with tempfile.TemporaryDirectory() as temp:
        ctx = Path(temp)
        inputs(ctx)
        subprocess.run(["docker", "run", "--rm", "--platform", PLATFORM,
                        "--network=none", "--pull=never", "-v", f"{ctx}/offline:/offline:ro",
                        "-v", f"{ctx}/requirements.lock:/opt/requirements.lock:ro",
                        "-v", f"{ctx}/requirements.yml:/opt/requirements.yml:ro",
                        "-v", f"{ctx}/install.sh:/opt/install.sh:ro",
                        "-v", f"{HERE}:/src/deploy/iac:ro",
                        "-v", f"{HERE.parent}/ansible:/src/deploy/ansible:ro",
                        runtime, "python", "/src/deploy/iac/outage.py", "container"], check=True)


if __name__ == "__main__":
    import sys
    simulate() if sys.argv[1:] == ["container"] else run()
