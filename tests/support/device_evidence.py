"""Require actual device results. A zero exit status by itself is insufficient."""
import json
import re
from pathlib import Path

root = Path("/out/device")


def read(path):
    data = (root / path).read_text().strip()
    if not data:
        raise ValueError(f"empty evidence {path}")
    return data


def lines(path):
    return [json.loads(line) for line in read(path).splitlines()]


def require(ok, label):
    if not ok:
        raise ValueError("incomplete evidence: " + label)


def api(omit=None):
    expected = json.loads(read("api/requests.json"))
    proto = Path("/tree/api/device/v1/device.proto")
    declared = set(re.findall(r"\brpc\s+(\w+)\s*\(", proto.read_text()))
    require(declared == {row["name"] for row in expected}, "device Proto method coverage")
    success = [r for r in lines("api/success-client.ndjson") if r["method"] != omit]
    denied = lines("api/device-client.ndjson")
    raw = lines("api/rpc.ndjson")
    require(len({row["name"] for row in expected}) == len(expected) == 148, "method list")
    require(len(denied) == 148, "generated client negative responses")
    for i, method in enumerate(expected, 1):
        name = method["name"]
        request_ids = {r["request"] for r in raw if r["i"] == i and r["name"] == name and r["status"] == 200}
        require(any(r["method"] == name and r["status"] == 200 and r["request"] in request_ids
                    and r["result"] == f"device.v1.{name}Response" for r in success), "generated success " + name)
        require(any(r["name"] == name and r["method"] == method["method"] and r["path"] == method["path"]
                    and r["status"] == 403 and r["requestId"] for r in denied), "generated denial " + name)
        require(any(r["i"] == i and r.get("code") == "FORBIDDEN" and r["status"] == 403 for r in raw), "denial " + name)
    for result in ("template", "failures", "selection", "filter", "seven", "seven-filter", "six-failures", "visible-twenty"):
        require((root / "api" / (result + ".xlsx")).stat().st_size > 0, result)
    initial = read("api/initial.txt")
    require(initial == read("api/repeated-1.txt") == read("api/repeated-2.txt"), "repeat installation")
    require(all(str(v) in initial.splitlines() for v in (1, 2, 3, 4)), "device schema 1 2 3 4")
    require(any(r.get("registered") == 300 and r.get("visible") == 20 and r.get("shared") == 5
                for r in lines("api/assertions.ndjson")), "A12 scope totals")
    require(len(read("api/catalog.txt").splitlines()) == 51, "actions")
    require("E05 expired session cancelled" in read("api.log"), "idle session destruction")
    require("E04 unrelated revoked source" in read("api.log"), "per-device authorization")
    require("V04 V05 V07 148 successful" in read("api.log"), "API and audit")
    read("api/history.txt")
    read("api/audit.txt")
    print("V04 148 matching TLS success and denial pairs from the generated client")


def browser():
    for engine in ("chromium", "webkit"):
        results = lines(f"{engine}/browser-results.ndjson")
        require(all(r["project"] == engine and r["status"] == "passed" for r in results), engine)
        titles = " ".join(r["title"] for r in results)
        for number in range(1, 9):
            require(f"W{number:02}" in titles, f"{engine} W{number}")
        for code in ("V05", "V06", "A11"):
            require(code in titles, engine + " catalogue " + code)
        combined = lines(f"{engine}/walkthrough.ndjson")[-1]
        require(combined["total"] == 5 and combined["submitted"] == 3 and
                "V05 browser workbook contained SPEC-D2, SPEC-D3, SPEC-D5 only" in read(engine + ".log"),
                engine + " seven-device export")
        history = lines(f"{engine}/walkthrough-manual.ndjson")[-1]
        require(history["models"] == 3 and history["deviceRequests"] == 0 and not history["deviceTotals"]
                and history["revision"] == 1 and history["historical"] and history["bytes"] == 150003,
                engine + " independent history")
        tree = lines(f"{engine}/walkthrough-catalog.ndjson")
        require(sum(r["account"] == "fieldclass" for r in tree) == 2 and
                sorted(int(r["total"]) for r in tree if "total" in r) == [0, 1, 2, 2] + [3]*3 + [6]*6,
                engine + " parent, direct, split and restricted counts")
        lost = lines(f"{engine}/walkthrough-loss.ndjson")
        require([(r["code"], r["remaining"]) for r in lost if r["revoked"]] == [("SPEC-D2", 1), ("SPEC-D1", 0)],
                engine + " last source revoked")
        scaled = lines(f"{engine}/walkthrough-scale.ndjson")[-1]
        require(scaled["total"] == "20" and scaled["exportable"] == 20, engine + " 300 devices")
        for label in ("current-manual", "bind-mobile"):
            require((root / engine / f"device-{label}-{engine}.png").stat().st_size > 5000, label + " screenshot")
        require("W07过期" in titles and lines(f"{engine}/device-idle.ndjson")[-1]["expired"], engine + " expiry")
        require(lines(f"{engine}/device-cache.ndjson")[-1]["restored"], engine + " history restoration")
        require(lines(f"{engine}/device-revocation.ndjson")[-1]["elapsed"] <= 32000, engine + " revocation")
        for width in (639, 640, 895, 896):
            require((root / engine / f"device-{engine}-{width}.png").stat().st_size > 0, engine + " screenshot")
        print(f"W01–W08 {engine} {len(results)} passed")


def coexistence():
    stages = lines("../coexistence/browser-results.ndjson")
    observations = [x for x in lines("../coexistence/assertions.ndjson") if x["name"] == "V10"]
    require([x["phase"] for x in observations] == ["installed", "removed", "reinstalled"], "V10 retirement")
    fact = observations[0]["fact"]
    require(len(fact) == 7 and all(fact.values()) and all(x["fact"] == fact for x in observations),
            "V10 persisted channel, peer, metric and connection")
    for phase in ("installed", "removed", "reinstalled"):
        require(any(" " + phase + " " in x["title"] and x["status"] == "passed" for x in stages), phase)


def performance():
    rounds = lines("performance/v09.ndjson")
    require([r["round"] for r in rounds] == [1, 2, 3], "three load rounds")
    for run in rounds:
        require(run["elapsed"] >= 300000 and run["users"] == 10 and not run["errors"], "V09 duration and error count")
        require(run["calls"][0] == run["calls"][1] > 0, "V09 authorization calls")
        require(run["tree"]["p95"] <= 500 and run["models"]["p95"] <= 500, "V08 catalogue latency")
        require(all(a == b and a > 0 for a, b in run["comparisons"].values()), "V08 SQL calls")
        require(run["byModel"]["p95"] <= 800 and run["byType"]["p95"] <= 800, "V08 filtered latency")
        require(run["list"]["p95"] <= 800 and run["detail"]["p95"] <= 400, "V09 latency")
        require(len(run["scopes"]) == 5 and all(s["requests"] > 0 for s in run["scopes"].values()), "V09 scope mix")
    require(len(json.loads(read("performance/plans.json"))) >= 10, "query plans")
    read("performance/catalog-plans.json")
    read("performance/v08-sql.ndjson")
    read("performance/v08-db.ndjson")
    for load in ("idle", "busy"):
        require(any(r["label"] == load and r["elapsed"] <= 30000 and r["counts"]["success"] == 200
                    for r in lines("performance/v09-links.ndjson")), "V09 links " + load)
        require(any(r["label"] == load and r["split"] == 500 and r["splitMs"] <= 5000 and
                    r["enabled"] == 200 and r["enableMs"] <= 30000
                    for r in lines("performance/catalog-performance.ndjson")), "V09 directory " + load)
    require(any(r["users"] == 3 and r["firstPageP95"] <= 2000 and r["revokedAfterFirstPart"]
                for r in lines("performance/v10.ndjson")), "V10 delivery")
    actions = lines("performance/device-performance.ndjson")
    require(len(actions) == 6, "V10 action count")
    for load in ("idle", "busy"):
        for action, count, budget in (("enable", 200, 30000), ("import", 1000, 120000), ("export", 10000, 60000)):
            require(any(r["load"] == load and r["name"] == action and r["success"] == count
                        and 0 < r["elapsed"] <= budget for r in actions), f"V10 {load} {action}")
    require(all(r["status"] == 200 for r in lines("performance/device-segments.ndjson")), "V10 responses")
    require("C07 persisted batch" in read("performance/interruptions.log"), "C07 real restart")
    require("X09 preview, generating" in read("performance/interruptions.log"), "X09 export changes")
    require("E06 storage failure" in read("performance/interruptions.log"), "fault injection")
    require("E02 E08 10000 unique rows" in read("performance.log"), "actual workbook")
    read("performance/memory.txt")
    read("performance/cleanup.log")
    print("V09 V10 three rounds and six measured browser jobs verified")
