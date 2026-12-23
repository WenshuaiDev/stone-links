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


def api():
    expected = json.loads(read("api/requests.json"))
    proto = Path("/tree/api/device/v1/device.proto")
    declared = set(re.findall(r"\brpc\s+(\w+)\s*\(", proto.read_text()))
    require(declared == {row["name"] for row in expected}, "device Proto method coverage")
    success = lines("api/success-client.ndjson")
    denied = lines("api/device-client.ndjson")
    raw = lines("api/rpc.ndjson")
    require(len({row["name"] for row in expected}) == len(expected) == 40, "method list")
    require(len(denied) == 40, "generated client negative responses")
    for i, method in enumerate(expected, 1):
        name = method["name"]
        request_ids = {r["request"] for r in raw if r["i"] == i and r["name"] == name and r["status"] == 200}
        require(any(r["method"] == name and r["status"] == 200 and r["request"] in request_ids
                    and r["result"] == f"device.v1.{name}Response" for r in success), "generated success " + name)
        require(any(r["name"] == name and r["method"] == method["method"] and r["path"] == method["path"]
                    and r["status"] == 403 and r["requestId"] for r in denied), "generated denial " + name)
        require(any(r["i"] == i and r.get("code") == "FORBIDDEN" and r["status"] == 403 for r in raw), "denial " + name)
    for result in ("template", "failures", "selection", "filter"):
        require((root / "api" / (result + ".xlsx")).stat().st_size > 0, result)
    initial = read("api/initial.txt")
    require(initial == read("api/repeated-1.txt") == read("api/repeated-2.txt"), "repeat installation")
    require(len(read("api/catalog.txt").splitlines()) == 15, "actions")
    require("E05 expired session cancelled" in read("api.log"), "idle session destruction")
    require("E04 unrelated revoked source" in read("api.log"), "per-device authorization")
    require("V04 V05 V07 40 successful" in read("api.log"), "API and audit")
    read("api/history.txt")
    read("api/audit.txt")
    print("V04 40 matching TLS success and denial pairs from the generated client")


def browser():
    for engine in ("chromium", "webkit"):
        results = lines(f"{engine}/browser-results.ndjson")
        require(all(r["project"] == engine and r["status"] == "passed" for r in results), engine)
        titles = " ".join(r["title"] for r in results)
        for number in range(1, 9):
            require(f"W{number:02}" in titles, f"{engine} W{number}")
        require("W07过期" in titles and lines(f"{engine}/device-idle.ndjson")[-1]["expired"], engine + " expiry")
        require(lines(f"{engine}/device-cache.ndjson")[-1]["restored"], engine + " history restoration")
        require(lines(f"{engine}/device-revocation.ndjson")[-1]["elapsed"] <= 32000, engine + " revocation")
        for width in (639, 640, 895, 896):
            require((root / engine / f"device-{engine}-{width}.png").stat().st_size > 0, engine + " screenshot")
        print(f"W01–W08 {engine} {len(results)} passed")


def coexistence():
    stages = lines("../coexistence/browser-results.ndjson")
    for phase in ("installed", "removed", "reinstalled"):
        require(any(" " + phase + " " in x["title"] and x["status"] == "passed" for x in stages), phase)


def performance():
    rounds = lines("performance/v09.ndjson")
    require([r["round"] for r in rounds] == [1, 2, 3], "three load rounds")
    for run in rounds:
        require(run["elapsed"] >= 300000 and run["users"] == 10 and not run["errors"], "V09 duration and error count")
        require(run["calls"][0] == run["calls"][1] > 0, "V09 authorization calls")
        require(run["list"]["p95"] <= 800 and run["detail"]["p95"] <= 400, "V09 latency")
        require(len(run["scopes"]) == 5 and all(s["requests"] > 0 for s in run["scopes"].values()), "V09 scope mix")
    require(len(json.loads(read("performance/plans.json"))) >= 10, "query plans")
    actions = lines("performance/device-performance.ndjson")
    require(len(actions) == 6, "V10 action count")
    for load in ("idle", "busy"):
        for action, count, budget in (("enable", 200, 30000), ("import", 1000, 120000), ("export", 10000, 60000)):
            require(any(r["load"] == load and r["name"] == action and r["success"] == count
                        and 0 < r["elapsed"] <= budget for r in actions), f"V10 {load} {action}")
    require(all(r["status"] == 200 for r in lines("performance/device-segments.ndjson")), "V10 responses")
    require("E06 storage failure" in read("performance/interruptions.log"), "fault injection")
    require("E02 E08 10000 unique rows" in read("performance.log"), "actual workbook")
    read("performance/memory.txt")
    read("performance/cleanup.log")
    print("V09 V10 three rounds and six measured browser jobs verified")
