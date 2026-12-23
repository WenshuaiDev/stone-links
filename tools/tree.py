"""Freeze the base inputs before copying or installing isolated extensions."""
import hashlib
import json
from pathlib import Path
import re
import shutil
import stat
import sys

ROOT = Path("/tree")
OUT = Path("/out")
FIXTURES = {"web/tests/fixtures", "server/tests/fixtures"}
SKIP = {"node_modules", ".git", ".idea", "dist", "coverage", "test-results", "playwright-report"}
INPUTS = ["api", "server", "web", "deploy", "tools", "Makefile", "stone", "compose.yaml",
          ".dockerignore", "buf.gen.yaml", "buf.yaml", "buf.lock", ".github"]
# A clean base can be checked even after physically deleting this whole set.
DEVICE = ("api/device", "server/gen/device", "server/internal/access/permissions_device.go",
          "server/internal/modules/device", "server/internal/assembly/device.go",
          "server/tests/integration/device_policy_test.go", "server/tests/integration/device_core_test.go",
          "web/src/gen/device", "web/src/device.tsx", "web/src/features/device", "web/tests/device", "tools/device")

def optional(key):
    return any(Path(key).is_relative_to(folder) for folder in DEVICE)

def inputs(root):
    files = {}
    for entry in INPUTS:
        anchor = root / entry
        for f in sorted(anchor.rglob("*")) if anchor.is_dir() else [anchor]:
            key = f.relative_to(root)
            if set(key.parts) & SKIP or f.name in {".DS_Store"} or any(key.is_relative_to(d) for d in FIXTURES):
                continue
            if f.is_symlink() or f.name.startswith(".env") or f.suffix in {".pem",".key",".crt"}:
                raise ValueError("unexpected build input " + str(key))
            if f.is_file():
                files[str(key)] = [stat.S_IMODE(f.stat().st_mode),hashlib.sha256(f.read_bytes()).hexdigest()]
    return files

def frozen(files):
    return json.dumps(files,ensure_ascii=False,sort_keys=True,indent=1)+"\n"

def compare(a,b):
    if a!=b:
        raise ValueError("changed protected paths "+str([s for s in a.keys()|b.keys() if a.get(s)!=b.get(s)][:5]))

def imports(root):
    graph={}
    for f in root.rglob("*.proto"):
        key=str(f.relative_to(root))
        graph[key]=re.findall(r'\bimport\s+(?:(?:public|weak)\s+)?"([^"]+)"',f.read_text())
    return graph

def descriptors(graph):
    done=set()
    def visit(name):
        if name in done or name in {"google/api/annotations.proto","google/protobuf/timestamp.proto"}:
            return
        if name not in graph or not re.fullmatch(r"(identity/v1|common/v1)/[a-z_]+\.proto",name):
            raise ValueError("unexpected proto dependency "+name)
        done.add(name)
        for dep in graph[name]:
            visit(dep)
    for key in graph:
        visit(key)
    if len(done)!=9:
        raise ValueError("base descriptor set changed")

def sql_boundaries(text,fixture):
    forbidden=r"(?:roles|permissions|role_permissions|permission_dependencies|scope_versions|grants|grant_scope_groups|grant_scope_conditions|authorization_state|maintenance_facts|maintenance_required|users|password_tokens|audit_logs|authorization_audits|identity_guard)" if fixture else r"(?:sample_[a-z0-9_]*|fixture_[a-z0-9_]*)"
    if re.search(r'\b(?:FROM|INTO|UPDATE|JOIN|TABLE)\s+(?:[a-z0-9_]+\.)?'+forbidden+r'\b',text.replace('"',''),re.I):
        raise ValueError("foreign table")

def fail_if_accepted(fn,*args):
    try:
        fn(*args)
    except ValueError:
        return
    raise ValueError("negative control was accepted")

def role_shortcuts(text, definition=False):
    legacy = r"platform_?admin|initial_?identity|user_?manage_?admin|grant_?kind|admin_?grant|is_?(admin|root|super_?user)|has_?admin_?role|admin_?role_?(code|id)|member_?role_?code"
    fixed = r"""(?:role_?id|role\.(?:name|id|code))\s*[!=]+\s*['"][^'"]+['"]"""
    if re.search(legacy, text, re.I) or re.search(fixed,text,re.I):
        raise ValueError("identity shortcut")
    if not definition and re.search(r"RoleType\.(?:BUILTIN|CUSTOM)|role\.type\s*={2,3}|identity\.(?:admin|member)\b|平台管理员",text):
        raise ValueError("role-origin shortcut")

def rpc_policies():
    expected=set()
    for path in (ROOT/"api/identity/v1").glob("*.proto"):
        expected.update(re.findall(r"\brpc\s+(\w+)\s*\(",path.read_text()))
    source=(ROOT/"server/internal/modules/identity/application/authenticate.go").read_text()
    table=source.split("var methodPermissions = ",1)[1].split("\n}",1)[0]
    actions=set(re.findall(r'^\s*(?:in\.|")(\w+)"?:',table,re.M))
    if actions | {"Login","SetPassword"} != expected or actions & {"Login","SetPassword"}:
        raise ValueError("RPC authorization policy mismatch")

def check(files):
    rpc_policies()
    for key in files:
        if key.startswith("web/src/") and not key.startswith("web/src/gen/") and key.endswith((".ts",".tsx")):
            role_shortcuts((ROOT/key).read_text(),key=="web/src/features/access/Roles.tsx")
        if key.startswith("server/migrations/") and key.endswith(".sql"):
            role_shortcuts((ROOT/key).read_text())
    for sample in ("const alias = user.platformAdmin", "const hidden = user.isRoot", "role.type === RoleType.BUILTIN", "role_id='00000000-0000-4000-8000-000000000002'"):
        fail_if_accepted(role_shortcuts,sample)
    role_shortcuts("roles.filter(role => role.id === roleId).map(role => role.name)")
    graph={k:v for k,v in imports(ROOT/"api").items() if not k.startswith("device/")}
    descriptors(graph)
    for path in files:
        if path.startswith("server/internal/") and path.endswith(".go") and not path.endswith("_test.go"):
            sql_boundaries((ROOT/path).read_text(),False)
    for name in ("a","b"):
        for f in (ROOT/"server/tests/fixtures"/name).rglob("*.go"):
            sql_boundaries(f.read_text(),True)
    for key in ("identity/v1/auth.proto","common/v1/error.proto"):
        changed=dict(graph)
        changed[key]=[*graph[key],"extension/v1/private.proto"]
        if key.startswith("common"):
            changed["identity/v1/auth.proto"]=[*graph["identity/v1/auth.proto"],key]
        fail_if_accepted(descriptors,changed)
    fail_if_accepted(sql_boundaries,"SELECT 1 FROM sample_other_table",False)
    fail_if_accepted(sql_boundaries,"SELECT 1 FROM public.grant_scope_groups",True)
    for path in ("server/internal/modules/identity/domain/conditions.go","web/src/main.tsx","api/identity/v1/scope.proto","tools/tree.py","stone"):
        assert path in files
        fail_if_accepted(compare,files,{**files,path:[0,"drift"]})
    fail_if_accepted(compare,files,{**files,"server/new.go":[420,"new"]})
    print("D03 D04 EX11 private tables, Proto edges, protected files and additions refused")

def isolation(key, text):
    if not optional(key) and key.startswith(("server/internal/", "server/cmd/", "web/src/")) and re.search(
        r'/(modules|features|gen)/device(?:/|["\'])|access[.]Device\(|device[.]item[.]',text):
        raise ValueError("base depends on device " + key)
    if optional(key) and key.startswith("server/internal/") and not key.endswith("_test.go"):
        sql_boundaries(text,True)
        role_shortcuts(text)
        if re.search(r'/identity/(?!port/inbound)',text):
            raise ValueError("device uses private identity API " + key)

def check_device(files):
    expected = {"device/v1/device.proto"}
    extra = {key for key in imports(ROOT/"api") if key.startswith("device/")}
    if extra != expected:
        raise ValueError("missing device descriptor")
    for entry in DEVICE:
        if not any(Path(f).is_relative_to(entry) for f in files):
            raise ValueError("missing device input "+entry)
    for key in files:
        if key.endswith((".go",".sql",".ts",".tsx")):
            isolation(key,(ROOT/key).read_text())
    for sample in ('SELECT * FROM "public"."grants"', 'UPDATE authorization_state SET revision=2',
                   'if role.Name == "x" {}', 'import "stone-links/server/internal/modules/identity/domain"'):
        fail_if_accepted(isolation,"server/internal/modules/device/bad.go",sample)
    fail_if_accepted(isolation,"server/internal/app/bad.go",'import "stone-links/server/internal/modules/device"')
    print("V06 device inputs and reverse boundaries checked")

mode=sys.argv[1]
manifest=OUT/"frozen.json"
all_files=inputs(ROOT)
files={k:v for k,v in all_files.items() if not optional(k)}
if mode in {"base","extensions","release"} and len(files)!=len(all_files) and not (ROOT/"api/device/v1/device.proto").is_file():
    raise ValueError("unmounted device inputs without a descriptor")

if mode in {"device","check-device"}:
    files=all_files
# Include the temporary sample assemblies in their own integrity record.
fixture_manifest=OUT/"fixture-inputs.json"
if mode in {"extensions","device"} or mode.startswith("check") and fixture_manifest.exists():
    fixture_files={}
    for d in sorted(FIXTURES):
        for path in sorted((ROOT/d).rglob("*")):
            if path.is_file() and not set(path.relative_to(ROOT).parts)&SKIP:
                fixture_files[str(path.relative_to(ROOT))]=[stat.S_IMODE(path.stat().st_mode),hashlib.sha256(path.read_bytes()).hexdigest()]
    if mode.startswith("check"):
        compare(json.loads(fixture_manifest.read_text()),fixture_files)
    else:
        fixture_manifest.write_text(frozen(fixture_files))
if mode in {"check","check-device"}:
    compare(json.loads(manifest.read_text()),files)
elif mode in {"base","release","extensions","device"}:
    check(files)
    if mode=="device":
        check_device(files)
    manifest.write_text(frozen(files))
    if mode in {"base","release","extensions","device"}:
        dest=OUT/"source"
        dest.mkdir()
        for key in files:
            if mode=="release" and (key.startswith(("web/tests/","server/tests/")) or key.endswith(("_test.go","playwright.config.ts"))):
                continue
            f=dest/key
            f.parent.mkdir(exist_ok=True,parents=True)
            shutil.copy2(ROOT/key,f)
        if mode in {"extensions","device"}:
            for directory in FIXTURES:
                shutil.copytree(ROOT/directory,dest/directory)
        if mode in {"base","extensions","device"}:
            compare(files,inputs(dest))
else:
    raise ValueError("unknown mode")
print("protected",len(files),hashlib.sha256(frozen(files).encode()).hexdigest())
