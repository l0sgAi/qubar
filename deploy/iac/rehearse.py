"""在断网容器里执行真实工作流的前置步骤，用拒绝型命令替身记录意外写入。"""
import os
import subprocess
import tempfile
from pathlib import Path

import yaml

release = yaml.safe_load(Path(".github/workflows/release.yml").read_text())["jobs"]
action = yaml.safe_load(Path(".github/actions/prod-access/action.yml").read_text())["runs"]["steps"]
apply = next(s for s in release["infra"]["steps"] if s.get("name") == "Ansible apply")
steps = [s["run"] for s in action if "run" in s] + [apply["run"]]
with tempfile.TemporaryDirectory() as temp:
    work = Path(temp)
    for name in ("ssh", "terraform", "docker", "sudo", "ansible-playbook"):
        stub = work / name
        stub.write_text('#!/bin/sh\necho "$0" >> "$RUNNER_TEMP/writes"\nexit 42\n')
        stub.chmod(0o755)
    (work / "iac").mkdir()
    (work / "iac/qubar-iac.tar").write_bytes(b"corrupt")
    env = dict(os.environ, PATH=temp + ":" + os.environ["PATH"], RUNNER_TEMP=temp,
               GITHUB_ENV=str(work / "env"), IAC_SHA="0" * 64, IAC_IDENTITY="1" * 64, APPLY="true")
    # 与 Actions 默认 success() 一致，任何一步失败均不继续。无密钥、无 Docker socket。
    for index, command in enumerate(steps):
        result = subprocess.run(["bash", "-eo", "pipefail", "-c", command], env=env,
                                text=True, capture_output=True, timeout=10)
        if result.returncode:
            if index != 0 or "镜像归档 SHA-256 不符" not in result.stderr:
                raise RuntimeError("没有在预期位置阻断发布")
            break
    else:
        raise RuntimeError("损坏的工具链通过了生产预检")
    if (work / "writes").exists() or (work / "env").exists():
        raise RuntimeError("预检失败后仍有生产操作")
print("交接校验失败，Terraform、SSH、Ansible 和部署调用均为 0")
