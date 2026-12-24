"""Validate actual test evidence for a single suite or the complete delivery."""
import json
from pathlib import Path
import re
import sys

sys.path.insert(0, "/tree/tests/support")
import acquisition_evidence as acquisition
import device_evidence as device
import identity_evidence as identity

root = Path("/out")
counts = {}
mode = sys.argv[1] if len(sys.argv) > 1 else "full"


def require(condition, message):
    if not condition:
        sys.exit(message)


def checked_log(relative_path, *, go=False, vitest=False):
    log = re.sub(r"\x1b\[[0-9;]+m", "", (root / relative_path).read_text())
    suite = {"go": "integration", "check": "unit", "contract": "contract"}[Path(relative_path).stem]
    if go:
        total = len(re.findall(r"^--- PASS: Test", log, re.M))
        require(total and not re.search("^--- (SKIP|FAIL):", log, re.M), "incomplete Go suite " + relative_path)
        counts["go-" + suite] = total
    if vitest:
        match = re.search(r"Tests\s+(\d+) passed", log)
        require(match and int(match[1]) > 0, "incomplete TS suite " + relative_path)
        counts["ts-" + suite] = int(match[1])
    return log


def service_logs(*groups):
    for group in groups:
        for filename in ("audit.txt", "service.log"):
            require((root / group / filename).stat().st_size > 0, f"missing {group}/{filename}")
        require(f"S08 {group} service and proxy log checks passed" in (root / f"{group}.log").read_text(),
                f"missing {group} log check")


if mode in ("integration", "full"):
    integration = checked_log("integration/go.log", go=True)
    counts["acquisitionIntegration"] = acquisition.integration(integration)
    for item in ("TestX", "TestDevicePolicy", "TestDeviceCore"):
        require("--- PASS: " + item in integration, "missing " + item)
if mode == "missing-device":
    device.api(omit="GetMaterialOperation")
if mode in ("contract", "full", "missing"):
    statuses = identity.contracts(omit=mode == "missing")
    checked_log("contract.log", vitest=True)
    service_logs("contract", "security", "boundaries", "rbac")
    device.api()
    counts["acquisitionProjects"] = acquisition.contract(root)
    counts["identityRPC"] = len(statuses)
    counts["deviceRPC"] = len(json.loads((root / "device/api/requests.json").read_text()))
    counts["rpcTotal"] = counts["identityRPC"] + counts["deviceRPC"]
if mode in ("e2e", "full"):
    identity.browsers(counts)
    device.browser()
    counts["acquisitionBrowsers"] = acquisition.browsers(root)
    for engine in ("chromium", "webkit"):
        service_logs(engine, "rbac-" + engine, "layout-" + engine)
        counts["device-" + engine] = len(device.lines(engine + "/browser-results.ndjson"))
if mode in ("performance", "full"):
    identity.performance(counts)
    device.performance()
    counts["acquisitionWrites"] = acquisition.performance(root)
    service_logs("performance", "authorization")
    counts["deviceLoadRounds"] = len(device.lines("performance/v09.ndjson"))
if mode != "full":
    require(counts, "unknown report mode " + mode)
    print("PASS", mode, json.dumps(counts))
    sys.exit(0)

unit = checked_log("stages/check.log", go=True, vitest=True)
require("--- PASS: TestDeviceRPCs " in unit and len(re.findall(r"PASS: TestDeviceRPCs/[DNX]\d{2}_", unit)) == counts["deviceRPC"],
        "missing generated device contract tests")
require("--- PASS: TestProductIncludesDeviceLifecycle " in unit, "product registration test missing")
service_logs("operations", "release")
device.coexistence()
stages = {}
for line in (root / "stages.tsv").read_text().splitlines():
    name, seconds = line.split("\t")
    require(name not in stages, "duplicate stage " + name)
    stages[name] = int(seconds)
require(set(stages) == {"check", "test-integration", "build", "test-contract", "test-e2e", "operations",
                        "extensions", "coexistence", "third-role", "test-performance", "release"},
        "incomplete verification stages")
for phase in ("F0", "F1", "F2", "F3", "F4", "F5", "reinstall"):
    require((root / "extensions" / phase / "schema.sql").is_file(), "missing extension stage " + phase)
require("PASS third role" in (root / "stages/third-role.log").read_text(), "missing third role exercise")
require("V01 production device" in (root / "release.log").read_text(), "missing production devices")
for name, value in {"identity": "GetMe", "device": "GetDevice", "X33": "ResolveHistoricalMetric", "browser": "V03"}.items():
    omission = json.loads((root / "omissions" / (name + ".json")).read_text())
    require(omission["rejected"] and omission["removed"] == value and omission["count"] > 0
            and omission["observed"], "unverified omission " + name)
counts["omissions"] = 4
result = {
    "status": "passed", "durationSeconds": stages, "counts": counts,
    "images": (root / "images.txt").read_text().splitlines(),
    "identityRpcStatuses": statuses,
}
(root / "report.json").write_text(json.dumps(result, indent=2) + "\n")
print("OP01 verified", json.dumps(counts))
