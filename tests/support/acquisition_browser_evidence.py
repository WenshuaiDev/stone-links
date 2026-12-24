"""Cross-check acquisition UI evidence against requests, SQL records and service logs."""
from collections import Counter
from datetime import datetime, timedelta
import json
from uuid import UUID


CASES = ("V02", "V03", "V04", "V05", "K09")
WRITES = {
    "K09": [("connections/change", 1)],
    "V02": [("acquisition/channel", 1), ("acquisition/metric", 2),
            ("acquisition/metric", 2), ("connections/change", 1)],
    "V03": [("acquisition/generate", 32), ("connections/change", 32),
            ("connections/change", 1), ("acquisition/metric", 2)],
}
SHOTS = {
    "K09": ["uncertain", "recovered"],
    "V02": ["local", "reverse"],
    "V03": ["reverse", "YB-007", "YB-007999999", "YB-033", "66"],
    "V04": ["restricted", "back"] + [
        prefix + width for prefix in ("", "paste-") for width in ("1440", "768", "390", "360")
    ],
    "V05": ["selection", "revoked"],
}


def require(condition, label):
    if not condition:
        raise ValueError(label)


def read(directory, name):
    rows = [json.loads(line) for line in (directory / (name + ".ndjson")).read_text().splitlines()]
    require(rows and all(isinstance(r, dict) for r in rows), name)
    return rows


def verify_database(case, folder, seed):
    owner = seed["devices"]["CJ-001"]["deviceId"]
    if case != "V02":
        counts = read(folder, "acquisition-counts")
        expected = [(0, 0), (32, 32), (32, 33)] if case == "V03" else [(32, 32)]
        if case == "K09":
            expected = [(32, 32), (32, 33), (32, 33)]
        require([(x["current"], x["total"]) for x in counts] == expected and
                all(x["owner"] == owner for x in counts), "接线区间")
    if case not in ("V03", "V05"):
        return
    identities = read(folder, "acquisition-identities")
    require(len(identities) == (3 if case == "V03" else 2) and
            all(x == identities[0] and x["owner"] == owner for x in identities), "通道与指标 ID 前后集合")
    items = json.loads(identities[0]["rows"])
    require(len(items) == 64 and len({UUID(r[1]) for r in items}) == 32 and
            len({UUID(r[3]) for r in items}) == 64 and
            {(r[0], r[2]) for r in items} == {(f"CH{i:02}", key) for i in range(1, 33)
                                                for key in ("frequency", "temperature")}, "32 通道、64 个指标")
    if case == "V05":
        return
    _, channel, _, metric = next(r for r in items if r[0] == "CH07" and r[2] == "frequency")
    checks = read(folder, "acquisition-boundary")
    t1 = datetime.fromisoformat(seed["t1"])
    require([datetime.fromisoformat(x["at"]) for x in checks] ==
            [t1 - timedelta(seconds=1), t1 - timedelta(microseconds=1), t1], "换件边界时刻")
    require([x["peer"] for x in checks] ==
            [seed["devices"][name]["deviceId"] for name in ("YB-007", "YB-007", "YB-033")] and
            all(x["channel"] == channel and x["metric"] == metric for x in checks) and
            checks[0]["connection"] == checks[1]["connection"] != checks[2]["connection"], "换件归属")


def verify_requests(case, folder, engine):
    requests = read(folder, "acquisition-requests")
    logs = (folder / "service.log").read_text()
    by_id = {entry["requestId"]: entry for entry in requests}
    require(len(by_id) == len(requests), "重复请求号")
    for key, entry in by_id.items():
        require(str(UUID(key)) == key and key in logs and entry["engine"] == engine, "请求号与服务日志")
    passed = Counter(entry["path"].removeprefix("/api/device/v1/") for entry in requests if entry["status"] == 200)
    require(all(passed[path] for path in ("items/detail", "acquisition/summary", "acquisition/channels")), "工作区读取")
    if case in WRITES:
        audit = (folder / "audit.txt").read_text()
        writes = [r for r in read(folder, "acquisition-audit") if r["requestId"] in by_id]
        observed = []
        for action in writes:
            key = action["requestId"]
            request = by_id[key]
            require(request["status"] == 200 and any(key in line and action["operationId"] in line and
                    action["action"] in line and "|SECURITY|SUCCESS|" in line for line in audit.splitlines()), "写入审计")
            observed.append((request["path"].removeprefix("/api/device/v1/"), action["details"]))
        require(observed == WRITES[case] and passed["acquisition/operation"] >= len(observed), "逐行写入与回执核对")
        if case == "K09":
            old, = read(folder, "acquisition-disconnected")
            require(old["operationId"] == writes[0]["operationId"] and old["requestId"] == writes[0]["requestId"] and
                    old["status"] == 200 and passed["connections/change"] == 1, "换件未重试")
            return requests
        require(passed["connections/list"] >= 2 and
                (passed["acquisition/resolve"] >= 3 if case == "V02" else passed["acquisition/resolve-at"] >= 3),
                "反查与试查")
    elif case == "V04":
        layout = read(folder, "acquisition-layout")
        require(all(x["targetWidth"] >= 44 and x["targetHeight"] >= 44 and x["engine"] == engine
                    for x in layout), "触控尺寸")
        require(all({x["width"] for x in layout if x["name"] == name} == {1440, 768, 390, 360}
                    for name in ("新建通道", "粘贴编辑", "差异", "配置历史")) and
                any(x["width"] == 720 and x["pixelRatio"] == 2 and "200%" in x["name"] for x in layout) and
                passed["acquisition/history"] >= 1, "响应式视口与历史")
    elif case == "V05":
        event, = read(folder, "acquisition-revocation")
        require(event["engine"] == engine and 0 <= event["elapsed"] <= 32000 and
                event["selected"] == 20 and event["status"] == 403, "撤权清理")
        require(any(x["path"].endswith("/acquisition/summary") and x["status"] == 403 for x in requests) and
                any(x["path"].endswith("/acquisition/metric-preview") for x in requests), "撤权与跨页预览")
    if case not in WRITES:
        require(not any(passed[path] for path in ("acquisition/channel", "acquisition/metric",
                "acquisition/generate", "connections/change")), "只预览不得写入")
    return requests


def validate(root, errors):
    owners = set()
    for engine in ("chromium", "webkit"):
        base = root / "device" / ("acquisition-" + engine)
        for case in CASES:
            try:
                folder = base / case
                title = f"采集验收 {case} "
                markers = [x for x in read(base, "acquisition-browser") if x["id"] == case]
                require(len(markers) == 1 and markers[0]["engine"] == engine and markers[0]["checks"] and
                        markers == read(folder, "acquisition-browser"), "缺少用例结论")
                checks = [x for x in read(base, "browser-results") if x["title"].startswith(title)]
                require(len(checks) == (2 if case == "K09" else 1) and
                        all(x["project"] == engine and x["status"] == "passed" and x["duration"] > 0 for x in checks)
                        and checks == read(folder, "browser-results"), "浏览器状态")
                seed = json.loads((folder / "acquisition-seed.json").read_text())
                owner = seed["devices"]["CJ-001"]["deviceId"]
                require(owner not in owners and len(seed["devices"]) == 40, "必须从独立样本开始")
                owners.add(owner)
                for shot in SHOTS[case]:
                    png = folder / f"{engine}-{case}-{shot}.png"
                    require(png.stat().st_size > 1024 and png.read_bytes().startswith(b"\x89PNG\r\n\x1a\n"), png.name)
                verify_database(case, folder, seed)
                requests = verify_requests(case, folder, engine)
                merged = {x["requestId"]: x for x in read(base, "acquisition-requests")}
                require(all(merged.get(x["requestId"]) == x for x in requests), "请求汇总")
            except (KeyError, IndexError, ValueError, TypeError, OSError, StopIteration, AttributeError) as failure:
                errors.append(f"采集浏览器 {engine} {case} {failure}")
