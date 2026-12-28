"""go test -exec 适配器。仅挂载测试二进制、临时配置和两个入库的公开模板。"""
import os
from pathlib import Path
import re
import sys


def mounts(repo):
    return [token for name in ("config.dev.yaml", "config.example.yaml")
            for token in ("-v", f"{repo}/configs/{name}:/configs/{name}:ro")]


if __name__ == "__main__":
    lab = os.environ["QUBAR_LAB"]
    if not re.fullmatch("qubar-it-[a-f0-9]{16}", lab):
        raise ValueError("仅允许本轮隔离网络")
    binary = Path(sys.argv[1]).resolve(strict=True)
    os.execvp("docker", ["docker", "run", "--rm", "--label", "qubar.acceptance=" + lab,
                         "--network", "container:" + lab, "--cap-drop=ALL", "--pids-limit", "512",
                         "--security-opt=no-new-privileges", "-v", f"{binary}:/test:ro",
                         "-v", os.environ["QUBAR_LAB_CONFIG"] + ":/config.yaml:ro",
                         *mounts(os.environ["QUBAR_LAB_REPO"]),
                         "-e", "QUBAR_TEST_CONFIG=/config.yaml", "-e", "QUBAR_TEST_REQUIRE_STACK=1",
                         "-e", "QUBAR_TEST_REQUIRE_ES=1", "python:3.13-slim", "/test", *sys.argv[2:]])
