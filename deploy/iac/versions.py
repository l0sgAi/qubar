"""预检实际加载的包、传递依赖及 Collection，拒绝错版镜像。"""
import json
import platform
from importlib.metadata import version
from pathlib import Path

import yaml


def require(ok, name):
    if not ok:
        raise SystemExit(f"版本或内容不匹配：{name}")


require(platform.python_version() == "3.13.18" and platform.machine() == "x86_64", "Python / amd64")
require(version("pip") == "26.2.2", "pip")
lock = Path("deploy/iac/requirements.lock")
require(lock.read_bytes() == Path("/opt/requirements.lock").read_bytes(), "wheel 锁")
for line in lock.read_text().splitlines():
    name, expected = line.split()[0].split("==")
    require(version(name) == expected, name)
req = Path("deploy/ansible/requirements.yml")
require(req.read_bytes() == Path("/opt/requirements.yml").read_bytes(), "Collection 锁")
info = json.loads(Path("/opt/collections/ansible_collections/ansible/posix/MANIFEST.json").read_text())["collection_info"]
require(not info["dependencies"] and yaml.safe_load(req.read_text()) == {
    "collections": [{"name": "ansible.posix", "version": info["version"]}]
}, "ansible.posix")
print(f'Python {platform.python_version()}, Core {version("ansible-core")}, '
      f'Lint {version("ansible-lint")}, posix {info["version"]}')
