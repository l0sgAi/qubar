"""发布工具共用的只读接口。所有远端路径均由程序构造。"""
import hashlib
import json
import os
from pathlib import Path
import re
import subprocess
import time

HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[1]
REPO = "l0sgAi/qubar"
URL = "https://github.com/" + REPO
SHA = r"[0-9a-f]{40}"
DIGEST = r"[0-9a-f]{64}"
TAG = r"v[0-9]+\.[0-9]+\.[0-9]+"


def require(ok, message):
    if not ok:
        raise ValueError(message)


def distinct(pairs):
    obj = dict(pairs)
    require(len(obj) == len(pairs), "JSON 重复键")
    return obj


def decode(data):
    require(len(data) <= 8_000_000, "输入过大")
    return json.loads(data, object_pairs_hook=distinct, parse_constant=lambda _: require(False, "非法数值"))


def read(path):
    return decode(Path(path).read_bytes())


def canonical(value):
    return json.dumps(value, ensure_ascii=False, sort_keys=True, separators=(",", ":"), allow_nan=False)


def digest(value):
    return hashlib.sha256(value if isinstance(value, bytes) else value.encode()).hexdigest()


def fingerprint(value):
    return digest(canonical(value))


def write(path, value):
    path = Path(path)
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text((value if isinstance(value, str) else canonical(value)).rstrip() + "\n")


def git(*args, repo=ROOT):
    return subprocess.check_output(["git", *args], cwd=repo, text=True, timeout=60).rstrip("\n")


def resolve(ref, repo=ROOT):
    return git("rev-parse", "--verify", "--end-of-options", ref + "^{commit}", repo=repo)


def ancestor(base, head, repo=ROOT):
    return subprocess.run(["git", "merge-base", "--is-ancestor", base, head], cwd=repo).returncode == 0


def github(*args, data=None):
    readonly = data is None and ((args[0] == "api" and "--method" not in args) or args[:2] == ("release", "download"))
    for delay in ((0, 1, 3) if readonly else (0,)):
        if delay:
            time.sleep(delay)
        try:
            result = subprocess.run(["gh", *args], input=data, capture_output=True, timeout=90,
                                    env={**os.environ, "GH_HOST": "github.com", "GH_REPO": REPO})
        except subprocess.TimeoutExpired:
            if not readonly:
                raise
            continue
        if result.returncode == 0:
            return result.stdout
        if re.search(rb"HTTP (?:400|401|403|404|422)", result.stderr):
            break
    raise ValueError("GitHub 请求失败，请检查权限、限流与远端状态")


def api(path, pages=False, body=None, method="POST"):
    args = ["api", f"repos/{REPO}/{path}".rstrip("/")]
    if pages:
        args.extend(["--paginate", "--slurp"])
    if body is not None:
        args.extend(["--method", method, "--input", "-"])
    result = decode(github(*args, data=canonical(body).encode() if body is not None else None))
    return [v for page in result for v in page] if pages else result


def block(text):
    chunks = re.findall(r"^```json\s*\n(.*?)^```\s*$", text, re.S | re.M)
    require(len(chunks) == 1, "须有且仅有一段 JSON 元数据")
    return decode(chunks[0])


SECRET = re.compile(r"(?i)(?:bearer\s+\S+|(?:password|secret|token|api_key|cookie|authorization|satoken)"
                    r"['\"]?\s*[:=]\s*['\"]?[^\s,]+|(?:gh[pousr]_|github_pat_|sk-|pplx-)[\w-]{10,}|"
                    r"[\w.+-]+@[\w.-]+\.[a-z]{2,}|https?://\S+|[\w-]{32,}\.[\w-]{10,}\.[\w-]{10,}|"
                    r"-----BEGIN [A-Z ]*PRIVATE KEY-----|[0-9a-f]{8}-(?:[0-9a-f]{4}-){3}[0-9a-f]{12})")


def safe(text, limit=400):
    """只用于受审片段和固定标题。任意 GitHub 正文只保留定位符与摘要。"""
    require(isinstance(text, str) and len(text) <= limit and not SECRET.search(text), "字段未脱敏或超长")
    require(not re.search(r"[\x00-\x1f<>@|\[\]`]|::|!\(|\u202e", text), "字段含控制字符或主动内容")
    return text


def run_meta():
    require(os.environ["GITHUB_REPOSITORY"] == REPO and os.environ["GITHUB_REF"] == "refs/heads/main"
            and os.environ["GITHUB_EVENT_NAME"] in ("push", "workflow_dispatch"), "仅允许同仓 main 发布")
    return {"sha": os.environ["GITHUB_SHA"], "run_id": int(os.environ["GITHUB_RUN_ID"]),
            "attempt": int(os.environ["GITHUB_RUN_ATTEMPT"]), "mode": "release"}


def run_link(meta):
    return f"{URL}/actions/runs/{meta['run_id']}/attempts/{meta['attempt']}"
