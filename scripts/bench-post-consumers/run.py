"""依次运行独立测试进程；保留每轮原始输出，在任何单轮或跨轮门槛失败时退出。"""
import argparse
import os
from pathlib import Path
import re
from statistics import median
import subprocess
import sys

parser = argparse.ArgumentParser(description=__doc__)
parser.add_argument("binary", type=Path)
parser.add_argument("suite", choices=["candidate", "baseline", "calibrate", "long"])
parser.add_argument("directory", type=Path, help="本次结果的新目录")
parser.add_argument("--baseline-log", type=Path, help="长测 A 的原始日志，用于校验 B 的写入行数")
args = parser.parse_args()
if args.baseline_log and args.suite != "long":
    parser.error("--baseline-log 只用于 3,000 帖长测")
args.directory.mkdir(parents=True, exist_ok=False)

healthy = []
scenes = ["healthy-hot", "blocked-hot", "blocked-tail"] * 3
if args.suite == "candidate":
    scenes += ["tail48"] * 3 + ["full", "rollback", "offset", "stop"]
elif args.suite == "calibrate":
    scenes = ["calibrate"] * 3
elif args.suite == "long":
    scenes = ["long"]

for index, scene in enumerate(scenes):
    env = dict(os.environ, SCENE335=scene, QUBAR_TEST_REQUIRE_STACK="1")
    env.pop("QUBAR_REDPANDA_POST_BATCH_MAX_POSTS", None)
    if args.suite == "candidate":
        env["QUBAR_REDPANDA_POST_BATCH_MAX_POSTS"] = "512"
    elif args.suite == "calibrate":
        env["QUBAR_REDPANDA_POST_BATCH_MAX_POSTS"] = str((2048, 4096, 8192)[index])
    logfile = args.directory / f"{index + 1:02d}-{scene}.log"
    timeout = "100m" if scene == "long" else "3m"
    with logfile.open("x") as output:
        proc = subprocess.run(
            [str(args.binary.resolve()), "-test.v", "-test.run", "^TestBench335$", "-test.timeout", timeout],
            env=env, stdout=output, stderr=subprocess.STDOUT,
        )
    if proc.returncode:
        sys.exit(f"测试退出码 {proc.returncode}，原始输出保存在 {logfile}")
    result = logfile.read_text()
    if "SKIP" in result or "--- PASS: TestBench335" not in result:
        sys.exit(f"测试未通过：{logfile}")
    summary = next(line for line in result.splitlines() if "done mode=" in line)
    print(summary, flush=True)
    if scene == "healthy-hot":
        match = re.search(r"successful batches=(\d+)/(\d+) aggregate rows=(\d+)/(\d+)", summary)
        healthy.append([int(v) for v in match.groups()])

if args.suite == "candidate":
    values = [median(col) for col in zip(*healthy)]
    print("H 中位数（统计/热度批数、行数）", values)
    if any(v > limit for v, limit in zip(values, [14, 15, 1690, 1831])):
        sys.exit("H 中位数超过冻结门槛")

if args.baseline_log:
    def long_rows(log):
        match = re.search(r"done mode=long [^\n]+ aggregate rows=(\d+)/(\d+)", log)
        if not match or "--- PASS: TestBench335" not in log:
            sys.exit("缺少已通过的长测结果")
        return [int(value) for value in match.groups()]

    before = long_rows(args.baseline_log.read_text())
    after = long_rows(result)
    print("长测聚合行数（统计/热度）", before, "→", after)
    if any(10 * b > 11 * a for a, b in zip(before, after)):
        sys.exit("长测聚合行数增幅超过 10%")
