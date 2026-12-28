"""恢复同次发布已预检的镜像。摘要由 changes 的作业输出独立传递。"""
import os
from pathlib import Path

from toolchain import ARCHIVE, check, restore

if __name__ == "__main__":
    image = restore(Path(os.environ["RUNNER_TEMP"]) / "iac" / ARCHIVE,
                    os.environ["IAC_SHA"], os.environ["IAC_IDENTITY"])
    check(image)
    with open(os.environ["GITHUB_ENV"], "a") as stream:
        print("IAC_IMAGE=" + image, file=stream)
