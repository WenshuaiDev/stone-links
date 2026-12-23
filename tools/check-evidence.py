"""Fail the base gate for missing cases, skipped suites or incomplete artifacts."""
from collections import defaultdict
from pathlib import Path
import json
import re
import sys

root = Path("/out")
expected = set()
for proto in Path("/tree/api/identity/v1").glob("*.proto"):
    expected.update(re.findall(r"\brpc\s+(\w+)\s*\(", proto.read_text()))
if not expected:
    sys.exit("unexpected RPC inventory")
def records(path):
    rows = [json.loads(row) for row in (root / path).read_text().splitlines()]
    if not rows:
        sys.exit("missing records in "+path)
    return rows

def complete(coverage):
    return set(coverage)==expected and all(200 in codes and any(s>=400 for s in codes) for codes in coverage.values())

statuses=defaultdict(set)
for event in records("contract/contract.ndjson"):
    if "rpc" in event:
        statuses[event["rpc"]].add(event["status"])
if not complete(statuses):
    sys.exit("incomplete RPC evidence")
for name in expected:
    if complete({k:v for k,v in statuses.items() if k!=name}):
        sys.exit("missing RPC was accepted")
if len(sys.argv)>1 and sys.argv[1]=="missing":
    statuses.pop("GetMe")
    if not complete(statuses):
        sys.exit("deliberately missing GetMe")
    sys.exit(0)
counts={"rpc":len(statuses)}
for suite in ("test","integration/go","test-contract"):
    log=re.sub(r"\x1b\[[0-9;]+m","",(root/(suite+".log")).read_text())
    if suite!="test-contract":
        total=len(re.findall(r"^--- PASS: Test",log,re.M))
        if not total or re.search("^--- (SKIP|FAIL):",log,re.M):
            sys.exit("incomplete Go suite "+suite)
        counts["Go "+suite]=total
    if suite!="integration/go":
        match=re.search(r"Tests\s+(\d+) passed",log)
        if not match or int(match[1])<1:
            sys.exit("incomplete TS suite "+suite)
        counts["TS "+suite]=int(match[1])
for browser in ("chromium","webkit"):
    for prefix in ("","rbac-","layout-"):
        group=prefix+browser
        tests=records(group+"/browser-results.ndjson")
        if any(t["status"]!="passed" or t["project"]!=browser for t in tests):
            sys.exit("incomplete "+group)
        if prefix=="rbac-" and not any("A09 A10" in t["title"] for t in tests):
            sys.exit("missing isolated permission flows "+browser)
        minimum={"":8,"rbac-":3,"layout-":3}[prefix]
        if len(tests)<minimum or not list((root/group).glob("*.png")):
            sys.exit("missing browser evidence "+group)
        records(group+"/browser-"+browser+".ndjson")
        if prefix=="layout-":
            samples=records(group+"/layout.ndjson")
            sizes={(390,844),(320,568),(360,800),(768,1024),(844,390),(1024,768),(1280,720),(1440,900),(1920,1080)}
            sizes.update((width+offset,820) for width in (640,896,960,1024,1280) for offset in (-1,0,1))
            required={(page,w,h) for page in ("users","roles","grants","audits") for w,h in sizes}
            observed={(s["path"],s["width"],s["height"]) for s in samples if s["engine"]==browser}
            if required-observed or any(s["height"]==844 and s["top"]>420 for s in samples):
                sys.exit("incomplete first screen or viewport coverage "+group)
        counts[group]=len(tests)
for key in ("performance","authorization"):
    report=json.loads((root/key/"performance.json").read_text())
    items=report["measurements"]
    if not items or any(m["errors"] or m["p95"]>m["limit"] or len(m["durations"])!=m["count"] for m in items):
        sys.exit("invalid performance samples "+key)
    counts[key]=sum(m["count"] for m in items)
result={"counts":counts,"rpcStatuses":{k:sorted(statuses[k]) for k in sorted(statuses)}}
(root/"checks.json").write_text(json.dumps(result,indent=2)+"\n")
print("OP01 discovered",json.dumps(counts))
