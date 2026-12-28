"""离线复核 #327、#331 与 #335 的历史记录。当前候选的测试和性能由独立用例执行。"""
from hashlib import sha256
from pathlib import Path
import re
from statistics import median
import unittest


def read(name):
    return Path(name).read_text(encoding="utf-8")


class WriteBenchmark(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.report = read("docs/loadtest-report-20261129.md")

    def test_batch_and_load_profile(self):
        # #63 的原始脚本（2e6d3d3）。不运行脚本，也不读取任何压测账号或本地结果。
        for name, expected in {
            "scenarios.js": "c34785175fed5f274c0f794afa15408667250ca2e686b5fed62db919f1271cd1",
            "lib/common.js": "faee56a74a88932cd1ab69896f38a5f85ac6de55346ac9ae43f169e5f9233389",
            "seed-content.js": "71c7a1092b6edc3896448abd445578781836d6c656b5562e4fbe5dd97c926dc6",
            "seed-users.sh": "4d4aca82d0f39075bb57e90fd1b1c3f11595b21101f86c717ed478a74cac1b84",
        }.items():
            self.assertEqual(sha256(Path("loadtest", name).read_bytes()).hexdigest(), expected, name)
        guide = read("loadtest/README.md")
        for text in ("moderation.loadtest_batch", "run_id, circle_id, user_ids", "[starts_at, expires_at)",
                     "到期后各实例自动恢复", "提前撤销时清空为 `null` 并重启", "MAX_VUS=1500"):
            self.assertIn(text, guide)
        baseline = read("docs/loadtest-report-20261022.md")
        self.assertIn("8 档 × 1 分钟，目标 300 → 2400", baseline)
        self.assertIn("200 账号 / 3000 帖 / 1.5 万评论", baseline)
        for text in ("4 vCPU", "30 GiB", "PostgreSQL 18", "Redis 8.2", "Elasticsearch 8.15", "Redpanda",
                     "Kafka Connect", "qubar:8888", "12:10:22–12:19:45", "每档升压 10 秒、保持 60 秒",
                     "200 个专用账号", "3,000 篇种子帖、9,000 条根评论、6,000 条回复",
                     "点赞帖子 40%、点赞评论 15%、收藏 20%、发根评论 10%、回复 10%、发帖 5%",
                     "审核队列偏移在预检前后均为 6", "39,962 篇本批帖子首发审核记录为 0"):
            self.assertIn(text, self.report)

    def test_windows_and_storage(self):
        rows = [line.strip("|").split("|") for line in self.report.replace(",", "").splitlines()
                if re.match(r"^\| \d+ \|", line)]
        self.assertEqual([int(r[0]) for r in rows], list(range(300, 2401, 300)))
        passed = []
        for target, rps, latency, split, p99, cpu, dropped in rows:
            old, new = map(int, rps.split("→"))
            write, read_ms = map(float, split.split("/"))
            self.assertTrue(0 < old < new and 0 < int(latency.split("→")[1]) <= int(p99))
            self.assertTrue(0 < int(cpu.split("%")[0]) <= 100 and int(dropped) >= 0)
            if write < 500 and read_ms < 300:
                passed.append(new)
        self.assertEqual(max(passed), 2236)
        self.assertIn(f"{max(passed):,} RPS 是本轮同时满足", self.report)
        self.assertEqual(sum(int(r[-1]) for r in rows), 11417)
        self.assertIn("11,417 次（1.53%）", self.report)
        self.assertIn("626,304 → 805,588", self.report)
        self.assertIn(f"增加 {805588 / 626304 - 1:.2%}", self.report)
        # 各列分别取 PG 更新数、ES 积压条数、复制槽积压 MiB，避免和收尾快照混用。
        for label, expected in (("帖子主表插入 / 更新", (763738, 9000)),
                                ("ES 帖子 sink 积压峰值", (100701, 7418)),
                                ("复制槽 WAL 积压峰值", (540.1, 539.2))):
            line, = (s for s in self.report.splitlines() if s.startswith("| " + label + " |"))
            before, after = [float(v.split("/")[-1].split()[0].replace(",", "")) for v in line.split("|")[2:4]]
            self.assertEqual((before, after), expected)
            self.assertIn(f"{1 - after / before:.2%}", line)

    def test_report_references(self):
        for name, prefix in (("README.md", ""), ("loadtest/README.md", "../")):
            self.assertIn(f"({prefix}docs/loadtest-report-20261129.md)", read(name))
        links = re.findall(r"\]\(([^)]+)\)", self.report)
        for target in ("issues/312", "issues/330", "pull/319", "pull/321", "pull/181", "pull/210"):
            self.assertIn("https://github.com/l0sgAi/qubar/" + target, links)
        for path in ("loadtest-report-20261022.md", "count-cdc-decoupling-design.md", "../loadtest/README.md"):
            self.assertIn(path, links)
        for path in links:
            if "://" not in path:
                self.assertTrue(Path("docs", path).is_file(), path)
        for text in ("无法将 28.63%", "批次已撤销", "退出码 137", "无法用于验证逐帖重投后的计数一致性"):
            self.assertIn(text, self.report)


def fields(line):
    return dict(re.findall(r'(\w+)=("[^"]+"|\S+)', line))


def consumers(log, prefix):
    return [[fields(line) for line in log.splitlines() if f'{prefix} consumer="post {kind}"' in line]
            for kind in ("statistics", "hot")]


class ConsumerEvidence(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        raw = read("docs/benchmarks/post-consumers-335.txt")
        blocks = re.findall(r"^\[([^\]]+\.log)\]\n(.*?)(?=^\[|\Z)", raw, re.M | re.S)
        cls.logs = dict(blocks)
        if len(blocks) != len(cls.logs) or len(blocks) != 31:
            raise ValueError("缺失或重复的 #335 记录")

    def checked(self, name, offset, checked=None):
        log = self.logs[name + ".log"]
        self.assertNotRegex(log, r"SKIP|FAIL")
        self.assertIn("--- PASS: TestBench335", log)
        self.assertIn(f"committed={offset}/{offset} checked={checked or offset} mismatches=0 ", log)
        elapsed, = re.findall(r" drain=(\S+) committed=", log)
        minutes, seconds, unit = re.fullmatch(r"(?:(\d+)m)?([\d.]+)(ms|s)", elapsed).groups()
        duration = int(minutes or 0) * 60 + float(seconds) / (1000 if unit == "ms" else 1)
        self.assertLessEqual(duration, 2 * 13 * 60 if name.startswith("long-") else 45)
        return log

    def test_hot_and_tail(self):
        totals = []
        for i in (1, 4, 7):
            hot = self.checked(f"final-B/{i:02}-healthy-hot", 12289)
            totals.append(tuple(map(int, re.search(r"batches=(\d+)/(\d+) aggregate rows=(\d+)/(\d+)", hot).groups())))
            blocked = self.checked(f"final-B/{i+1:02}-blocked-hot", 12289)
            for peak, in consumers(blocked, "max"):
                self.assertLessEqual(int(peak["active"]), 128)
            # 同量的未限流对照应已将长尾消息拉入内存。
            baseline = self.checked(f"final-A/{i+2:02}-blocked-tail", 12289)
            for peak, in consumers(baseline, "max"):
                self.assertEqual(int(peak["total"]), 12289)
        for series, limit in zip(zip(*totals), (14, 15, 1690, 1831)):
            self.assertLessEqual(median(series), limit)
        for i in (3, 6, 9, 10, 11, 12):
            seconds, mode = (24, "blocked-tail") if i <= 9 else (48, "tail48")
            log = self.checked(f"final-B/{i:02}-{mode}", seconds * 512 + 1)
            for peak, in consumers(log, "max"):
                self.assertEqual([int(peak[k]) for k in ("active", "writing", "total")], [512, 512, 1024])
            for kind in ("statistics", "hot"):
                samples = [fields(line) for line in log.splitlines()
                           if "sample elapsed=" in line and f'consumer="post {kind}"' in line]
                self.assertEqual([r["elapsed"] for r in samples], [f"{t}s" for t in range(8, seconds + 1, 8)])
                for t, row in enumerate(samples, 1):
                    sent = t * 4096 + 1
                    keys = ("sent", "active", "writing", "fetch", "added", "offset", "unaggregated", "uncommitted")
                    self.assertEqual([int(row[k]) for k in keys], [sent, 512, 1, 513, 513, -1, sent - 513, sent])
                if seconds == 48:
                    heap = [float(s["heapMiB"]) for s in samples]
                    self.assertLessEqual(max(heap[3:]) - heap[2], 1.0)

    def test_faults_and_capacity(self):
        full = self.checked("final-B/13-full", 1025)
        self.assertEqual(full.count("sent=1025 active=512 writing=512 fetch=1024 added=1024 offset=-1 unaggregated=1 "), 2)
        stop = self.checked("final-B/16-stop", 513, checked=514)
        self.assertIn("stop read loops exited with locks held", stop)
        for name, views, writes, offsets in (("14-rollback", 0, [1, 1, 2], [1, 3]), ("15-offset", 1, [1, 2], [1, 1, 3])):
            log = self.checked("final-B/" + name, 3)
            self.assertIn(f"fault={name[3:]} anchor_views={views} broker_offset=-1", log)
            self.assertEqual([int(r["distinct"]) for r in consumers(log, "persist")[0]], writes)
            self.assertEqual([int(r["next_offset"]) for r in consumers(log, "commit")[0]], offsets)

    def test_default_limit_and_long_run(self):
        for cfg in ("dev", "example"):
            self.assertRegex(read(f"configs/config.{cfg}.yaml"), r"(?m)^  post_batch_max_posts: 4096\b")
        self.assertRegex(read("pkg/server/storage/redpanda/consumer.go"), r"func postBatchLimit\(\) int \{[^\n]*\n[^}]+\}\s+return 4096\b")
        costs = []
        for i, size in enumerate((2048, 4096, 8192), 1):
            logs = self.checked(f"final-cal/{i:02}-calibrate", 3 * size)
            stats, hot = consumers(logs, "batch")
            for rows in (stats, hot):
                self.assertEqual([int(r["next_offset"]) for r in rows], [size, 2 * size, 3 * size])
                for r in rows:
                    self.assertEqual(int(r["distinct"]), size)
                    self.assertTrue(int(r["tx_us"]) > 0 and int(r["heap_peak_bytes"]) > 0)
            costs.append((median(int(r["tx_us"]) for r in stats), max(int(r["heap_peak_bytes"]) for r in stats + hot)))
        # 默认档容纳 3,000 个热点 ID，且实测事务中位数和堆峰值都低于 8,192 档。
        self.assertTrue(all(a < b for a, b in zip(costs[1], costs[2])))
        for arm in ("A", "B"):
            log = self.checked("long-" + arm, 1858560, checked=3000)
            self.assertIn("successful batches=5/5 aggregate rows=15000/15000", log)
            for rows in consumers(log, "batch"):
                self.assertEqual([int(r["distinct"]) for r in rows], [3000] * 5)
                self.assertEqual(int(rows[-1]["next_offset"]), 1858560)
                self.assertTrue(all(int(r["tx_us"]) > 0 and int(r["heap_peak_bytes"]) > 0 for r in rows))


if __name__ == "__main__":
    unittest.main()
