"""每轮新建一个只有 loopback 的网络命名空间，所有容器按随机标签回收。"""
import concurrent.futures
import json
import os
from pathlib import Path
import re
import secrets
import subprocess
import sys
import tarfile
import tempfile
import time

from acceptance import CASES, receipt
from go_exec import mounts
from suites import SUITES, integration, suite
from common import HERE, ROOT, decode, digest, require, write

PYTHON = "python:3.13-slim"
BROWSER = "node:20.20.2-bookworm"
K6 = "grafana/k6:1.5.0"
ES = "qubar-dev/elasticsearch-ik:8.15.3"
PG = "postgres:18.4"
BROKER = "redpandadata/redpanda:v26.1.10"
MIGRATE = "migrate/migrate:v4.20.1"
REDIS = "redis:8.2.7"


def execute(args, *, cwd=ROOT, data=None, timeout=240, env=None, check=True):
    result = subprocess.run(args, input=data, capture_output=True, timeout=timeout, cwd=cwd, env=env)
    if check and result.returncode:
        # 不将原始容器输出或命令参数回显到 Actions。
        raise RuntimeError(f"{Path(args[0]).name} 退出 {result.returncode}")
    return result


def docker(*args, **kwargs):
    return execute(["docker", *args], **kwargs).stdout.decode().strip()


def readonly(path, target):
    return ["-v", f"{path}:{target}:ro"]


def architecture():
    arch = docker("info", "--format", "{{.Architecture}}")
    return {"aarch64": "arm64", "arm64": "arm64", "x86_64": "amd64", "amd64": "amd64"}[arch]


def prepare_binary(repo, target, package=None):
    env = {k: os.environ[k] for k in ("HOME", "PATH", "TMPDIR", "GOPATH", "GOCACHE") if k in os.environ}
    env.update(CGO_ENABLED="0", GOOS="linux", GOARCH=architecture())
    args = ["go", "test", "-tags", "integration", "-c"] if package else ["go", "build", "-tags", "timetzdata"]
    execute([*args, "-trimpath", "-o", target, "./pkg/" + package if package else "./cmd"],
            cwd=repo, timeout=800, env=env)


def prepare_local(repo, work):
    work.mkdir(exist_ok=True)
    prepare_binary(repo, work / "qubar")
    write(work / "Dockerfile", 'FROM scratch\nCOPY qubar /qubar\nUSER 65532\nENTRYPOINT ["/qubar","-c","/etc/qubar/config.yaml","-b",""]')
    image = docker("build", "--network=none", "-q", str(work))
    require(re.fullmatch(r"sha256:[0-9a-f]{64}", image), "本地镜像标识错误")
    env = {k: os.environ[k] for k in ("HOME", "PATH", "TMPDIR") if k in os.environ}
    execute(["npm", "ci", "--no-audit", "--no-fund", "--prefer-offline"], cwd=repo / "web", env=env)
    execute(["npm", "run", "build"], cwd=repo / "web", env=env)
    archive = work / "pages.tar"
    with tarfile.open(archive, "w") as tf:
        tf.add(repo / "web/dist", arcname=".")
    return image, archive


def unpack(archive, dest):
    execute([sys.executable, ROOT / "scripts/verify-pages.py", archive])
    dest.mkdir()
    with tarfile.open(archive, "r:") as tf:
        require(len(tf.getmembers()) < 20000 and sum(m.size for m in tf.getmembers()) < 512 * 1024**2, "静态包过大")
        tf.extractall(dest, filter="data")


class Lab:
    def __init__(self, work):
        self.work = work
        self.name = "qubar-it-" + secrets.token_hex(8)
        self.label = "qubar.acceptance=" + self.name
        self.net = ["--network", "container:" + self.name]
        self.stage = "prepare"

    def container(self, name, image, args=(), flags=(), background=True, **kwargs):
        mode = ["-d", "--name", self.name + "-" + name] if background else ["--rm", "-i"]
        return docker("run", *mode, "--label", self.label, *self.net, "--pids-limit", "512",
                      "--security-opt=no-new-privileges", *flags, image, *args, **kwargs)

    def run(self, image, args, **kwargs):
        return self.container("", image, args, background=False, **kwargs)

    def cleanup(self):
        ids = docker("ps", "-aq", "--filter", "label=" + self.label).split()
        if ids:
            docker("rm", "-fv", *ids, timeout=90)
        return len(docker("ps", "-aq", "--filter", "label=" + self.label).split())

    def sql(self, query):
        return docker("exec", "-i", self.name + "-pg", "psql", "-qAt", "-v", "ON_ERROR_STOP=1",
                      "-U", "postgres", "-d", "qubar", data=query.encode())

    def wait(self, name, *args, timeout=100):
        for _ in range(timeout):
            if docker("inspect", "-f", "{{.State.Running}}", self.name + "-" + name) != "true":
                raise RuntimeError("启动失败 " + name)
            if execute(["docker", "exec", self.name + "-" + name, *args], check=False, timeout=10).returncode == 0:
                return
            time.sleep(1)
        raise RuntimeError("依赖未就绪 " + name)

    def start(self, es):
        self.stage = "启动隔离依赖"
        docker("run", "-d", "--name", self.name, "--label", self.label, "--network=none", "--hostname", "localhost",
               PYTHON, "sleep", "5400")
        self.container("pg", PG, ["postgres", "-c", "wal_level=logical", "-c", "timezone=Asia/Shanghai"],
                       ["-e", "POSTGRES_PASSWORD=ci", "-e", "POSTGRES_DB=qubar",
                        *readonly(ROOT / ".github/ci/pg-init.sql", "/docker-entrypoint-initdb.d/init.sql")])
        self.container("redis", REDIS)
        self.container("mq", BROKER, ["redpanda", "start", "--mode", "dev-container", "--smp", "1",
                       "--memory", "1G", "--kafka-addr", "127.0.0.1:9092", "--advertise-kafka-addr", "127.0.0.1:9092",
                       "--rpc-addr", "127.0.0.1:33145", "--advertise-rpc-addr", "127.0.0.1:33145"])
        if es:
            self.container("es", ES, flags=["-e", "discovery.type=single-node", "-e", "xpack.security.enabled=false",
                           "-e", "ES_JAVA_OPTS=-Xms512m -Xmx512m", "-e", "ingest.geoip.downloader.enabled=false"])
        self.wait("pg", "pg_isready", "-h", "127.0.0.1", "-U", "postgres")
        self.wait("redis", "redis-cli", "ping")
        self.wait("mq", "rpk", "cluster", "health", "--exit-when-healthy", "-X", "brokers=127.0.0.1:9092",
                  timeout=20)
        if es:
            self.wait("es", "curl", "-fs", "http://localhost:9200/_cluster/health?wait_for_status=yellow&timeout=2s")
        config = (ROOT / "configs/config.dev.yaml").read_text()
        for old, new in [("25432", "5432"), ("26379", "6379"), ("29092", "9092"), ("29200", "9200")]:
            config = config.replace(old, new)
        write(self.work / "config.yaml", config)
        (self.work / "config.yaml").chmod(0o644)

    def migrate(self, repo):
        self.stage = "回放迁移"
        args = ["-path", "/migrations", "-database",
                'postgres://qubar_owner:ci@127.0.0.1:5432/qubar?sslmode=disable&x-migrations-table="public"."schema_migrations"&x-migrations-table-quoted=1', "up"]
        self.run(MIGRATE, args, flags=readonly(repo / "migrations", "/migrations"))
        return self.sql("select version,dirty from public.schema_migrations;")

    def app(self, image):
        self.stage = "启动并检查应用"
        self.container("api", image, flags=[*readonly(self.work / "config.yaml", "/etc/qubar/config.yaml"),
                       "--memory", "768m", "--cpus", "1", "--tmpfs", "/logs:rw,mode=1777"])
        return self.probe("health")

    def stop(self):
        docker("rm", "-fv", self.name + "-api")

    def probe(self, *args):
        return decode(self.run(PYTHON, ["python", "/probe.py", *args], flags=readonly(HERE / "probe.py", "/probe.py")))

    def register(self, i):
        self.stage = "合成账号读写 " + str(i)
        docker("exec", self.name + "-redis", "redis-cli", "SET", f"register:verified:probe{i}@example.invalid", "1", "EX", "60")
        return self.probe("register", str(i))

    def go_test(self, case, binary, repo):
        test = CASES[case][3]
        args = ["docker", "run", "--rm", "--label", self.label, *self.net, "--cap-drop=ALL",
                *readonly(binary, "/test"), *mounts(repo), *readonly(self.work / "config.yaml", "/config.yaml"),
                "-e", "QUBAR_TEST_CONFIG=/config.yaml", "-e", "QUBAR_TEST_REQUIRE_STACK=1",
                "-e", "QUBAR_TEST_REQUIRE_ES=1", PYTHON, "/test", "-test.v=test2json", "-test.count=1",
                "-test.timeout=120s", "-test.run=^" + test + "$"]
        proc = execute(args, check=False, timeout=145)
        stream = execute(["go", "tool", "test2json"], data=proc.stdout + proc.stderr)
        events = [json.loads(line) for line in stream.stdout.splitlines()]
        actions = [e["Action"] for e in events if e.get("Test") == test]
        if any(e["Action"] == "skip" for e in events):
            return "SKIPPED", {}
        if "run" not in actions:
            return "NO_MATCH", {}
        passed = proc.returncode == 0 and actions.count("pass") == 1 and not any(e["Action"] == "fail" for e in events)
        return ("OK" if passed else "ASSERTION"), {"test": test, "exit": proc.returncode, "pass": passed,
                 "events_sha256": digest(stream.stdout), "events": len(events)}

    def measure(self, policy, duration, inject=False):
        args = ["run", "--quiet", "--no-usage-report", "/perf.js"]
        with concurrent.futures.ThreadPoolExecutor(max_workers=1) as pool:
            task = pool.submit(self.run, K6, args, flags=[*readonly(HERE / "perf.js", "/perf.js"),
                               "-e", f"RATE={policy['requests_per_second']}", "-e", f"SECONDS={duration}",
                               "-e", f"INJECT={int(inject)}"], timeout=duration + 45)
            time.sleep(duration / 2)
            stats = docker("stats", "--no-stream", "--format", "{{.CPUPerc}} {{.MemUsage}}", self.name + "-api")
            obs = decode(task.result())
        cpu, mem = stats.split()[:2]
        value, unit = re.fullmatch(r"([\d.]+)([A-Za-z]+)", mem).groups()
        obs.update(cpu_percent=float(cpu.rstrip("%")), rss_mib=float(value) * {"MiB": 1, "GiB": 1024, "KiB": 1/1024}[unit])
        return obs

    def experiment(self, old, new, policy, inject):
        info = docker("info", "--format", "{{.OSType}}/{{.Architecture}}/{{.NCPU}}/{{.MemTotal}}")
        env = {"platform": info, "cpus": 1, "memory_mib": 768, "k6": K6, "postgres": PG, "redis": REDIS,
               "broker": BROKER, "vus": 32, "categories": int(self.sql("select count(*) from domains.category")),
               **{k: v for k, v in policy.items() if k != "thresholds"}}
        arms = {k: {"environment": env, "rounds": [], "image": v} for k, v in (("baseline", old), ("candidate", new))}
        for n in range(policy["rounds"]):
            for key in list(arms)[::(-1 if n % 2 else 1)]:
                self.app(arms[key]["image"])
                self.stage = "隔离性能采样"
                self.measure(policy, policy["warmup_seconds"])
                arms[key]["rounds"].append(self.measure(policy, policy["seconds"], inject and key == "candidate"))
                self.stop()
        return arms

    def browser(self, site, users, modules):
        self.stage = "浏览器交互"
        # 仅建空索引和排序字段，供浏览器的旁路列表查询。CDC 必须另外观察源表新增、变更和删除。
        for entity in ("post", "circle", "users"):
            exists = docker("exec", self.name + "-es", "curl", "-sS", "-o", "/dev/null", "-w", "%{http_code}",
                            "http://localhost:9200/pg.domains." + entity)
            if exists == "200":
                continue
            require(exists == "404", "无法核实隔离索引")
            fields = {"id": "keyword", "hot": "long", "create_time": "date", "update_time": "date",
                      "last_reply_time": "date", "member_count": "integer", "post_count": "integer"}
            body = {"mappings": {"properties": {k: {"type": v} for k, v in fields.items()}}}
            docker("exec", "-i", self.name + "-es", "curl", "-fsS", "-X", "PUT", "-H", "Content-Type: application/json",
                   "--data-binary", "@-", "http://localhost:9200/pg.domains." + entity, data=json.dumps(body).encode())
        uid = users[0]["id"]
        require(re.fullmatch(r"[0-9a-f-]{36}", uid), "合成账号无效")
        def circle(n, join):
            cid = self.sql(f"insert into domains.circle(id,name,description,rule,creator_id,join_type) "
                           f"values(uuidv7(),'probe{n}','probe','probe','{uid}',{join}) returning id")
            self.sql(f"insert into domains.circle_member(id,circle_id,user_id,role) values(uuidv7(),'{cid}','{uid}',30)")
            return cid
        public, private = circle(1, 0), circle(2, 2)
        post = self.sql(f"insert into domains.post(id,circle_id,user_id,title,content) "
                        f"values(uuidv7(),'{public}','{uid}','acceptance389','fixture') returning id")
        args = ["docker", "run", "--rm", "-i", "--label", self.label, *self.net, "--shm-size=512m", "--user=node", "--platform=linux/amd64", "-e", "AWS_EXECUTION_ENV=AWS_Lambda_nodejs20.x",
                "--memory=2g", "--pids-limit=512", "--cap-drop=ALL", "--security-opt=no-new-privileges",
                *readonly(site, "/site"), *readonly(self.work / "previous", "/previous"), *readonly(modules, "/node_modules"),
                *readonly(HERE / "browser.cjs", "/browser.cjs"), BROWSER, "node", "/browser.cjs"]
        proc = execute(args, data=json.dumps(dict(post=post, circle=private, users=users)).encode(), check=False)
        if proc.returncode:
            step = proc.stderr.decode().split(" ")[0]
            self.stage = "浏览器 " + (step if step in ("boot", "oauth", "follow", "message", "share", "invite", "compat", "network", "citations", "agent-form") else "启动")
            raise AssertionError(self.stage)
        return decode(proc.stdout)

    def cdc(self):
        """一次性 PG publication 与真实 Connect。与外部栈没有网络路由。"""
        self.stage = "CDC"
        variables = (ROOT / "deploy/ansible/group_vars/all.yml").read_text()
        columns = re.search(r"^  post: ([a-z_,]+)$", variables, re.M)[1]
        templates = ROOT / "deploy/ansible/roles/stack/templates"
        source = (templates / "pg-source.json.j2").read_text()
        source = re.sub(r"{{ pg_debezium_password .*?}}", '"ci"', source)
        source = re.sub(r"{{ cdc_tables .*?}}", '"domains.post"', source)
        sink = (templates / "es-sink.json.j2").read_text().replace("{{ item.key }}", "post").replace("{{ item.value }}", columns)
        self.sql("create publication dbz_pub for table domains.post")
        flags = ["-e", "CONNECT_BOOTSTRAP_SERVERS=127.0.0.1:9092", "-e", "CONNECT_REST_ADVERTISED_HOST_NAME=localhost",
                 "-e", "CONNECT_GROUP_ID=acceptance", "-e", "CONNECT_PLUGIN_PATH=/usr/share/java,/usr/share/confluent-hub-components",
                 "-e", "KAFKA_HEAP_OPTS=-Xms256m -Xmx768m"]
        for name in ("CONFIG", "OFFSET", "STATUS"):
            flags += ["-e", f"CONNECT_{name}_STORAGE_TOPIC=it_{name}", "-e", f"CONNECT_{name}_STORAGE_REPLICATION_FACTOR=1"]
        for name in ("KEY", "VALUE"):
            flags += ["-e", f"CONNECT_{name}_CONVERTER=org.apache.kafka.connect.json.JsonConverter",
                      "-e", f"CONNECT_{name}_CONVERTER_SCHEMAS_ENABLE=false"]
        self.container("connect", "custom/cp-kafka-connect-debezium:7.7.1", flags=flags)
        self.wait("connect", "curl", "-fs", "http://localhost:8083/connectors")
        for template in (source, sink):
            obj = decode(template)
            cfg = obj["config"]
            if "database.hostname" in cfg:
                cfg["database.hostname"] = "127.0.0.1"
            else:
                cfg["connection.url"] = "http://127.0.0.1:9200"
            docker("exec", "-i", self.name + "-connect", "curl", "-fsS", "-X", "PUT", "-H", "Content-Type: application/json",
                   "--data-binary", "@-", f"http://localhost:8083/connectors/{obj['name']}/config", data=json.dumps(cfg).encode())
        post = self.sql("insert into domains.post(id,circle_id,user_id,title) values(uuidv7(),uuidv7(),uuidv7(),'first') returning id")
        result = {"limit_seconds": 90, "authority": "domains.post"}
        for stage, title in (("created", "first"), ("updated", "second"), ("deleted", None)):
            if stage == "updated":
                self.sql(f"update domains.post set title='second',hot=3 where id='{post}'")
            if stage == "deleted":
                self.sql(f"delete from domains.post where id='{post}'")
            start = time.monotonic()
            while time.monotonic() - start < 90:
                item = decode(docker("exec", self.name + "-es", "curl", "-sS", f"http://localhost:9200/pg.domains.post/_doc/{post}"))
                if (title and item.get("_source", {}).get("title") == title) or (not title and item.get("found") is False):
                    if title == "second":
                        require(item["_source"]["hot"] == 3 and not set(item["_source"]) &
                                {"like_count", "view_count", "comment_count", "collect_count"}, "ES 白名单不符")
                    result[stage] = True
                    result[stage + "_ms"] = int(1000 * (time.monotonic() - start))
                    break
                time.sleep(1)
            else:
                for name in ("pg-source", "es-sink-post"):
                    status = decode(docker("exec", self.name + "-connect", "curl", "-fs",
                                           f"http://localhost:8083/connectors/{name}/status"))
                    if not status["tasks"] or any(t["state"] != "RUNNING" for t in status["tasks"]):
                        raise RuntimeError("CDC 不可用")
                raise AssertionError("CDC 未收敛")
        return result


def vitest(repo, work, coverage):
    # 安装与执行分开。容器内只提供前端副本，不挂载宿主仓库和凭据。
    import shutil
    src = work / "web"
    shutil.copytree(repo / "web", src, ignore=shutil.ignore_patterns("node_modules", "coverage", "dist", ".env.local"))
    # Linux runner 需要回收临时依赖、覆盖率和构建目录，三步均以宿主目录所有者写入。
    node = ["--user", f"{os.getuid()}:{os.getgid()}", "-e", "HOME=/tmp", "-e", "npm_config_cache=/tmp/.npm",
            "-v", f"{src}:/app", "-w", "/app", BROWSER]
    docker("run", "--rm", *node,
           "npm", "ci", "--ignore-scripts", "--no-audit", "--no-fund")

    out = execute(["docker", "run", "--rm", "--network=none", "--memory=4g", "--pids-limit=512",
                   *node, "node", "node_modules/vitest/vitest.mjs",
                   "run", *(["--coverage"] if coverage else []), "--reporter=json", "--outputFile=observations.json", "--maxWorkers=2", "--minWorkers=1"],
                  check=False, timeout=600)
    raw = decode((src / "observations.json").read_bytes())
    require(out.returncode == 0 and raw["success"], "前端断言失败")
    if coverage:
        require((src / "coverage/coverage-summary.json").is_file(), "缺前端覆盖率证据")
        docker("run", "--rm", "--network=none", "--memory=4g", "--pids-limit=512",
               *node, "npm", "run", "build", timeout=480)
        require((src / "dist/index.html").is_file(), "未产出前端入口")
    return {"total": raw["numTotalTests"], "passed": raw["numPassedTests"],
            "skipped": raw["numPendingTests"] + raw.get("numTodoTests", 0)}


def exercise(plan, repo, previous, old_image, new_image, old_pages, new_pages, *, inject=False):
    """编排器不接收任意命令。宿主按白名单采集，候选进程无令牌和写报告权限。"""
    require(not inject or plan["run"]["mode"] == "rehearsal", "只允许隔离预演注入延迟")
    selected = plan["selected"]
    outputs = {}

    def record(key, value, reason="OK"):
        if key in selected:
            outputs[key] = receipt(plan, key, reason, value)
            print(key, reason, flush=True)

    with tempfile.TemporaryDirectory() as tmp:
        work = Path(tmp)
        lab = Lab(work)
        try:
            require(digest(new_pages.read_bytes()) == plan["identity"]["pages_sha256"], "候选摘要不匹配")
            require(new_image.split("@")[-1] == plan["identity"]["image_digest"], "候选镜像不匹配")
            require(old_image.split("@")[-1] == plan["identity"]["previous_image"] and
                    digest(old_pages.read_bytes()) == plan["identity"]["previous_pages"], "恢复点摘要不匹配")
            unpack(new_pages, work / "site")
            unpack(old_pages, work / "previous")
            modules = work / "node_modules"
            if "browser" in selected:
                for name in ("package.json", "package-lock.json"):
                    (work / name).write_bytes((HERE / "browser" / name).read_bytes())
                execute(["npm", "ci", "--prefix", tmp, "--ignore-scripts", "--prefer-offline",
                         "--no-fund", "--no-audit"], timeout=480)
            if "workflow" in selected:
                proc = execute([sys.executable, "-B", ROOT / "scripts/test-release-acceptance.py"], check=False)
                result = re.search(rb"Ran (\d+) tests?", proc.stderr)
                record("workflow", {"tests": int(result[1]) if result else 0, "exit": proc.returncode},
                       "ASSERTION" if proc.returncode or b"skipped=" in proc.stderr else "OK")
            for key in SUITES:
                if key in selected:
                    lab.stage = "专项回归 " + key
                    reason, observed = suite(repo, key)
                    record(key, observed, reason)
            binaries = {}
            for case in selected:
                if "integration" in selected or len(CASES[case]) != 4:
                    continue
                package = CASES[case][2]
                if package not in binaries:
                    target = work / package.replace("/", "-")
                    prepare_binary(repo, target, package)
                    binaries[package] = target
            lab.start("browser" in selected or any(CASES[c][1] in ("es", "cdc") for c in selected))
            if "vitest" in selected:
                try:
                    lab.stage = "前端测试与构建"
                    record("vitest", vitest(repo, work, "web_check" in selected))
                    record("web_check", {"coverage": True, "build": True})
                except ValueError:
                    record("vitest", {}, "ASSERTION")
                    record("web_check", {}, "ASSERTION")
            before = lab.migrate(previous)
            lab.sql("insert into domains.category(id,name,slug) values(uuidv7(),'probe','probe')")
            lab.app(old_image)
            lab.register(1)
            after = lab.migrate(repo)
            require(after.endswith("|f") and after == lab.migrate(repo), "迁移版本或 dirty 状态错误")
            lab.register(2)
            lab.stop()
            record("contract", lab.app(new_image))
            users = [lab.register(n) for n in (3, 4)]
            require(lab.sql("select count(*) from domains.users where username in ('probe1','probe2','probe3','probe4')") == "4",
                    "迁移后数据缺失")
            record("migration", {"before": before.split("|")[0], "after": after.split("|")[0], "old_write": True,
                                 "upgrade": True, "new_write": True, "replay": True, "dirty": False})
            if "browser" in selected:
                try:
                    record("browser", lab.browser(work / "site", users, modules))
                except AssertionError:
                    print(lab.stage, flush=True)
                    record("browser", {}, "ASSERTION")
            if "cdc" in selected:
                try:
                    record("cdc", lab.cdc())
                except (RuntimeError, subprocess.TimeoutExpired):
                    record("cdc", {}, "CDC_UNAVAILABLE")
                except (AssertionError, ValueError):
                    record("cdc", {}, "ASSERTION")
            lab.stop()
            if "integration" in selected:
                lab.stage = "全量集成测试"
                reason, observed = integration(repo, lab, architecture(), {k: CASES[k] for k in selected}, record)
                record("integration", observed, reason)
            for case in selected:
                if "integration" not in selected and len(CASES[case]) == 4:
                    lab.stage = case
                    try:
                        reason, observed = lab.go_test(case, binaries[CASES[case][2]], repo)
                        record(case, observed, reason)
                    except subprocess.TimeoutExpired:
                        record(case, {}, "TIMEOUT")
            lab.app(old_image)
            lab.register(5)
            lab.stop()
            # 恢复原包后按既有冒烟器从隔离静态服务器读取深链与资源字节。
            lab.stage = "恢复 Pages"
            lab.container("static", PYTHON, ["python", "/serve.py"], flags=[
                *readonly(work / "previous", "/site"), *readonly(HERE / "serve.py", "/serve.py")])
            lab.run(PYTHON, ["python", "/smoke.py", "http://127.0.0.1:8091", "/pages.tar"],
                    flags=[*readonly(ROOT / "scripts/smoke-pages.py", "/smoke.py"), *readonly(old_pages, "/pages.tar")])
            record("restore", {"old_api": True, "previous_pages": True})
            if "performance" in selected:
                record("performance", lab.experiment(old_image, new_image, plan["performance"], inject))
        except (subprocess.TimeoutExpired, OSError, ValueError, RuntimeError, AssertionError) as exc:
            print("隔离检查中止", lab.stage, type(exc).__name__, flush=True)
        finally:
            remaining = lab.cleanup()
            record("cleanup", {"remaining": remaining}, "CLEANUP" if remaining else "OK")
    for key in selected:
        if key not in outputs and key not in ("accounts", "smoke", "external"):
            record(key, {}, "INFRASTRUCTURE")
    return list(outputs.values())
