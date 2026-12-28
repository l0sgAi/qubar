"""工具链独立制备和发布。默认无副作用，发布只允许受保护的 main 手动流程。"""
import argparse
import json
import os
import re
import subprocess
from pathlib import Path

from build import build
from prepare import BASE, HERE, sha
from toolchain import (ARCHIVE, HEX, REPO, VERSION, check, docker, inspect, locks, manifest,
                       pull, require, restore, save, verify_labels)


def write(path, data):
    path.write_text(json.dumps(data, indent=2, ensure_ascii=False) + "\n")


def candidate(out, version, assets=None):
    out.mkdir(parents=True, exist_ok=False)
    image = build(assets=assets, cold=True, version=version)
    check(image)
    check(image, "probe.sh")
    _, identity = inspect(image)
    revision = docker("inspect", "-f", '{{index .Config.Labels "org.opencontainers.image.revision"}}', image)
    checksum = save(image, out / ARCHIVE)
    restore(out / ARCHIVE, checksum, identity)
    write(out / "test.json", {
        "version": version, "revision": revision, "locks": locks(), "base": BASE,
        "images": [line.split()[1] for line in (HERE / "Dockerfile").read_text().splitlines()
                   if line.startswith("FROM ") and "@sha256:" in line],
        "identity": identity, "archive_sha256": checksum, "run": os.getenv("GITHUB_RUN_ID"),
        "attempt": os.getenv("GITHUB_RUN_ATTEMPT"), "result": "PASS",
        "checks": ["offline", "posix", "invalid_playbook", "archive_restore"],
        "dependencies": {key: (HERE / key).read_text().splitlines()
                         for key in ("requirements.lock", "posix.sha256", "assets.sha256")},
    })


def upload(path, version):
    endpoint = os.environ["IAC_R2_ENDPOINT"]
    require(re.fullmatch(r"https://[a-f0-9]{32}\.r2\.cloudflarestorage\.com", endpoint), "R2 地址错误")
    subprocess.run(["aws", "s3api", "put-object", "--endpoint-url", endpoint,
                    "--bucket", "qubar-iac", "--key", version + "/" + path.name,
                    "--body", path, "--if-none-match", "*", "--region", "auto"], check=True)


def publish(out, version):
    require(os.environ.get("GITHUB_REPOSITORY") == "l0sgAi/qubar" and
            os.environ.get("GITHUB_EVENT_NAME") == "workflow_dispatch" and
            os.environ.get("GITHUB_REF") == "refs/heads/main", "只能从 main 手动发布")
    test = out / "test.json"
    scan = out / "scan.json"
    data = json.loads(test.read_text())
    require(data["revision"] == os.environ["GITHUB_SHA"] and data["version"] == version and
            data["result"] == "PASS" and data["run"] == os.environ["GITHUB_RUN_ID"], "候选来源不匹配")
    results = json.loads(scan.read_text())["Results"]
    require(results and not any(v["Severity"] == "CRITICAL" and v.get("FixedVersion")
                                for r in results for v in r.get("Vulnerabilities") or []),
            "缺少扫描结果或有可修复的严重漏洞")
    release = {key: data[key] for key in ("version", "revision", "identity", "archive_sha256", "locks")}
    release.update(mode="release", r2=os.environ["IAC_R2_PUBLIC"], test_sha256=sha(test),
                   scan_sha256=sha(scan), run=data["run"], attempt=data["attempt"])
    require(re.fullmatch(r"https://[a-z0-9.-]+", release["r2"]), "无效公开域名")
    image = restore(out / ARCHIVE, data["archive_sha256"], data["identity"])
    require(data["locks"] == locks(), "候选依赖与发布输入不同")
    verify_labels(image, data)
    ref = REPO + ":" + version
    status = subprocess.run(["docker", "manifest", "inspect", ref], capture_output=True, text=True)
    require(status.returncode and re.search("manifest unknown|no such manifest|name unknown",
                                           status.stderr, re.I), "版本已存在或无法确认版本空闲")
    # 条件创建先占用全新版本。任一阶段失败均使用新版本重试，不改活跃引用。
    for path in (test, scan, out / ARCHIVE):
        upload(path, version)
    docker("tag", image, ref)
    result = docker("push", ref)
    digest, = re.findall(r"digest: (sha256:" + HEX + ")", result)
    release["digest"] = digest
    pinned = REPO + "@" + digest
    require(pull(pinned) and inspect(pinned)[1] == data["identity"], "推送后镜像身份不符")
    write(out / "manifest.json", manifest(release))
    upload(out / "manifest.json", version)


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("mode", choices=["candidate", "publish"])
    parser.add_argument("--version", required=True)
    parser.add_argument("--out", required=True, type=Path)
    parser.add_argument("--assets", type=Path)
    args = parser.parse_args()
    require(re.fullmatch(VERSION, args.version), "使用新的 vX.Y.Z 版本号")
    if args.mode == "candidate":
        candidate(args.out, args.version, args.assets)
    else:
        publish(args.out, args.version)
