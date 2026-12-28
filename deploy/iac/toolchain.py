"""CI、生产和故障演练共用的获取、验真和断网预检入口。仅使用 Python 标准库和 Docker CLI。"""
import argparse
import hashlib
import json
import os
import re
import shutil
import subprocess
import tempfile
from pathlib import Path

from build import HERE, PLATFORM, ROOT, build
from prepare import sha

REPO = "ghcr.io/l0sgai/qubar-iac"
ARCHIVE = "qubar-iac.tar"
VERSION = r"v[0-9]+\.[0-9]+\.[0-9]+"
HEX = r"[0-9a-f]{64}"
LOCKS = ("Dockerfile", "install.sh", "requirements.in", "requirements.lock", "wheels.sha256",
         "posix.sha256", "assets.sha256", "terraform.rc", "../ansible/requirements.yml",
         "../terraform/bootstrap/.terraform.lock.hcl", "../terraform/prod/.terraform.lock.hcl")


def locks():
    return {name: sha(HERE / name) for name in LOCKS}


def require(condition, message):
    if not condition:
        raise ValueError(message)


def docker(*args):
    return subprocess.check_output(["docker", *args], text=True).strip()


def inspect(ref):
    info, = json.loads(docker("image", "inspect", ref))
    require(info["Os"] + "/" + info["Architecture"] == PLATFORM, "镜像平台不匹配")
    # Docker 经典存储和 containerd 的 .Id 语义不同。绑定有序层摘要和镜像配置。
    config = {key: info["Config"].get(key) or None for key in
              ("Env", "Labels", "Entrypoint", "Cmd", "User", "WorkingDir", "Volumes", "Healthcheck")}
    identity = json.dumps([info["RootFS"]["Layers"], config], sort_keys=True).encode()
    return info["Id"], hashlib.sha256(identity).hexdigest()


def manifest(data):
    if data == {"mode": "bootstrap", "version": "bootstrap-1"}:
        return data
    require(data["mode"] == "release" and re.fullmatch(VERSION, data["version"]), "工具链版本无效")
    require(re.fullmatch(r"[0-9a-f]{40}", data["revision"]), "无效源码提交")
    require(re.fullmatch("sha256:" + HEX, data["digest"]), "缺少镜像 digest")
    for key in ("identity", "archive_sha256", "scan_sha256", "test_sha256"):
        require(re.fullmatch(HEX, data[key]), f"{key} 格式错误")
    require(data["locks"] == locks(), "工具链输入已变更，请同步审核清单")
    if "rollback_from" in data:
        require(re.fullmatch(VERSION, data["rollback_from"]), "回退来源无效")
    require(re.fullmatch(r"https://[a-z0-9.-]+", data["r2"]), "R2 只读域名无效")
    return data


def pull(ref):
    result = subprocess.run(["docker", "pull", "--platform", PLATFORM, ref],
                            stdout=subprocess.DEVNULL, stderr=subprocess.PIPE, text=True)
    if result.returncode == 0:
        return True
    # 完整性错误或未知错误不得转入恢复路径。
    require(not re.search("checksum|digest mismatch|verification failed|integrity|certificate",
                          result.stderr, re.I), "GHCR 完整性或证书校验失败")
    require(re.search(r"timeout|timed out|no such host|connection refused|connection reset|"
                      r"network is unreachable|manifest unknown|not found|too many requests|"
                      r"\b(429|50[0-4])\b|service unavailable|bad gateway|dial tcp|unexpected EOF",
                      result.stderr, re.I), "GHCR 拉取失败，拒绝未识别错误或校验异常")
    return False


def save(image, path):
    # 归档标签按内容区分版本。加载后再次核验身份。
    tag = "qubar-iac-archive:" + inspect(image)[1]
    docker("tag", image, tag)
    docker("save", "-o", path, tag)
    return sha(path)


def restore(path, checksum, identity):
    require(sha(path) == checksum, "镜像归档 SHA-256 不符，未加载")
    tag = "qubar-iac-archive:" + identity
    result = docker("load", "-i", path)
    require(f"Loaded image: {tag}" in result.splitlines(), "归档未加载预期镜像")
    image, actual = inspect(tag)
    require(actual == identity, "恢复的镜像身份不符")
    return image


def download(url, path):
    subprocess.run(["curl", "--proto", "=https", "-fsS", "--retry", "2", "--max-time", "600",
                    "-o", path, url], check=True)


def fetch_backup(data, path):
    base = f'{data["r2"]}/{data["version"]}'
    receipt = path.with_name("manifest.json")
    download(base + "/manifest.json", receipt)
    expected = {k: v for k, v in data.items() if k != "rollback_from"}
    require(json.loads(receipt.read_text()) == expected, "R2 清单与受审引用不符")
    download(base + "/" + ARCHIVE, path)


def verify_labels(image, data):
    labels = json.loads(docker("image", "inspect", "-f", "{{json .Config.Labels}}", image))
    for key in ("version", "revision"):
        require(labels["org.opencontainers.image." + key] == data[key], f"镜像 {key} 不匹配")


def acquire(data, assets=None):
    manifest(data)
    if data["mode"] == "bootstrap":
        return build(assets=assets), "bootstrap"
    ref = REPO + "@" + data["digest"]
    if pull(ref):
        image, identity = inspect(ref)
        require(identity == data["identity"], "GHCR 镜像身份不符")
        verify_labels(image, data)
        return image, "ghcr"
    with tempfile.TemporaryDirectory() as temp:
        path = Path(temp) / ARCHIVE
        fetch_backup(data, path)
        image = restore(path, data["archive_sha256"], data["identity"])
        verify_labels(image, data)
        return image, "r2"


def check(image, script="check.sh", *args):
    # 仅带静态输入，不传递宿主环境、Git 凭据、socket 或本地 state。
    with tempfile.TemporaryDirectory() as tmp:
        src = Path(tmp)
        for name in ("ansible", "terraform", "compose", "scripts", "iac"):
            shutil.copytree(ROOT / "deploy" / name, src / "deploy" / name, symlinks=True,
                            ignore=shutil.ignore_patterns(".terraform", "*.tfstate*", "*.tfplan",
                                                         "secrets*.yml", ".env*", "offline", "__pycache__"))
        for name in (".github/workflows/release.yml", ".github/actions/prod-access/action.yml"):
            (src / name).parent.mkdir(parents=True, exist_ok=True)
            shutil.copyfile(ROOT / name, src / name)
        (src / "scripts").mkdir()
        for path in (ROOT / "scripts").glob("*.sh"):
            shutil.copyfile(path, src / "scripts" / path.name, follow_symlinks=False)
        subprocess.run(["docker", "run", "--rm", "--pull=never", "--platform", PLATFORM,
                        "--network=none", "-v", f"{tmp}:/src:ro", image,
                        "bash", "/src/deploy/iac/" + script, *args], check=True)


def preflight(data, out, handoff=False, assets=None, probe=False):
    out.mkdir(parents=True, exist_ok=True)
    report = {"issue": 392, "candidate": os.getenv("GITHUB_SHA"),
              "run": os.getenv("GITHUB_RUN_ID"), "attempt": os.getenv("GITHUB_RUN_ATTEMPT"),
              "version": data.get("version"), "digest": data.get("digest"),
              "revision": data.get("revision"), "rollback_from": data.get("rollback_from"),
              "result": "FAIL", "step": "acquire"}
    try:
        image, report["source"] = acquire(data, assets)
        report.update(step="offline", image=image, identity=inspect(image)[1], locks=locks())
        check(image)
        if probe:
            check(image, "probe.sh")
        if handoff:
            report["step"] = "handoff"
            report["sha256"] = save(image, out / ARCHIVE)
            if os.getenv("GITHUB_OUTPUT"):
                with open(os.environ["GITHUB_OUTPUT"], "a") as stream:
                    print("iac_sha=" + report["sha256"], "iac_identity=" + report["identity"],
                          sep="\n", file=stream)
        report.update(step="complete", result="PASS")
    finally:
        (out / "preflight.json").write_text(json.dumps(report, indent=2) + "\n")
        print(json.dumps(report, ensure_ascii=False))


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("--out", type=Path, required=True)
    parser.add_argument("--handoff", action="store_true")
    parser.add_argument("--probe", action="store_true")
    parser.add_argument("--assets", type=Path)
    args = parser.parse_args()
    preflight(json.loads((HERE / "active.json").read_text()), args.out, args.handoff, args.assets, args.probe)
