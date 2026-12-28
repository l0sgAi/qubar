"""仅显式升级时解析 PyPI。日常构建只用已审核的输入。"""
import argparse
import hashlib
import json
import re
import shutil
import subprocess
import tempfile
from pathlib import Path
from urllib.parse import urlparse

HERE = Path(__file__).resolve().parent
OFFLINE = HERE / "offline"
BASE = (HERE / "Dockerfile").read_text().split("FROM ", 1)[1].split()[0]


def sha(path):
    with path.open("rb") as stream:
        h = hashlib.sha256()
        for chunk in iter(lambda: stream.read(1024 * 1024), b""):
            h.update(chunk)
        return h.hexdigest()


def fetch(lock, directory):
    directory.mkdir(exist_ok=True, parents=True)
    for line in lock.read_text().splitlines():
        digest, url = line.split()
        name = urlparse(url).path.split("/")[-1]
        target = directory / name
        if not target.exists():
            with tempfile.NamedTemporaryFile(dir=directory) as temp:
                subprocess.run(["curl", "--proto", "=https", "--retry", "3", "-fsSL",
                                "--max-time", "360", "-o", temp.name, url], check=True)
                if sha(Path(temp.name)) != digest:
                    raise ValueError(f"{name} 下载摘要不符")
                shutil.copyfile(temp.name, target)
        if sha(target) != digest:
            raise ValueError(f"{name} 本地摘要不符，请隔离后重新制备")


def resolve(report):
    # 仅为候选生成锁，须人工核对来源、版本变更与摘要后再提交。
    files, packages = [], []
    for item in json.loads(report.read_text())["install"]:
        meta, info = item["metadata"], item["download_info"]
        url = info["url"]
        digest = info["archive_info"]["hashes"]["sha256"]
        if (not url.startswith("https://files.pythonhosted.org/packages/") or
                not url.endswith(".whl") or not re.fullmatch("[0-9a-f]{64}", digest)):
            raise ValueError("只允许官方 PyPI wheel 和 SHA-256")
        files.append(f"{digest}  {url}")
        packages.append(f'{meta["name"]}=={meta["version"]} --hash=sha256:{digest}')
    (HERE / "wheels.sha256").write_text("\n".join(sorted(files)) + "\n")
    (HERE / "requirements.lock").write_text("\n".join(sorted(packages, key=str.lower)) + "\n")


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("mode", choices=["resolve", "offline", "assets"])
    parser.add_argument("--dir", type=Path)
    args = parser.parse_args()
    if args.mode == "resolve":
        with tempfile.TemporaryDirectory() as work:
            subprocess.run(["docker", "run", "--rm", "--platform", "linux/amd64",
                            "-v", f"{work}:/out", BASE, "pip", "install", "--dry-run",
                            "--ignore-installed", "--only-binary=:all:", "--report", "/out/report.json",
                            *(HERE / "requirements.in").read_text().split()], check=True)
            resolve(Path(work) / "report.json")
    elif args.mode == "offline":
        fetch(HERE / "wheels.sha256", args.dir or OFFLINE)
        fetch(HERE / "posix.sha256", args.dir or OFFLINE)
    else:
        if not args.dir:
            parser.error("指定 --dir 存放二进制输入，不能提交到 Git")
        fetch(HERE / "assets.sha256", args.dir)
