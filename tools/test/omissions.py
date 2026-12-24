"""V11 re-runs unmodified validators against four separate incomplete copies."""
import json
from pathlib import Path
import shutil
import sys

sys.path.insert(0, "/tree/tests/support")
import acquisition_evidence as acquisition
import device_evidence as device
import identity_evidence as identity

root = Path("/out")
controls = root / "omissions"
controls.mkdir()


def control(name, paths, manifest, field, value, expected, verify):
    folder = controls / name
    folder.mkdir()
    for relative in paths:
        source = root / relative
        target = folder / relative
        target.parent.mkdir(exist_ok=True, parents=True)
        if source.is_dir():
            shutil.copytree(source, target)
        else:
            shutil.copy2(source, target)
    identity.root, device.root = folder, folder / "device"
    file = folder / manifest
    original = file.read_text().splitlines()
    retained = [line for line in original if json.loads(line).get(field) != value]
    if len(retained) == len(original):
        raise ValueError("missing positive control " + value)
    file.write_text("\n".join(retained) + "\n")
    try:
        verify(folder)
    except ValueError as exc:
        if expected not in str(exc):
            raise
        result = {"copy": name, "manifest": manifest, "removed": value, "count": len(original)-len(retained),
                  "observed": str(exc), "rejected": True}
        print("V11", json.dumps(result, ensure_ascii=False))
        (controls / (name + ".json")).write_text(json.dumps(result, ensure_ascii=False))
    else:
        raise ValueError("accepted incomplete evidence " + name)
    finally:
        identity.root, device.root = root, root / "device"


identity.contracts()
device.api()
acquisition.browsers(root)
control("identity", ["contract/contract.ndjson"], "contract/contract.ndjson", "rpc", "GetMe",
        "missing identity success or rejection evidence", lambda _: identity.contracts())
for name, method in (("device", "GetDevice"), ("X33", "ResolveHistoricalMetric")):
    control(name, ["device/api", "device/api.log"], "device/api/success-client.ndjson", "method", method,
            "generated success " + method, lambda _: device.api())
control("browser", ["device/acquisition-chromium", "device/acquisition-webkit"],
        "device/acquisition-chromium/acquisition-browser.ndjson", "id", "V03",
        "采集浏览器 chromium V03", acquisition.browsers)

