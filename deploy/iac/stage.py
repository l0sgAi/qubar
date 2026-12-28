"""把随 main 审核的候选输入应用到临时构建工作树，日常运行从不调用。"""
import shutil
from pathlib import Path

from toolchain import HERE, LOCKS, ROOT, require


def stage(root):
    if not root.is_dir():
        return
    allowed = {(HERE / name).resolve() for name in (*LOCKS, "versions.py")}
    for src in root.rglob("*"):
        require(not src.is_symlink(), "候选输入不能是链接")
        if src.is_file():
            dest = (ROOT / src.relative_to(root)).resolve()
            require(dest in allowed or dest.parent == HERE / "offline", "候选输入路径不允许")
            print("候选输入", dest.relative_to(ROOT))
            shutil.copyfile(src, dest)


if __name__ == "__main__":
    stage(ROOT / ".github/iac-next")
