"""Check static module boundaries and prove they reject representative violations."""
from pathlib import Path
import re

ASSEMBLY = {"server/internal/assembly/assembly.go", "web/src/main.tsx"}
DEVICE = ("api/device/v1", "web/src/features/catalog", "web/src/features/material", "server/gen/device", "server/internal/access/permissions_device.go",
          "server/internal/modules/device", "server/tests/integration/device_policy_test.go",
          "server/tests/integration/device_core_test.go", "server/tests/integration/device_acquisition_test.go", "web/src/gen/device", "web/src/features/device",
          "web/tests/device", "tests/contract/device")


def reject_if_accepted(fn, *args):
    try:
        fn(*args)
    except ValueError:
        return
    raise ValueError(f"invalid example passed {fn.__name__}")


def descriptors(graph):
    # A business module cannot rely on a sibling's descriptor, including via common.
    external = {"google/api/annotations.proto", "google/protobuf/timestamp.proto"}
    for key, dependencies in graph.items():
        if not re.fullmatch(r"(identity|common|device)/v1/[a-z_]+\.proto", key):
            raise ValueError(f"unexpected proto {key}")
        for dep in dependencies:
            if dep in external:
                continue
            if dep not in graph or dep.split("/")[0] not in {"common", key.split("/")[0]}:
                raise ValueError(f"unexpected dependency {key} -> {dep}")
    identity = {"audit", "auth", "authorization", "grant", "permission", "role", "scope", "user"}
    required = {"common/v1/error.proto", "device/v1/device.proto", "device/v1/shared.proto", "device/v1/material.proto", "device/v1/catalog.proto", "device/v1/acquisition.proto"}
    required.update(f"identity/v1/{name}.proto" for name in identity)
    if set(graph) != required:
        raise ValueError(f"unexpected descriptor changes {sorted(set(graph) ^ required)}")


def sql_boundaries(text, private):
    forbidden = (
        r"(?:roles|permissions|role_permissions|permission_dependencies|scope_versions|grants|"
        r"grant_scope_groups|grant_scope_conditions|authorization_state|maintenance_facts|"
        r"maintenance_required|users|password_tokens|audit_logs|authorization_audits|identity_guard)"
        if private else r"(?:sample_[a-z0-9_]*|fixture_[a-z0-9_]*)"
    )
    if re.search(r'\b(?:FROM|INTO|UPDATE|JOIN|TABLE)\s+(?:[a-z0-9_]+\.)?' + forbidden + r'\b',
                 text.replace('"', ''), re.I):
        raise ValueError("foreign table")


def role_shortcuts(text, definition=False):
    legacy = (r"platform_?admin|initial_?identity|user_?manage_?admin|grant_?kind|admin_?grant|"
              r"is_?(admin|root|super_?user)|has_?admin_?role|admin_?role_?(code|id)|member_?role_?code")
    fixed = r"""(?:role_?id|role\.(?:name|id|code))\s*[!=]+\s*['"][^'"]+['"]"""
    if re.search(legacy, text, re.I) or re.search(fixed, text, re.I):
        raise ValueError("identity shortcut")
    if not definition and re.search(
        r"RoleType\.(?:BUILTIN|CUSTOM)|role\.type\s*={2,3}|identity\.(?:admin|member)\b|平台管理员", text
    ):
        raise ValueError("role-origin shortcut")


def rpc_policies(root):
    expected = set()
    for path in (root / "api/identity/v1").glob("*.proto"):
        expected.update(re.findall(r"\brpc\s+(\w+)\s*\(", path.read_text()))
    source = (root / "server/internal/modules/identity/application/authenticate.go").read_text()
    table = source.split("var methodPermissions = ", 1)[1].split("\n}", 1)[0]
    actions = set(re.findall(r'^\s*(?:in\.|")(\w+)"?:', table, re.M))
    public = {"Login", "SetPassword"}
    if actions | public != expected or actions & public:
        raise ValueError("RPC authorization policy mismatch")


def isolation(key, text):
    inside_device = any(Path(key).is_relative_to(directory) for directory in DEVICE)
    if not inside_device and key not in ASSEMBLY and key.startswith(("server/internal/", "server/cmd/", "web/src/")):
        if re.search(r'/(modules|features|gen)/(?:device|catalog|material)(?:/|["\'])|access[.]Device\(|device[.]item[.]', text):
            raise ValueError("unexpected device import outside composition root " + key)
    if inside_device and key.startswith("server/internal/") and not key.endswith("_test.go"):
        sql_boundaries(text, True)
        role_shortcuts(text)
        if re.search(r'/identity/(?!port/inbound)', text):
            raise ValueError("device uses private identity API " + key)


def verify(root, files, compare):
    rpc_policies(root)
    for entry in DEVICE:
        if not any(Path(key).is_relative_to(entry) for key in files):
            raise ValueError("missing device input " + entry)
    for key in files:
        if not key.endswith((".go", ".sql", ".ts", ".tsx")):
            continue
        text = (root / key).read_text()
        isolation(key, text)
        if key.startswith("web/src/") and not key.startswith("web/src/gen/"):
            role_shortcuts(text, key == "web/src/features/access/Roles.tsx")
        if key.startswith("server/migrations/") and key.endswith(".sql"):
            role_shortcuts(text)
        if key.startswith("server/internal/") and key.endswith(".go") and not key.endswith("_test.go"):
            sql_boundaries(text, False)
        if key.startswith(("server/tests/fixtures/a/", "server/tests/fixtures/b/")):
            sql_boundaries(text, True)

    for sample in ("const alias = user.platformAdmin", "const hidden = user.isRoot",
                   "role.type === RoleType.BUILTIN", "role_id='00000000-0000-4000-8000-000000000002'"):
        reject_if_accepted(role_shortcuts, sample)
    role_shortcuts("roles.filter(role => role.id === roleId).map(role => role.name)")
    graph = {str(path.relative_to(root / "api")): re.findall(
        r'\bimport\s+(?:(?:public|weak)\s+)?"([^"]+)"', path.read_text()
    ) for path in (root / "api").rglob("*.proto")}
    descriptors(graph)
    reject_if_accepted(descriptors, {k:v for k,v in graph.items() if k != "device/v1/acquisition.proto"})
    for key in ("identity/v1/auth.proto", "common/v1/error.proto"):
        for dep in ("extension/v1/private.proto", "device/v1/device.proto"):
            reject_if_accepted(descriptors, {**graph, key: [*graph[key], dep]})
    reject_if_accepted(sql_boundaries, "SELECT 1 FROM sample_other_table", False)
    reject_if_accepted(sql_boundaries, "SELECT 1 FROM public.grant_scope_groups", True)
    for path in [*ASSEMBLY, "server/internal/modules/identity/domain/conditions.go", "api/identity/v1/scope.proto",
                 "tools/check/inputs.py", "tests/architecture/boundaries.py", "stone"]:
        if path not in files:
            raise ValueError("missing protected file " + path)
        reject_if_accepted(compare, files, {**files, path: [0, "drift"]})
    reject_if_accepted(compare, files, {**files, "server/new.go": [420, "new"]})
    for sample in ('SELECT * FROM "public"."grants"', 'UPDATE authorization_state SET revision=2',
                   'if role.Name == "x" {}', 'import "stone-links/server/internal/modules/identity/domain"'):
        reject_if_accepted(isolation, "server/internal/modules/device/bad.go", sample)
    reject_if_accepted(isolation, "server/internal/app/bad.go", 'import "stone-links/server/internal/modules/device"')
    reject_if_accepted(isolation, "web/src/app/bad.ts", 'import { deviceModule } from "@/features/device/module"')
    print("D03 D04 EX11 V06 RPC policies, private tables, Proto edges, module imports and input drift checked")
