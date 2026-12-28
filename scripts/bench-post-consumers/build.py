"""用 go -overlay 给指定版本的真实消费路径加测量点，仅生成独立测试二进制。"""
import json
from pathlib import Path
import subprocess
import sys
import tempfile

here = Path(__file__).resolve().parent
repo, binary = map(lambda p: Path(p).resolve(), sys.argv[1:])
pkg = repo / "pkg/server/storage/redpanda"

with tempfile.TemporaryDirectory() as tmp:
    overlay = {}

    def put(path, content):
        shadow = Path(tmp) / path.name
        shadow.write_text(content)
        overlay[str(path)] = str(shadow)

    def instrument(path, pairs):
        source = path.read_text()
        for old, new in pairs:
            if source.count(old) != 1:
                raise ValueError(f"{path}: 无法唯一匹配 {old!r}")
            source = source.replace(old, new)
        put(path, source)

    instrument(pkg / "batch_consumer.go", [
        ("c := newBatchConsumer(spec, r, interval)", """p := ProbeFor335(spec.name)
        interval = p.interval(interval)
        c := newBatchConsumer(observe335(spec, p), r, interval)
        c.committer = commitProbe335{r,p}
        if scene335 == "long" || scene335 == "full" || scene335 == "calibrate" {
            c.ticker.Reset(interval)
        }"""),
        ("registerBatchConsumer(c.Stop)", "p.ReadDone = c.readDone\n registerBatchConsumer(c.Stop)"),
        ("km, err := r.FetchMessage", "p.Fetch.Add(1)\n km, err := r.FetchMessage"),
    ])
    instrument(pkg / "consumer.go", [
        ("err = pgsql.DB.Transaction", "defer observeSQL335(Stats335)()\n err = pgsql.DB.Transaction"),
        ('logger.Log.Info(fmt.Sprintf("Successfully updated %d/%d post statistics", res.RowsAffected, len(rows)))',
         'if e := injectRollback335(tx, Stats335); e != nil { return e }'),
    ])
    instrument(pkg / "hot_consumer.go", [
        ("return pgsql.DB.Transaction", "defer observeSQL335(Hot335)()\n return pgsql.DB.Transaction"),
    ])
    # 一旦断言失败保留此轮 broker 夹具，供独立核对。
    kit = repo / "pkg/shared/testkit/testkit.go"
    instrument(kit, [("code := m.Run()", "code := m.Run()\n if code != 0 { os.Exit(code) }")])
    put(pkg / "bench335.go", (here / "probe.go.in").read_text())
    put(pkg / "bench335_integration_test.go", (here / "fixture.go.in").read_text())
    spec = Path(tmp) / "overlay.json"
    spec.write_text(json.dumps({"Replace": overlay}))
    subprocess.run(["go", "test", "-tags=integration", "-c", "-overlay", str(spec),
                    "-o", str(binary), "./pkg/server/storage/redpanda"], cwd=repo, check=True)
