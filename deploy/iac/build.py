"""构造最小白名单上下文。除基础镜像和显式制备的工具外，构建不访问网络。"""
import argparse
import shutil
import subprocess
import tarfile
import tempfile
import zipfile
from pathlib import Path

from prepare import BASE, HERE, OFFLINE, fetch, sha

ROOT = HERE.parents[1]
PLATFORM = "linux/amd64"


def verified(lock, directory):
    for line in (HERE / lock).read_text().splitlines():
        digest, url = line.split()
        path = directory / url.split("/")[-1]
        if path.is_symlink() or not path.is_file() or sha(path) != digest:
            raise ValueError(f"制品缺失或 SHA-256 不符：{path.name}")
        yield path


def inputs(context, offline=OFFLINE):
    wheels = context / "offline"
    wheels.mkdir()
    for name in ("Dockerfile", "install.sh", "requirements.lock", "terraform.rc"):
        shutil.copyfile(HERE / name, context / name)
    shutil.copyfile(HERE.parent / "ansible/requirements.yml", context / "requirements.yml")
    for path in verified("wheels.sha256", offline):
        shutil.copyfile(path, wheels / path.name)
    posix, = verified("posix.sha256", offline)
    shutil.copyfile(posix, wheels / "posix.tar.gz")


def include_tools(context, assets):
    tools = context / "tools"
    tools.mkdir()
    for path in verified("assets.sha256", assets):
        if path.name.startswith("terraform-provider-"):
            for root in ("bootstrap", "prod"):
                lock = HERE.parent / "terraform" / root / ".terraform.lock.hcl"
                if f'"zh:{sha(path)}"' not in lock.read_text():
                    raise ValueError(f"{root} lock 与 Provider 不匹配")
            mirror = context / "mirror/registry.terraform.io/cloudflare/cloudflare"
            mirror.mkdir(parents=True)
            shutil.copyfile(path, mirror / path.name)
        elif path.name.startswith("terraform_"):
            with zipfile.ZipFile(path) as archive:
                (tools / "terraform").write_bytes(archive.read("terraform"))
        elif path.name.startswith("shellcheck-"):
            with tarfile.open(path) as archive:
                binary, = [f for f in archive if f.isfile() and f.name.endswith("/shellcheck")]
                (tools / "shellcheck").write_bytes(archive.extractfile(binary).read())
        else:
            shutil.copyfile(path, tools / path.name.split("-linux")[0])
    for path in tools.iterdir():
        path.chmod(0o755)


def build(target="toolchain", assets=None, cold=False, version="bootstrap-1"):
    with tempfile.TemporaryDirectory() as tmp:
        context = Path(tmp)
        inputs(context)
        if target == "toolchain":
            if assets is None:
                assets = context / "downloads"
                fetch(HERE / "assets.sha256", assets)
            include_tools(context, assets)
            if assets == context / "downloads":
                shutil.rmtree(assets)
        revision = subprocess.check_output(["git", "rev-parse", "HEAD"], cwd=ROOT, text=True).strip()
        tag = "qubar-iac-local:" + context.name.lower()
        subprocess.run(["docker", "build", "--network=none", "--platform", PLATFORM,
                        "--provenance=false", "--target", target, "--tag", tag,
                        "--build-arg", "REVISION=" + revision, "--build-arg", "VERSION=" + version,
                        *(["--no-cache"] if cold else []),
                        context], check=True)
        # 不同版本的 buildx 可能输出配置 ID 或 manifest digest。
        return subprocess.check_output(["docker", "image", "inspect", "-f", "{{.Id}}",
                                        tag], text=True).strip()


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=f"从 {BASE} 构建已锁定的工具")
    parser.add_argument("--target", choices=["runtime", "ansible", "toolchain"], default="toolchain")
    parser.add_argument("--assets", type=Path)
    parser.add_argument("--cold", action="store_true")
    args = parser.parse_args()
    print(build(args.target, args.assets, args.cold))
