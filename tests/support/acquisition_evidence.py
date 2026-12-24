"""Check independent samples, client results, field intervals and workload evidence."""
from collections import defaultdict
import json
from math import ceil
from pathlib import Path
import re

from acquisition_browser_evidence import validate as validate_browsers

CASES = [f"{prefix}{n:02d}" for prefix, count in
         zip("SMCIWTA", (10, 10, 12, 10, 14, 12, 18)) for n in range(1, count+1)] + ["K02", "K03", "K05", "K08", "K09", "K10", "V07"]
READS = {"X15", "X16", "X17", "X26", "X26-history", "X26-reverse", "X31", "X33"}
WRITES = {"generate32": 32, "connect32": 32, "replace": 1, "generate100": 100, "connect100": 100}
BASE = {"空": (0, 0, 0, 0), "库": (0, 0, 0, 0), "机": (0, 0, 0, 0),
        "路": (32, 64, 0, 0), "站": (32, 64, 32, 32), "换": (32, 64, 33, 32),
        "总": (3, 2, 2, 2), "单": (1, 2, 0, 0), "模": (1, 1, 0, 0)}


def require(condition, error):
    if not condition:
        raise ValueError("采集证据不完整 " + error)


def data(path):
    return json.loads(path.read_text())


def rows(path):
    with path.open() as source:
        for line in source:
            yield json.loads(line)


def browsers(root):
    errors = []
    validate_browsers(root, errors)
    require(not errors, " / ".join(errors))
    return 10


def integration(log):
    cases = [f"K{n:02d}" for n in range(1, 9)] + ["V01K10", "T11", "A07A13", "F47"]
    for case in cases:
        require(re.search(r"^--- PASS: TestDeviceAcquisition" + case + " ", log, re.M), case)
    return len(cases)


def snapshot(folder, name, case, state):
    facts = data(folder / (name + ".json"))
    connections = facts["wiring"]
    require(len(connections) == state["segments"] and
            sum(not item["valid_to"] for item in connections) == state["active"], case + " 接线")
    events = defaultdict(list)
    for row in facts["events"]:
        require(row["audit"] and row["row_number"] > 0, case + " 事件明细")
        events[row["operation_id"]].append(row)
    require(len(events) == state["events"], case + " 主事件")
    for op, items in events.items():
        first = items[0]
        require(len({i["row_number"] for i in items}) == len(items) == first["row_count"] and
                all(i["audit"] == first["audit"] and i["id"] == first["id"] for i in items), case + " " + op)
    for family in ("channels", "metrics", "wiring"):
        timeline = defaultdict(list)
        for item in facts[family]:
            k = item["id"] if family != "wiring" else item["channel_id"]
            timeline[k].append((item["valid_from"], item["valid_to"]))
        for slices in timeline.values():
            ordered = sorted(slices, key=lambda x: x[0])
            require(all(not end or end > start for start, end in ordered) and
                    all(old[1] and old[1] <= new[0] for old, new in zip(ordered, ordered[1:])),
                    case + " " + family + " 区间")
    return events


def boundary_cases(case, fixture, exchanges):
    if case == "W05":
        for role in ("维全", "读甲"):
            actor = fixture["users"][role]["id"]
            reads = [r for r in exchanges if r["actor"] == actor and
                     (r["i"] in (144, 147) or r["i"] == 140 and r["input"].get("history"))]
            require(sorted(r["i"] for r in reads) == [140, 140, 144, 144, 147], "W05 双向历史及归属")
            for r in reads:
                shown = json.dumps(r["response"])
                require("YB-001" in shown and ("YB-017" in shown) == (role == "维全"),
                        "W05 同批事由 " + role + " " + r["request"])
    if case == "I02":
        refused = [r["i"] for r in exchanges if r["status"] == 400 and
                   any(v["field"] == "purpose" for v in r["response"]["violations"])]
        require(sorted(refused) == [134, 136, 136, 138] and
                any(r["i"] == 136 and any(row.get("field") == "purpose" and row["result"] == "BLOCKED"
                    for row in r["response"].get("preview", {}).get("rows", [])) for r in exchanges),
                "I02 同位置重复用途")
    if case in ("W10", "C06"):
        conflicts = [r["i"] for r in exchanges if r["status"] == 409 and
                     r["response"].get("detailCode") == "INTERVAL_CONFLICT"]
        require(sorted(conflicts) == ([138] if case == "W10" else [134, 136]), case + " 依赖区间")
    if case == "T05":
        states = [r["response"]["items"][0]["peerStatus"] for r in exchanges
                  if r["i"] == 140 and r["input"].get("direction") == "IN"]
        require(states == ["DEVICE_STATUS_" + state for state in ("ENABLED", "ENABLED", "DISABLED", "ENABLED")],
                "T05 反查采集仪状态")


def contract(root):
    top = root / "device/acquisition"
    pages = data(Path("/tree/tests/contract/device/acquisition-pages.json"))
    require(set(pages) == set(CASES), "逐项页面清单")
    projects, subjects = set(), set()
    require({f.name for f in top.iterdir() if f.is_dir()} == set(CASES) and len(CASES) == 93, "独立项目")
    for case in CASES:
        folder = top / case
        summary = data(folder / "case.json")
        fixture = data(folder / "fixture.json")
        initial, final = summary["initial"], summary["final"]
        project = (folder / "project.txt").read_text().strip()
        require(summary["id"] == case == fixture["case"] and project == summary["project"] and
                project.startswith("slcheck-") and project not in projects, case + " 独立环境")
        projects.add(project)
        require(tuple(initial[k] for k in ("channels", "metrics", "segments", "active")) == BASE[summary["level"]],
                case + " 起点")
        require(initial["standards"] == (0 if case == "S01" else 10), case + " 标准库")
        ids = {v["deviceId"] for v in fixture["devices"].values()}
        require(len(ids) == (0 if summary["level"] in ("空", "库") else 40) and not ids & subjects, case + " 实物")
        subjects.update(ids)
        rpc = list(rows(folder / "rpc.ndjson"))
        success = list(rows(folder / "success-client.ndjson"))
        received = {(r["request"], r["name"]) for r in rpc if r["status"] == 200}
        require(len(rpc) == summary["requests"] and {r["actor"] for r in rpc} == set(summary["actors"]) and
                len({r["request"] for r in rpc if r["request"]}) == len(rpc), case + " 请求清单")
        require(any(r["i"] > 114 for r in rpc) and success and all((r["request"], r["method"]) in received
                and r["result"] == "device.v1." + r["method"] + "Response" for r in success), case + " 客户端")
        require(all(r["status"] == 200 or (400 <= r["status"] < 500 and r.get("code")) for r in rpc), case + " 拒绝")
        exchanges = list(rows(folder / "exchanges.ndjson"))
        by_request = {r["request"]: r for r in rpc}
        require(exchanges and len(exchanges) == len({x["request"] for x in exchanges}), case + " 实测请求")
        for x in exchanges:
            actual = by_request[x["request"]]
            require(x["status"] in x["expected"] and all(x[k] == actual[k] for k in ("i", "name", "actor", "status"))
                    and "input" in x and "response" in x and x["response"], case + " 请求结果对照")
            if x["i"] > 114 and x["status"] != 200:
                require(x["response"]["requestId"] == x["request"] and
                        x["response"]["code"] == x["status"], case + " 拒绝编号")
        require(not re.search(r'"(?:previewToken|ticket|cookie|secret|password|continuation|contentBase64|externalUrl)"\s*:',
                              (folder / "exchanges.ndjson").read_text(), re.I), case + " 证据脱敏")
        boundary_cases(case, fixture, exchanges)
        before = snapshot(folder, "before", case, initial)
        after = snapshot(folder, "after", case, final)
        require(all(after[op] == entry for op, entry in before.items()), case + " 保留原审计")
        if after:
            ledger = {a["operationId"]: a for a in rows(folder / "acquisition-audit.ndjson")}
            admin = (folder / "audit.txt").read_text()
            require(set(ledger) == set(after), case + " 成功清单")
            for op, items in after.items():
                entry, log = items[0], ledger[op]
                require(entry["request_id"] == log["requestId"] and entry["audit"] == log["audit"] and
                        entry["row_count"] == log["details"] and entry["actor_id"] == log["actor"] and
                        any(r["request"] == log["requestId"] and r["status"] == 200 and
                            r.get("operation") == op for r in rpc) and op in admin, case + " 回执 " + op)
        require((folder / "service.log").stat().st_size > 0, case + " 服务日志")
        if case in pages:
            page = data(folder / "page.json")
            actor = pages[case][1] if len(pages[case]) == 2 else "超管"
            require(page["id"] == case and page["code"] == pages[case][0] and page["actor"] == actor
                    and page["text"] and page["responses"]
                    and all(r["id"] and r["status"] == 200 for r in page["responses"]) and
                    (folder / "reopened.png").read_bytes().startswith(b"\x89PNG\r\n\x1a\n"), case + " 重新打开")
            if case.startswith("S"):
                require(all("/items/" not in r["path"] for r in page["responses"]), case + " 标准库访问台账")
            if case in ("M02", "M04"):
                count = 16 if case == "M02" else 8
                require(f"物理 {count} 路" in page["text"] and (folder / "vw32.png").stat().st_size > 1024,
                        case + " 切换接法")
            if case == "W05":
                require(all(label in page["text"] for label in ("第 23 行", "CH21", "YB-021", "第 34 行", "CH32", "YB-032"))
                        and (folder / "first-rows.png").stat().st_size > 1024, "W05 接线表原始行号")
            if case in ("W12", "W13", "W14"):
                values = ["CJ-001", "CH07", "frequency"]
                if case == "W12":
                    values += ["CJ-002", "CH12"]
                if case == "W13":
                    values += ["按时段查看指标 · 3 段", "temperature", "resistance"]
                require(all(v in page["text"] for v in values), case + " 反查接线历史")
            if case == "A02":
                require(page["actor"] == "空员" and "该角色只读" in page["text"] and "受保护" in page["text"] and
                        "device.standard.delete" in page["text"], "A02 受保护岗位副本")
            if case in ("S01", "A01", "A14", "A16"):
                absent = {"A01": ["平管", "空员"], "A16": ["模拟", "安全审", "授权审"]}.get(case, ["空员"])
                require([r["name"] for r in page["restricted"]] == absent and
                        all(not r["seen"] and r["direct"] == 403 and (folder / r["screenshot"]).stat().st_size > 1024
                            for r in page["restricted"]), case + " 无入口、直访被拒且未调用设备接口")
            if case == "A05":
                require(page["actor"] == "读乙" and "CH17" in page["text"] and
                        "CJ-001" in page["text"], "A05 补权后从传感器反查")
            if case == "A12":
                require(page["actor"] == "空员" and "CJ-003" in page["text"], "A12 Z 组生效")
        if case == "V07":
            padded = [r for r in summary["results"] if "bytes" in r]
            require(len(padded) == 28 and sum(r["status"] == 413 for r in padded) == 14 and
                    sum(r["status"] == 413 for r in rpc) == 14 and initial == final, "V07 限额")
        if case == "K10":
            require((folder / "restore-project.txt").read_text().strip() != project and
                    data(folder / "restore.json")["real"]["summary"] == final, "K10 备份恢复")
        if case == "K09":
            require(any(r.get("cancelled") for r in rpc) and final["segments"] == 33 and
                    sum(r.get("code") == "PREVIEW_STALE" for r in rpc) >= 2, "K09 失联")
    return len(projects)


def stats(samples):
    values = sorted(samples)
    return {"count": len(values), "p50": values[ceil(len(values)*.5)-1],
            "p95": values[ceil(len(values)*.95)-1], "max": values[-1], "errors": 0, "retries": 0}


def performance(root):
    folder = root / "device/acquisition-load"
    truth = data(folder / "truth.json")
    require(truth["counts"] == [3200, 6400, 5200, 3200] and len(truth["stations"]) == 100 and
            len(set(truth["readers"])) == 10 and len(truth["expected"]) == 50 and
            all(r["n"] == 31 for r in truth["expected"]), "V08 样本")
    require("memory=" in (folder / "host.txt").read_text(), "V08 资源")
    counted = data(folder / "queries.json")
    sql = {(r["key"], r["size"]): sum(int(s["calls"]) for s in r["sql"]) for r in rows(folder / "sql.ndjson")}
    require(set(counted) == READS - {"X15", "X33"} and
            all(0 < ns[0] == ns[1] == sql[key, 20] == sql[key, 100] for key, ns in counted.items()), "V08 SQL")
    raw, users = defaultdict(list), defaultdict(set)
    for r in rows(folder / "read-samples.ndjson"):
        key = r["round"], r["op"]
        raw[key].append(r["ms"])
        users[key].add(r["reader"])
        require(1 <= r["station"] <= (50 if r["reader"] <= 5 else 100), "V08 范围")
    reads = list(rows(folder / "reads.ndjson"))
    require([r["round"] for r in reads] == [1, 2, 3], "V08 三轮")
    for r in reads:
        require(r["elapsed"] >= 300000 and r["warmup"] >= 30000 and r["users"] == 10 and
                set(r["measured"]) == READS, "V08 时长和类型")
        for op, result in r["measured"].items():
            k = r["round"], op
            require(users[k] == set(range(1, 11)) and result["count"] >= 100 and result == stats(raw[k]) and
                    result["p95"] <= (2000 if op == "X31" else 1000), "V08 " + op)
    writes = list(rows(folder / "writes.ndjson"))
    require(len(writes) == len({r["operation"] for r in writes}) == 200, "V09 写入")
    samples = {}
    for state in ("idle", "busy"):
        for key, expected in WRITES.items():
            parts = [r for r in writes if r["label"] == state and r["key"] == key]
            require(sorted(r["run"] for r in parts) == list(range(1, 21)) and
                    all(r["db"]["row_count"] == r["rows"] == expected for r in parts), "V09 " + key)
            for part in ("preview", "confirm"):
                result = stats([r[part] for r in parts])
                samples["-".join((state, key, part))] = result
                require(result["max"] < 10000 and result["p95"] <= {1: 2000, 32: 3000, 100: 5000}[expected],
                        "V09 " + state + " " + key + " " + part)
    return samples

