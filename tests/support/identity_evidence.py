"""Check delivered identity contracts, browser coverage and workload measurements."""
from collections import defaultdict
from pathlib import Path
import json
import re

root = Path("/out")


def records(path):
    events = [json.loads(line) for line in (root / path).read_text().splitlines()]
    if not events:
        raise ValueError("no evidence in " + path)
    return events


def contracts(omit=False):
    expected = set()
    for proto in Path("/tree/api/identity/v1").glob("*.proto"):
        expected.update(re.findall(r"\brpc\s+(\w+)\s*\(", proto.read_text()))
    statuses = defaultdict(set)
    for event in records("contract/contract.ndjson"):
        if "rpc" in event:
            statuses[event["rpc"]].add(event["status"])

    def complete(coverage):
        return bool(expected) and set(coverage) == expected and all(
            200 in codes and any(code >= 400 for code in codes) for codes in coverage.values()
        )

    if not complete(statuses):
        raise ValueError("missing identity success or rejection evidence")
    for name in expected:
        if complete({k: v for k, v in statuses.items() if k != name}):
            raise ValueError("missing RPC accepted: " + name)
    if omit:
        del statuses["GetMe"]
        if not complete(statuses):
            raise SystemExit("deliberately missing GetMe")
    return {key: sorted(codes) for key, codes in sorted(statuses.items())}


def browsers(counts):
    sizes = {(390, 844), (320, 568), (360, 800), (768, 1024), (844, 390),
             (1024, 768), (1280, 720), (1440, 900), (1920, 1080)}
    sizes.update((width + offset, 820) for width in (640, 896, 960, 1024, 1280) for offset in (-1, 0, 1))
    required = {(page, w, h) for page in ("users", "roles", "grants", "audits") for w, h in sizes}
    for browser in ("chromium", "webkit"):
        for prefix, minimum in (("", 8), ("rbac-", 3), ("layout-", 3)):
            group = prefix + browser
            tests = records(group + "/browser-results.ndjson")
            if any(t["status"] != "passed" or t["project"] != browser for t in tests):
                raise ValueError("incomplete browser coverage " + group)
            if prefix == "rbac-" and not any("A09 A10" in t["title"] for t in tests):
                raise ValueError("missing isolated permission flows " + browser)
            if len(tests) < minimum or not any((root / group).glob("*.png")):
                raise ValueError("missing browser evidence " + group)
            records(group + "/browser-" + browser + ".ndjson")
            if prefix == "layout-":
                samples = records(group + "/layout.ndjson")
                observed = {(s["path"], s["width"], s["height"]) for s in samples if s["engine"] == browser}
                if required - observed or any(s["height"] == 844 and s["top"] > 420 for s in samples):
                    raise ValueError("incomplete first screen or viewport coverage " + group)
            counts[group] = len(tests)


def performance(counts):
    for key in ("performance", "authorization"):
        items = json.loads((root / key / "performance.json").read_text())["measurements"]
        if not items or any(m["errors"] or m["p95"] > m["limit"] or len(m["durations"]) != m["count"] for m in items):
            raise ValueError("invalid performance samples " + key)
        counts[key] = sum(m["count"] for m in items)
